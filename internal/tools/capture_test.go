package tools

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

func resetZenCapCache() {
	zenCapAddrCache = ""
	zenCapAddrLoadedAt = time.Time{}
}

func writeZenCapConfig(t *testing.T, addr string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".config", "zen-cap")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(map[string]any{"api_address": addr})
	if err := os.WriteFile(filepath.Join(dir, "config.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestGetZenCapAPIAddressReadsConfig(t *testing.T) {
	resetZenCapCache()
	writeZenCapConfig(t, "192.168.1.50:5555")
	if got := getZenCapAPIAddress(); got != "192.168.1.50:5555" {
		t.Errorf("got %q, want configured address", got)
	}
}

func TestGetZenCapAPIAddressDefault(t *testing.T) {
	resetZenCapCache()
	t.Setenv("HOME", t.TempDir())
	if got := getZenCapAPIAddress(); got != "localhost:4444" {
		t.Errorf("got %q, want localhost:4444 default", got)
	}
}

// TestGetZenCapAPIAddressCaches pins F12: the address must not be re-read from
// disk on every capture call, even if the config file changes mid-TTL.
func TestGetZenCapAPIAddressCaches(t *testing.T) {
	resetZenCapCache()
	writeZenCapConfig(t, "127.0.0.1:1111")
	first := getZenCapAPIAddress()
	writeZenCapConfig(t, "127.0.0.1:2222")
	second := getZenCapAPIAddress()
	if first != "127.0.0.1:1111" || second != "127.0.0.1:1111" {
		t.Errorf("expected cached address, got first=%q second=%q", first, second)
	}
}

func TestGetZenCapAPIAddressRefreshesAfterTTL(t *testing.T) {
	resetZenCapCache()
	old := zenCapAddrCacheTTL
	zenCapAddrCacheTTL = -time.Second
	defer func() { zenCapAddrCacheTTL = old }()

	writeZenCapConfig(t, "a:1")
	getZenCapAPIAddress()
	writeZenCapConfig(t, "b:2")
	if got := getZenCapAPIAddress(); got != "b:2" {
		t.Errorf("expected refreshed address after TTL, got %q", got)
	}
}

// The tests below cover the request parsing in capture.go, where a value that a
// CLI wrapper sends as a string used to be dropped rather than converted.

func TestParseCaptureRequestReadsAWrapperStringNumber(t *testing.T) {
	// A CLI wrapper sends every flag as a string, and a pid read as a float64
	// became 0 in silence: the capture aimed at the wrong window and nobody was
	// told. "-p 12345 -d 3" must mean the number and the seconds.
	cr, err := parseCaptureRequest(map[string]any{"pid": "12345", "delay": "3", "timeout": "20", "settle": "0.5"}, "")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cr.pid != 12345 {
		t.Errorf("pid = %d, want 12345", cr.pid)
	}
	if cr.delay != 3*time.Second {
		t.Errorf("delay = %s, want 3s", cr.delay)
	}
	if cr.timeout != 20*time.Second {
		t.Errorf("timeout = %s, want 20s", cr.timeout)
	}
	if cr.settle == nil || *cr.settle != 0.5 {
		t.Errorf("settle = %v, want 0.5", cr.settle)
	}
}

func TestParseCaptureRequestSettleIsTriState(t *testing.T) {
	// Omitted means "retry a blank frame"; an explicit 0 means "grab now". They
	// cannot be confused, or a vision loop loses the paint wait.
	cr, err := parseCaptureRequest(map[string]any{}, "")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cr.settle != nil {
		t.Errorf("unsettle parse: settle = %v, want nil (auto)", *cr.settle)
	}
	cr, err = parseCaptureRequest(map[string]any{"settle": "0"}, "")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cr.settle == nil {
		t.Error("settle 0 must stay 0 (grab immediately), not fall back to auto")
	} else if *cr.settle != 0 {
		t.Errorf("settle = %v", *cr.settle)
	}
}

func TestParseCaptureRequestRejectsBadValues(t *testing.T) {
	cases := []struct {
		name string
		args map[string]any
		want string
	}{
		{"mode typo", map[string]any{"mode": "whole"}, "full, region, window, collaborate"},
		{"region shape", map[string]any{"mode": "region", "region": "10,20,30"}, `X,Y,W,H`},
		{"region number", map[string]any{"mode": "region", "region": "x,20,30,40"}, "not a number"},
		{"negative pid", map[string]any{"pid": "-1"}, "negative"},
		{"pid is not a number", map[string]any{"pid": "abc"}, "must be a number"},
		{"killAfter is not a bool", map[string]any{"killAfter": "maybe"}, "true or false"},
		{"launch that does not exist", map[string]any{"launch": "/nope/nope/nope"}, "no such file"},
		{"launch a directory", map[string]any{"launch": os.TempDir()}, "directory"},
		{"launch not executable", map[string]any{"launch": plainFile(t)}, "not executable"},
		{"launch not in PATH", map[string]any{"launch": "definitely-not-a-command-xyz"}, "not in PATH"},
	}
	for _, c := range cases {
		_, err := parseCaptureRequest(c.args, "")
		if err == nil {
			t.Errorf("%s: accepted %v", c.name, c.args)
			continue
		}
		if !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %q does not say %q", c.name, err, c.want)
		}
	}
}

func TestParseCaptureRequestDoesNotGuessAtACommandLine(t *testing.T) {
	// "xterm -e top" cannot be judged from its first token without guessing, and
	// a wrong guess would refuse a command that works. Only a bare path or command
	// is checked.
	for _, launch := range []string{"xterm -e top", "DISPLAY=:0 some-binary-that-does-not-exist-yet && true", "./script --flag"} {
		if _, err := parseCaptureRequest(map[string]any{"launch": launch}, ""); err != nil && strings.Contains(err.Error(), "launch:") {
			t.Errorf("%q rejected: %v", launch, err)
		}
	}
}

func TestParseCaptureRequestDefaults(t *testing.T) {
	cr, err := parseCaptureRequest(map[string]any{"mode": "window"}, "")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	// A window capture with nothing to go on means the window in front.
	if cr.window != "active" {
		t.Errorf("window = %q, want active", cr.window)
	}
	if !filepath.IsAbs(cr.outputPath) {
		t.Errorf("outputPath = %q, want absolute", cr.outputPath)
	}
	if !strings.HasPrefix(cr.outputPath, "/tmp/screenshot_") {
		t.Errorf("outputPath = %q, want the /tmp default", cr.outputPath)
	}
	// mode=window plus a launch is not "the active window" as well.
	cr, err = parseCaptureRequest(map[string]any{"mode": "window", "launch": os.Args[0]}, "")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cr.window != "" {
		t.Errorf("window = %q, want empty so the launched app is the target", cr.window)
	}
	// A relative output path lands in the project the server was started in.
	cr, err = parseCaptureRequest(map[string]any{"outputPath": "shot.png"}, "")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if !filepath.IsAbs(cr.outputPath) || filepath.Base(cr.outputPath) != "shot.png" {
		t.Errorf("outputPath = %q, want an absolute shot.png", cr.outputPath)
	}
}

func TestParseCaptureRequestInteractiveRegionIsNotParsedAsNumbers(t *testing.T) {
	cr, err := parseCaptureRequest(map[string]any{"region": "interactive"}, "")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cr.region != "interactive" {
		t.Errorf("region = %q", cr.region)
	}
	// mode=region with no region means the on-screen pick, as before.
	if cr, err = parseCaptureRequest(map[string]any{"mode": "region"}, ""); err != nil || cr.region != "interactive" {
		t.Errorf("mode=region: %+v, %v", cr, err)
	}
}

func TestProcessRunning(t *testing.T) {
	if !processRunning(os.Getpid()) {
		t.Error("this test process is not running")
	}
	if processRunning(0x7FFFFFF0) {
		t.Error("a pid nobody can have reports as running")
	}
	// A process that exited and was reaped is gone. A zombie would still answer
	// signal 0, and counting it as alive would burn a whole kill grace period.
	cmd := exec.Command("/bin/sh", "-c", "exit 0")
	if err := cmd.Start(); err != nil {
		t.Skipf("cannot start a helper process: %v", err)
	}
	pid := cmd.Process.Pid
	if err := cmd.Wait(); err != nil {
		t.Skipf("helper process did not exit cleanly: %v", err)
	}
	if processRunning(pid) {
		t.Errorf("reaped pid %d reports as running", pid)
	}
}

func TestStrNumBoolArgErrors(t *testing.T) {
	if _, _, err := strArg(map[string]any{"a": 1}, "a"); err == nil || !strings.Contains(err.Error(), "must be text") {
		t.Errorf("strArg(1) = %v", err)
	}
	if v, present, err := numArg(map[string]any{"a": "  "}, "a"); err != nil || present || v != 0 {
		t.Errorf("numArg(blank) = %v,%v,%v", v, present, err)
	}
	if v, present, err := boolArg(map[string]any{"a": "no"}, "a"); err != nil || !present || v {
		t.Errorf("boolArg(no) = %v,%v,%v", v, present, err)
	}
	if _, present := mustBool(t, map[string]any{}, "a"); present {
		t.Error("an absent bool must report as absent")
	}
}

func mustBool(t *testing.T, args map[string]any, key string) (bool, bool) {
	t.Helper()
	v, present, err := boolArg(args, key)
	if err != nil {
		t.Fatalf("boolArg(%q): %v", key, err)
	}
	return v, present
}

func plainFile(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	name := filepath.Join(dir, "not-an-executable")
	if err := os.WriteFile(name, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	return name
}

func TestParseCaptureRequestAnchorsOutputAtTheWorkspace(t *testing.T) {
	// "shot.png" means the project the agent is working in, not the directory the
	// server process happened to be started in.
	cr, err := parseCaptureRequest(map[string]any{"outputPath": "shots/shot.png"}, "/work/proj")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cr.outputPath != "/work/proj/shots/shot.png" {
		t.Errorf("outputPath = %q, want /work/proj/shots/shot.png", cr.outputPath)
	}
	// An absolute path is left alone, and a session workspace is no directory.
	if cr, err = parseCaptureRequest(map[string]any{"outputPath": "/tmp/x.png"}, "/work/proj"); err != nil || cr.outputPath != "/tmp/x.png" {
		t.Errorf("absolute outputPath = %q, %v", cr.outputPath, err)
	}
	if cr, err = parseCaptureRequest(map[string]any{"outputPath": "x.png"}, "zen-mcp-session-deadbeef"); err != nil || !filepath.IsAbs(cr.outputPath) {
		t.Errorf("session workspace outputPath = %q, %v", cr.outputPath, err)
	}
}

func TestParseCaptureRequestRefusesWhatCannotBeClicked(t *testing.T) {
	// An on-screen region pick on a headless screen this call starts is a request
	// waiting for a click that nobody will ever make.
	_, err := parseCaptureRequest(map[string]any{"mode": "region", "display": "xvfb"}, "")
	if err == nil || !strings.Contains(err.Error(), "needs someone to draw") {
		t.Errorf("interactive region on xvfb: %v", err)
	}
	_, err = parseCaptureRequest(map[string]any{"window": "interactive", "display": "xvfb:800x600"}, "")
	if err == nil || !strings.Contains(err.Error(), "needs someone to draw") {
		t.Errorf("interactive window on xvfb: %v", err)
	}
	// A display somebody can see is still allowed to ask for a pick.
	if _, err = parseCaptureRequest(map[string]any{"mode": "region", "display": ":55"}, ""); err != nil {
		t.Errorf("interactive region on :55: %v", err)
	}
}

func TestParseCaptureRequestRejectsAbsurdNumbers(t *testing.T) {
	cases := []struct {
		key  string
		args map[string]any
	}{
		{"fractional pid", map[string]any{"pid": "12.5"}},
		{"huge timeout", map[string]any{"timeout": "99999"}},
		{"huge settle", map[string]any{"settle": "99999"}},
		{"negative settle", map[string]any{"settle": "-1"}},
		{"negative delay", map[string]any{"delay": "-2"}},
		{"bad clipMode", map[string]any{"clipMode": "shout"}},
	}
	for _, c := range cases {
		if _, err := parseCaptureRequest(c.args, ""); err == nil {
			t.Errorf("%s: accepted %v", c.key, c.args)
		}
	}
}

func TestClipTitleIsRuneSafe(t *testing.T) {
	// A window title is somebody's UI text; cutting it in the middle of a
	// multi-byte character puts replacement characters in the answer.
	title := strings.Repeat("é", 100)
	got := clipTitle(title, 10)
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("clipTitle did not shorten: %q", got)
	}
	if !utf8.ValidString(strings.TrimSuffix(got, "…")) {
		t.Errorf("clipTitle split a rune: %q", got)
	}
	if len([]rune(got)) != 11 {
		t.Errorf("clipTitle length = %d runes, want 10 + ellipsis", len([]rune(got)))
	}
}

func TestHandleCaptureKillRefusesThePidsThatEndTheSession(t *testing.T) {
	// These three are one typo away from stopping the agent mid-sentence, and
	// passing the wrong number to "-p <pid>" is exactly that typo. The message is
	// what carries a failure in this tool, so assert on it.
	cases := map[string]struct {
		pid  int
		want string
	}{
		"the server itself": {os.Getpid(), "capture server itself"},
		"its parent":        {os.Getppid(), "process that started this tool"},
		"its own group":     {int(unix.Getpgrp()), "process group this tool runs in"},
	}
	for name, c := range cases {
		res := HandleCaptureKill(context.Background(), map[string]any{"pid": float64(c.pid)}, time.Now())
		if text := resultText(t, res); !strings.Contains(text, c.want) {
			t.Errorf("%s: pid %d was not refused with %q:\n%s", name, c.pid, c.want, text)
		}
	}
}

func TestHandleCaptureKillRefusesANonPid(t *testing.T) {
	res := HandleCaptureKill(context.Background(), map[string]any{}, time.Now())
	if text := resultText(t, res); !strings.Contains(text, "needs a pid") {
		t.Errorf("no pid:\n%s", text)
	}
	res = HandleCaptureKill(context.Background(), map[string]any{"pid": "not-a-number"}, time.Now())
	if text := resultText(t, res); !strings.Contains(text, "must be a number") {
		t.Errorf("junk pid:\n%s", text)
	}
}

func TestProbeProcessSeparatesGoneFromDenied(t *testing.T) {
	if got := probeProcess(os.Getpid()); got != procAlive {
		t.Errorf("this process: %v", got)
	}
	if got := probeProcess(0x7FFFFFF0); got != procGone {
		t.Errorf("nobody's pid: %v", got)
	}
	// A reaped child is gone, not "running": a kill that waits on one would burn
	// its whole grace period on a process that already stopped.
	cmd := exec.Command("/bin/sh", "-c", "exit 0")
	if err := cmd.Start(); err != nil {
		t.Skipf("cannot start a helper: %v", err)
	}
	pid := cmd.Process.Pid
	_ = cmd.Wait()
	if got := probeProcess(pid); got != procGone {
		t.Errorf("reaped pid %d: %v, want gone", pid, got)
	}
}
