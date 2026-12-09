package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"zen-mcp/internal/mcpcfg"
	"zen-mcp/internal/toolresponse"

	mcp "github.com/mark3labs/mcp-go/mcp"
)

// CollaborationState is the lifecycle of a pending collaborative capture.
// A collaboration is settled exactly once: either the HTTP /api/collaborate
// POST resolves it, or the capture tool's 60s timeout expires it. Any later
// Resolve call is a no-op returning false.
type CollaborationState int

const (
	CollabPending CollaborationState = iota
	CollabResolved
	CollabExpired
)

type collabEntry struct {
	resolve func(string)
	state   CollaborationState
}

// CollaborationRegistry is a mutex-guarded registry of pending collaborative
// capture sessions shared by the capture tool (writer) and the /api/collaborate
// route (reader/deleter). It replaces the racy raw map (F5) and guarantees a
// single-owner resolve so the timeout-vs-HTTP race cannot double-resolve or
// drop a late path (F11).
type CollaborationRegistry struct {
	mu    sync.Mutex
	items map[string]*collabEntry
}

func NewCollaborationRegistry() *CollaborationRegistry {
	return &CollaborationRegistry{items: make(map[string]*collabEntry)}
}

// Register records a pending collaboration for id. A later Resolve invokes
// resolve exactly once. Nil-receiver and nil resolve are tolerated.
func (r *CollaborationRegistry) Register(id string, resolve func(string)) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.items == nil {
		r.items = make(map[string]*collabEntry)
	}
	r.items[id] = &collabEntry{resolve: resolve, state: CollabPending}
}

// Resolve claims a pending collaboration and invokes its callback with path.
// It returns true only for the single caller that wins the claim; unknown,
// already-resolved, and expired ids return false.
func (r *CollaborationRegistry) Resolve(id, path string) bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	e, ok := r.items[id]
	if !ok || e.state != CollabPending {
		r.mu.Unlock()
		return false
	}
	e.state = CollabResolved
	delete(r.items, id)
	resolve := e.resolve
	r.mu.Unlock()

	if resolve != nil {
		resolve(path)
	}
	return true
}

// Expire settles a pending collaboration as expired (e.g. tool timeout),
// making any late Resolve a no-op. Returns true if it claimed the entry.
func (r *CollaborationRegistry) Expire(id string) bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.items[id]
	if !ok || e.state != CollabPending {
		return false
	}
	e.state = CollabExpired
	delete(r.items, id)
	return true
}

// Contains reports whether id is currently pending.
func (r *CollaborationRegistry) Contains(id string) bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.items[id]
	return ok && e.state == CollabPending
}

// captureActions is the whole vocabulary of the capture tool. screenshot is the
// default, because that is what an agent means when it says "show me the app".
const (
	captureActionScreenshot = "screenshot"
	captureActionWindows    = "windows"
	captureActionKill       = "kill"
)

func defCapture(workspace string, deps Deps) ToolDef {
	return ToolDef{
		Name:  "capture",
		Title: "Zen-Cap Screenshot Capture",
		Description: "Capture a screen, a region or one app's window through the Zen-Cap HTTP API, and drive the app lifecycle so a screenshot of a UI can be repeated. " +
			"Actions: \"screenshot\" (default when omitted), \"windows\" (list the windows on a display, with their class and pid: read this when a name does not match), \"kill\" (terminate an app by pid). " +
			"\"launch\" starts a program, waits for its window, waits for it to PAINT, captures that window, and answers the pid it started, the window it matched and the display it captured. " +
			"class and title are optional: the launched program's own name finds its window. Do not pass pid to find an app you launched: _NET_WM_PID is optional and plenty of toolkits (Gio, raw X clients) publish none, so a pid match can never succeed; the program name can. " +
			"\"display\" names the screen: \":0\"/\":55\" for one that already exists, \"xvfb\" or \"xvfb:1280x800\" for a headless screen this session owns, which is how a UI is looked at without touching the user's desktop. " +
			"\"settle\" is the paint wait: omit it and a blank first frame is retried, 0 grabs immediately, a number waits that long. " +
			"\"killAfter\" stops everything this call started (app and a screen it created), on success or failure, so a loop leaves nothing behind; without it the answer's pid is what to pass to action \"kill\" later. " +
			"A screenshot answer carries path, display, pid, windowId, windowClass, windowTitle, matchedBy, killedApp. " +
			"A failure names its own cause: a program that died on startup (with its stderr), a window that is slow to map, and a display whose windows have other names are three different answers now.",
		Schema: jsonSchema(map[string]any{
			"action":     strEnumProp("Action", []string{captureActionScreenshot, captureActionWindows, captureActionKill}),
			"mode":       strEnumProp("Capture mode", []string{"full", "region", "window", "collaborate"}),
			"region":     strProp("Coordinates (X,Y,W,H) or \"interactive\""),
			"window":     strProp("\"active\", \"interactive\", ID, or class/title substring"),
			"pid":        numProp("Window PID to capture, or the process to stop for action=kill"),
			"class":      strProp("WM_CLASS match"),
			"title":      strProp("Window title match"),
			"launch":     strProp("Program to launch before capture (path or command line)"),
			"clipMode":   strEnumProp("Post-capture clipboard action", []string{"image", "path", "ocr", "translate", "none"}),
			"outputPath": strProp("Save path"),
			"delay":      numProp("Seconds to wait before the request is even sent (use settle for an app's paint wait)"),
			"display":    strProp("Screen to capture: \":0\", \":55\", or \"xvfb\"/\"xvfb:1280x800\" for a headless screen owned by this call"),
			"settle":     numProp("Seconds to let the app paint after its window appears; omit to retry a blank frame, 0 to grab at once"),
			"timeout":    numProp("Seconds to wait for a launched app's window (default 10)"),
			"killAfter":  boolProp("Stop the app this call launched, and a screen it created, when the capture is done"),
		}, nil),
		Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return HandleCaptureAction(ctx, workspace, deps, req), nil
		},
	}
}

func HandleCaptureAction(ctx context.Context, workspace string, deps Deps, req mcp.CallToolRequest) *mcp.CallToolResult {
	start := time.Now()
	args := req.GetArguments()

	action, _, err := strArg(args, "action")
	if err != nil {
		return toolresponse.WrapErrorWithContext(ctx, "capture", err, start)
	}
	if action == "" {
		// One action used to be the only action, and every caller named it. A
		// wrapper call that says "screenshot this app" is not ambiguous.
		action = captureActionScreenshot
	}
	switch action {
	case captureActionScreenshot:
		return HandleScreenshotCapture(ctx, workspace, deps, args, start)
	case captureActionWindows:
		return HandleCaptureWindows(ctx, args, start)
	case captureActionKill:
		return HandleCaptureKill(ctx, args, start)
	default:
		return toolresponse.WrapErrorWithContext(ctx, "capture", fmt.Errorf(
			"unknown action %q: use %s, %s or %s", action, captureActionScreenshot, captureActionWindows, captureActionKill), start)
	}
}

func HandleCollaborateCapture(ctx context.Context, apiAddr, targetPath string, start time.Time, deps Deps) *mcp.CallToolResult {
	collabID := fmt.Sprintf("collab_%d_%06x", time.Now().Unix(), rand.Int31())
	port := mcpcfg.Get().McpPort
	if port == 0 {
		port = mcpcfg.Get().DaemonPort
	}
	collaborateURL := fmt.Sprintf("http://localhost:%d/api/collaborate?id=%s", port, collabID)
	_ = collaborateURL

	resolveCh := make(chan string, 1)
	if deps.PendingCollaborations != nil {
		deps.PendingCollaborations.Register(collabID, func(path string) {
			resolveCh <- path
		})
	}
	// Expire is idempotent: if the HTTP POST already resolved this id, the
	// entry is gone and this is a no-op (F5/F11 single-owner state machine).
	defer deps.PendingCollaborations.Expire(collabID)

	select {
	case savedPath := <-resolveCh:
		return toolresponse.WrapSuccess(ctx, "capture", map[string]any{"path": savedPath, "mode": "collaborate"}, start)
	case <-time.After(60 * time.Second):
		return toolresponse.WrapErrorWithContext(ctx, "capture", fmt.Errorf("Collaborate screenshot timed out after 60 seconds."), start)
	}
}

// captureRequest is one screenshot request after this tool has read, checked and
// defaulted what the caller said. Every field is what zen-cap's /screenshot
// receives, and the checking happens here because a value that is quietly dropped
// (a string pid, a typo in a mode) is a capture of the wrong thing, not a failure
// anyone can notice afterwards.
type captureRequest struct {
	mode       string
	region     string
	window     string
	class      string
	title      string
	launch     string
	clipMode   string
	outputPath string
	modeGiven  bool // "full" that the caller chose is different from "full" by default
	display    string
	pid        int
	timeoutSec float64
	settleSec  float64
	delay      time.Duration
	settle     *float64
	timeout    time.Duration
	killAfter  bool
}

var clipModes = []string{"image", "path", "ocr", "translate", "none"}

const (
	// defaultWindowWait is zen-cap's default for a launched app's window; it is
	// repeated here only to size the HTTP timeout, which has to cover it.
	defaultWindowWait = 10 * time.Second
	// defaultPaintWait is zen-cap's auto-settle ceiling, used the same way.
	defaultPaintWait = 4 * time.Second
)

var captureModes = []string{"full", "region", "window", "collaborate"}

// parseCaptureRequest reads, checks and defaults a screenshot request. workspace
// anchors a relative outputPath: an agent writing "./shot.png" means the project
// it is working in, not the directory the server happened to be started in.
func parseCaptureRequest(args map[string]any, workspace string) (*captureRequest, error) {
	cr := &captureRequest{mode: "full"}
	str := func(key string, into *string) error {
		v, _, err := strArg(args, key)
		if err != nil {
			return err
		}
		*into = strings.TrimSpace(v)
		return nil
	}
	num := func(key string, into *float64) error {
		v, _, err := numArg(args, key)
		if err != nil {
			return err
		}
		*into = v
		return nil
	}
	var delaySec, pidSec float64
	for _, f := range []struct {
		key  string
		fill func() error
	}{
		{"mode", func() error {
			v, given, err := strArg(args, "mode")
			if err == nil {
				cr.mode, cr.modeGiven = strings.TrimSpace(v), given
			}
			return err
		}},
		{"region", func() error { return str("region", &cr.region) }},
		{"window", func() error { return str("window", &cr.window) }},
		{"class", func() error { return str("class", &cr.class) }},
		{"title", func() error { return str("title", &cr.title) }},
		{"launch", func() error { return str("launch", &cr.launch) }},
		{"clipMode", func() error { return str("clipMode", &cr.clipMode) }},
		{"outputPath", func() error { return str("outputPath", &cr.outputPath) }},
		{"display", func() error { return str("display", &cr.display) }},
		{"delay", func() error { return num("delay", &delaySec) }},
		{"pid", func() error { return num("pid", &pidSec) }},
		{"timeout", func() error { return num("timeout", &cr.timeoutSec) }},
		{"settle", func() error { return num("settle", &cr.settleSec) }},
	} {
		if err := f.fill(); err != nil {
			return nil, err
		}
	}
	killAfter, _, err := boolArg(args, "killAfter")
	if err != nil {
		return nil, err
	}
	cr.killAfter = killAfter
	if pidSec != float64(int(pidSec)) {
		return nil, fmt.Errorf("pid must be a whole number, got %g", pidSec)
	}
	cr.pid = int(pidSec)
	if cr.pid < 0 {
		return nil, fmt.Errorf("pid must not be negative, got %d", cr.pid)
	}
	// A number this large is a typo, and a typo in a duration is a request that
	// looks like a hang. The ceiling is generous: an hour of settling is absurd
	// but harmless, and no sane loop waits that long.
	for _, d := range []struct {
		key string
		sec float64
	}{
		{"delay", delaySec}, {"timeout", cr.timeoutSec}, {"settle", cr.settleSec},
	} {
		if d.sec < 0 {
			return nil, fmt.Errorf("%s must not be negative, got %g seconds", d.key, d.sec)
		}
		if d.sec > 3600 {
			return nil, fmt.Errorf("%s of %g seconds is more than this tool will wait (3600)", d.key, d.sec)
		}
	}
	cr.delay = time.Duration(delaySec * float64(time.Second))
	cr.timeout = time.Duration(cr.timeoutSec * float64(time.Second))
	// settle is tri-state: "not said" (retry a blank frame), 0 (grab now) and a
	// number (wait that long) are three different requests, and a wrapper sends
	// all three as strings. Only a value that actually arrived counts as said.
	if settle, given, err := numArg(args, "settle"); err != nil {
		return nil, err
	} else if given {
		s := settle
		cr.settle = &s
	}

	if cr.mode != "" && !slices.Contains(captureModes, cr.mode) {
		return nil, fmt.Errorf("mode must be one of %s, got %q", strings.Join(captureModes, ", "), cr.mode)
	}
	if cr.clipMode != "" && !slices.Contains(clipModes, cr.clipMode) {
		return nil, fmt.Errorf("clipMode must be one of %s, got %q", strings.Join(clipModes, ", "), cr.clipMode)
	}
	if cr.region != "" && cr.region != "interactive" {
		if _, err := parseRegion(cr.region); err != nil {
			return nil, err
		}
	}
	if cr.launch != "" {
		if err := checkLaunchable(cr.launch); err != nil {
			return nil, err
		}
	}
	if cr.outputPath == "" {
		cr.outputPath = fmt.Sprintf("/tmp/screenshot_%d.png", time.Now().UnixNano())
	} else if !filepath.IsAbs(cr.outputPath) {
		cr.outputPath = anchorOutput(cr.outputPath, workspace)
	}
	if cr.mode == "region" && cr.region == "" {
		cr.region = "interactive"
	}
	// An on-screen pick needs a pointer and a person. On a screen this call starts
	// there is nobody, so say so now instead of waiting for a click forever.
	if cr.displayIsVirtual() && (cr.region == "interactive" || cr.window == "interactive") {
		return nil, fmt.Errorf(`display %q is a headless screen this call starts, and "interactive" needs someone to draw the selection: give an explicit region or window, or name a display somebody can see`, cr.display)
	}
	if cr.mode == "window" && cr.window == "" && cr.launch == "" && cr.class == "" && cr.title == "" && cr.pid == 0 {
		cr.window = "active"
	}
	return cr, nil
}

// displayIsVirtual reports whether the request asked for a screen this call owns.
// The rule mirrors zen-cap's own (pkg/virtualdisplay.IsVirtualSpec): "xvfb",
// "xvfb:WxH", or "virtual" with the same shapes.
func (cr *captureRequest) displayIsVirtual() bool {
	d := strings.ToLower(strings.TrimSpace(cr.display))
	return d == "xvfb" || strings.HasPrefix(d, "xvfb:") || d == "virtual" || strings.HasPrefix(d, "virtual:")
}

// parseRegion checks the "X,Y,W,H" shape before the request leaves, because a
// mistyped region is otherwise answered as a capture of the whole screen.
func parseRegion(region string) ([4]int, error) {
	var out [4]int
	parts := strings.Split(region, ",")
	if len(parts) != 4 {
		return out, fmt.Errorf(`region must be "X,Y,W,H" or "interactive", got %q`, region)
	}
	for i, p := range parts {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil {
			return out, fmt.Errorf(`region must be "X,Y,W,H" or "interactive", got %q (%q is not a number)`, region, p)
		}
		out[i] = n
	}
	if out[2] < 0 || out[3] < 0 {
		return out, fmt.Errorf("region width and height must be positive, got %q", region)
	}
	return out, nil
}

// checkLaunchable catches a typo before the program is handed to a shell on
// another process. zen-cap reports "no window matched", which is true and useless
// when the real answer is that the file is not there.
//
// Only a bare path or command is checked. A command line with arguments ("xterm
// -e top"), a pipeline or an environment prefix cannot be judged from its first
// token without guessing, and a wrong guess would refuse a working command.
func checkLaunchable(launch string) error {
	if strings.ContainsAny(launch, " ;|&'\"") {
		return nil
	}
	if strings.Contains(launch, "/") {
		info, err := os.Stat(launch)
		if err != nil {
			return fmt.Errorf("launch: %w (%s)", err, launch)
		}
		if info.IsDir() {
			return fmt.Errorf("launch: %s is a directory, not a program", launch)
		}
		if info.Mode()&0111 == 0 {
			return fmt.Errorf("launch: %s is not executable (chmod +x it, or launch a shell command)", launch)
		}
		return nil
	}
	if _, err := exec.LookPath(launch); err != nil {
		return fmt.Errorf("launch: %q is not an executable file and not in PATH", launch)
	}
	return nil
}

// anchorOutput resolves a relative output path against the workspace when there is
// one, and against the server's directory when there is not.
func anchorOutput(p, workspace string) string {
	if workspace != "" && !strings.HasPrefix(workspace, "zen-mcp-session-") {
		if abs, err := filepath.Abs(filepath.Join(workspace, p)); err == nil {
			return abs
		}
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	return abs
}

// HandleScreenshotCapture is action "screenshot": ask zen-cap for one frame and
// answer what it was a frame OF.
func HandleScreenshotCapture(ctx context.Context, workspace string, deps Deps, args map[string]any, start time.Time) *mcp.CallToolResult {
	cr, err := parseCaptureRequest(args, workspace)
	if err != nil {
		return toolresponse.WrapErrorWithContext(ctx, "capture", err, start)
	}
	apiAddr := getZenCapAPIAddress()

	if cr.mode == "collaborate" {
		return HandleCollaborateCapture(ctx, apiAddr, cr.outputPath, start, deps)
	}

	// The delay used to be the tool's own sleep before sending anything, which is
	// the right place for "wait before the app is even started" and the wrong one
	// for "wait for the app to paint". Both exist now and are different knobs.
	if cr.delay > 0 {
		select {
		case <-time.After(cr.delay):
		case <-ctx.Done():
			return toolresponse.WrapErrorWithContext(ctx, "capture", ctx.Err(), start)
		}
	}

	body := map[string]any{
		"output":    cr.outputPath,
		"region":    cr.region,
		"window":    cr.window,
		"pid":       cr.pid,
		"class":     cr.class,
		"title":     cr.title,
		"launch":    cr.launch,
		"clip_mode": cr.clipMode,
	}
	if cr.display != "" {
		body["display"] = cr.display
	}
	if cr.killAfter {
		body["kill_after"] = true
	}
	if cr.timeout > 0 {
		body["launch_timeout"] = cr.timeout.Seconds()
	}
	if cr.settle != nil {
		body["settle"] = *cr.settle
	}

	// A launch that waits for a slow app, then waits for it to paint, must not be
	// cut off by a client that assumed a screenshot is instant.
	wait := cr.timeout
	if wait == 0 {
		wait = defaultWindowWait // zen-cap's own default, which the budget must cover
	}
	budget := 25*time.Second + wait + cr.delay + killGrace
	if cr.settle != nil {
		budget += time.Duration(*cr.settle * float64(time.Second))
	} else if cr.launch != "" {
		budget += defaultPaintWait
	}
	data, _, err := postCapture(ctx, apiAddr, "/screenshot", body, budget)
	if err != nil {
		return toolresponse.WrapErrorWithContext(ctx, "capture", err, start)
	}

	out := map[string]any{"path": data["path"], "status": "success", "mode": cr.mode}
	// Everything zen-cap learned about the frame, in the tool's own spelling: the
	// pid is the handle for action "kill", and windowClass is what to pass as
	// "class" next time.
	for from, to := range map[string]string{
		"pid":                     "pid",
		"window_pid":              "windowPid",
		"window_id":               "windowId",
		"window_class":            "windowClass",
		"window_title":            "windowTitle",
		"matched_by":              "matchedBy",
		"display":                 "display",
		"virtual_display":         "virtualDisplay",
		"killed_app":              "killedApp",
		"stopped_virtual_display": "stoppedVirtualDisplay",
	} {
		if v, ok := data[from]; ok {
			out[to] = v
		}
	}
	// Naming a window and asking for the whole screen are contradictory, and which
	// one zen-cap honoured is worth saying out loud. Only when the caller chose the
	// mode: the default is "full", and every launch call would otherwise warn.
	if _, gotWindow := data["window_id"]; cr.modeGiven && cr.mode == "full" && gotWindow {
		out["note"] = "mode is full but a window was named or launched: the image is of that window (pass no mode, or mode=window, for the same result)"
	}
	return toolresponse.WrapSuccess(ctx, "capture", out, start)
}

// HandleCaptureWindows is action "windows": the answer to "why did it not find my
// window" is usually a class that is not the program's name. Listing what is
// actually on the display is faster than guessing one.
func HandleCaptureWindows(ctx context.Context, args map[string]any, start time.Time) *mcp.CallToolResult {
	display, _, err := strArg(args, "display")
	if err != nil {
		return toolresponse.WrapErrorWithContext(ctx, "capture", err, start)
	}
	path := "/automation/windows"
	if d := strings.TrimSpace(display); d != "" {
		path += "?display=" + url.QueryEscape(d)
	}
	data, _, err := getCapture(ctx, getZenCapAPIAddress(), path, 20*time.Second)
	if err != nil {
		return toolresponse.WrapErrorWithContext(ctx, "capture", err, start)
	}
	raw, _ := data["windows"].([]any)
	windows := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		w, ok := item.(map[string]any)
		if !ok {
			continue
		}
		entry := map[string]any{}
		for from, to := range map[string]string{
			"id_hex": "id", "id": "idNumber", "pid": "pid", "class": "class",
			"instance": "instance", "title": "title", "map_state": "mapState",
			"has_pixels": "hasPixels",
		} {
			if v, ok := w[from]; ok {
				entry[to] = v
			}
		}
		if t, ok := entry["title"].(string); ok {
			entry["title"] = clipTitle(t, 80)
		}
		if g, ok := w["geometry"].(map[string]any); ok {
			entry["w"], entry["h"] = g["w"], g["h"]
		}
		windows = append(windows, entry)
	}
	out := map[string]any{"status": "success", "count": len(windows), "windows": windows}
	if a, ok := data["active_window_id"]; ok {
		out["activeWindow"] = a
	}
	return toolresponse.WrapSuccess(ctx, "capture", out, start)
}

// clipTitle shortens a window title without cutting it in the middle of a
// multi-byte character, which byte-slicing a UTF-8 title does.
func clipTitle(title string, max int) string {
	r := []rune(title)
	if len(r) <= max {
		return title
	}
	return string(r[:max]) + "…"
}

// killGrace is how long a killed app gets to exit before it is killed outright.
const killGrace = 3 * time.Second

// HandleCaptureKill is action "kill": stop an app a previous capture started.
//
// It aims at the process group first, because the capture tool starts apps as
// group leaders and an app that forked helpers leaves them running otherwise.
func HandleCaptureKill(ctx context.Context, args map[string]any, start time.Time) *mcp.CallToolResult {
	pidVal, present, err := numArg(args, "pid")
	if err != nil {
		return toolresponse.WrapErrorWithContext(ctx, "capture", err, start)
	}
	target := int(pidVal)
	if !present || target <= 1 {
		return toolresponse.WrapErrorWithContext(ctx, "capture", fmt.Errorf(
			"kill needs a pid greater than 1: pass the pid a previous capture answered (or -p <pid>)"), start)
	}
	// Every one of these refuses a pid that would end the session making the
	// request. They are not hypothetical: asking to kill "the pid that launched my
	// app" and passing the wrong one takes the terminal, the agent and this server.
	switch target {
	case os.Getpid():
		return toolresponse.WrapErrorWithContext(ctx, "capture", fmt.Errorf(
			"kill: pid %d is the capture server itself; pass the pid a capture answered when it launched an app", target), start)
	case os.Getppid():
		return toolresponse.WrapErrorWithContext(ctx, "capture", fmt.Errorf(
			"kill: pid %d is the process that started this tool; stopping it ends the session", target), start)
	}
	if target == unix.Getpgrp() {
		return toolresponse.WrapErrorWithContext(ctx, "capture", fmt.Errorf(
			"kill: pid %d is the process group this tool runs in; stopping it takes the session with it", target), start)
	}
	if probeProcess(target) == procDenied {
		return toolresponse.WrapErrorWithContext(ctx, "capture", fmt.Errorf(
			"kill: pid %d exists but is not this user's to stop", target), start)
	}
	signal := func(sig unix.Signal) bool {
		if unix.Kill(-target, sig) == nil {
			return true
		}
		return unix.Kill(target, sig) == nil
	}
	if probeProcess(target) == procGone {
		return toolresponse.WrapSuccess(ctx, "capture", map[string]any{
			"pid": target, "killed": false, "alreadyGone": true, "status": "success",
		}, start)
	}
	if !signal(unix.SIGTERM) {
		return toolresponse.WrapErrorWithContext(ctx, "capture", fmt.Errorf(
			"cannot signal pid %d: it is not this user's process to stop", target), start)
	}
	deadline := time.Now().Add(killGrace)
	for time.Now().Before(deadline) {
		if !processRunning(target) {
			return toolresponse.WrapSuccess(ctx, "capture", map[string]any{
				"pid": target, "killed": true, "status": "success",
			}, start)
		}
		time.Sleep(100 * time.Millisecond)
	}
	signal(unix.SIGKILL)
	for i := 0; i < 20; i++ {
		if !processRunning(target) {
			return toolresponse.WrapSuccess(ctx, "capture", map[string]any{
				"pid": target, "killed": true, "forced": true, "status": "success",
			}, start)
		}
		time.Sleep(100 * time.Millisecond)
	}
	return toolresponse.WrapErrorWithContext(ctx, "capture", fmt.Errorf(
		"pid %d is still running after SIGTERM and SIGKILL", target), start)
}

// procState is what looking at a pid can tell apart.
type procState int

const (
	procGone procState = iota // no such process, or one already reaped
	procAlive
	procDenied // it exists; it is not this user's to signal
)

// probeProcess separates "gone" from "not yours": both fail signal 0, and
// answering "already gone, nothing to do" about a process that belongs to somebody
// else would report a cleanup that never happened.
//
// A zombie also answers signal 0 but is already dead; the launcher reaps its own
// children, so counting one as alive would burn the whole grace period.
func probeProcess(pid int) procState {
	switch err := unix.Kill(pid, 0); {
	case err == nil:
	case errors.Is(err, unix.ESRCH):
		return procGone
	case errors.Is(err, unix.EPERM):
		return procDenied
	default:
		return procGone
	}
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return procAlive // it answered signal 0 a moment ago; assume running
	}
	// "pid (comm) state ...", and comm may hold spaces and parentheses.
	fields := strings.Fields(string(stat[bytes.LastIndexByte(stat, ')')+1:]))
	if len(fields) > 0 && fields[0] == "Z" {
		return procGone
	}
	return procAlive
}

// processRunning reports whether the pid names a process that can still run.
func processRunning(pid int) bool { return probeProcess(pid) == procAlive }

// postCapture sends a JSON body to the zen-cap API and returns its answer, with
// an optional note about the request itself.
func postCapture(ctx context.Context, apiAddr, path string, body map[string]any, budget time.Duration) (map[string]any, string, error) {
	bodyBytes, err := json.Marshal(body)
	if err != nil {
		return nil, "", err
	}
	httpReq, err := http.NewRequestWithContext(ctx, "POST", fmt.Sprintf("http://%s%s", apiAddr, path), strings.NewReader(string(bodyBytes)))
	if err != nil {
		return nil, "", err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	return doCapture(ctx, httpReq, budget)
}

func getCapture(ctx context.Context, apiAddr, path string, budget time.Duration) (map[string]any, string, error) {
	httpReq, err := http.NewRequestWithContext(ctx, "GET", fmt.Sprintf("http://%s%s", apiAddr, path), nil)
	if err != nil {
		return nil, "", err
	}
	return doCapture(ctx, httpReq, budget)
}

func doCapture(ctx context.Context, httpReq *http.Request, budget time.Duration) (map[string]any, string, error) {
	client := &http.Client{Timeout: budget}
	resp, err := client.Do(httpReq)
	if err != nil {
		if os.IsTimeout(err) {
			return nil, "", fmt.Errorf("zen-cap did not answer within %s: %s", budget, err)
		}
		return nil, "", fmt.Errorf("zen-cap service is not running or not listening on %s: %w", httpReq.URL.Host, stripURLErr(err))
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var data map[string]any
	decErr := json.Unmarshal(body, &data)
	if resp.StatusCode != http.StatusOK {
		// Most failures answer JSON, but a bad value in the body is a plain-text
		// http.Error from zen-cap. Either way the reason belongs in the answer,
		// not a report about the shape of the reply.
		msg := strings.TrimSpace(string(body))
		if decErr == nil {
			if em, ok := data["error"].(string); ok && em != "" {
				msg = em
			} else if em, ok := data["message"].(string); ok && em != "" {
				msg = em
			}
		}
		if msg == "" {
			msg = resp.Status
		}
		return nil, "", fmt.Errorf("%s", msg)
	}
	if decErr != nil {
		return nil, "", fmt.Errorf("zen-cap answered %s with something that is not JSON: %v", resp.Status, decErr)
	}
	note := ""
	if n, ok := data["note"].(string); ok {
		note = n
	}
	return data, note, nil
}

// stripURLErr removes the request URL from a curl-style error so the answer says
// what failed instead of repeating the endpoint back.
func stripURLErr(err error) error {
	if uerr, ok := err.(*url.Error); ok {
		return uerr.Err
	}
	return err
}

var (
	zenCapAddrMu       sync.Mutex
	zenCapAddrCache    string
	zenCapAddrLoadedAt time.Time
	zenCapAddrCacheTTL = time.Minute
)

// getZenCapAPIAddress returns the zen-cap API address, re-reading the config
// at most once per minute (F12: the old code hit disk on every capture call).
func getZenCapAPIAddress() string {
	zenCapAddrMu.Lock()
	defer zenCapAddrMu.Unlock()
	if zenCapAddrCache != "" && time.Since(zenCapAddrLoadedAt) < zenCapAddrCacheTTL {
		return zenCapAddrCache
	}
	addr := readZenCapAPIAddress()
	zenCapAddrCache = addr
	zenCapAddrLoadedAt = time.Now()
	return addr
}

func readZenCapAPIAddress() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "localhost:4444"
	}
	configPath := filepath.Join(home, ".config", "zen-cap", "config.json")
	data, err := os.ReadFile(configPath)
	if err != nil {
		return "localhost:4444"
	}
	var cfg map[string]any
	if json.Unmarshal(data, &cfg) != nil {
		return "localhost:4444"
	}
	if addr, ok := cfg["api_address"].(string); ok && addr != "" {
		return strings.TrimSpace(addr)
	}
	return "localhost:4444"
}
