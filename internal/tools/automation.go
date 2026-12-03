package tools

// The automation tool is the zen-mcp client for zen-cap's /automation HTTP API —
// the sibling of the capture tool (capture.go), talking to the same daemon through
// the same address seam (getZenCapAPIAddress). Field and endpoint names are copied
// from zen-cap's ZEN_CAP_SERVER_API.md / AUTOMATION_API.md, which are the contract.
//
// Two rules shape this file:
//
//  1. The MCP wrapper cuts a call at ~60 s (server/patch.go WrapHandlerWithTimeout)
//     while zen-cap would KEEP DRIVING THE DESKTOP — an exec is not cancelled when
//     the client hangs up (RunOptions carries no ctx and spec.stop is nil, see
//     zen-cap api_automation.go:930-969). So a blocking call (exec) gets its
//     `timeout` clamped to the tool's remaining window minus a margin AND minus the
//     time the daemon may spend QUEUED for the pointer lock (the run's own clock
//     starts after that wait), a requested timeout that cannot fit is refused with a
//     pointer at run+status, and a window that closes mid-run says "the desktop may
//     still be moving" — never "the service is not running".
//  2. JSON-supplied work must be size-bounded before it is marshalled: zen-cap's
//     own history has a runaway `loop` with inline screenshots that measured 45.8
//     GB of base64 (AUTOMATION_API.md, screenshot step). We cap the step count and
//     the request body bytes, and we strip base64 from responses on the way out.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"zen-mcp/internal/toolresponse"

	mcp "github.com/mark3labs/mcp-go/mcp"
)

const (
	// automationMargin is the wall-clock the response still needs after zen-cap
	// stops: the request timeout is clamped to (deadline - now) minus this.
	automationMargin = 3 * time.Second
	// automationQueueAllowance is the wall-clock a request can spend WAITING before
	// zen-cap starts driving: the daemon takes the cross-process per-display pointer
	// lock before it resolves the window and again inside its own gate, and each wait
	// runs up to api_pointer_lock_wait_seconds (default 30 s — zen-cap
	// pkg/config/config.go DefaultPointerLockWaitSeconds / pkg/automation
	// DefaultPointerLockWait). The run's own `timeout` clock only starts AFTER that
	// wait, because the watchdog lives in RunSteps (pkg/automation/run.go) — so every
	// budget here is queue + run + response, never run + response. If an operator
	// RAISES api_pointer_lock_wait_seconds above 30 s, raise this constant to match
	// (or lower the daemon's): an under-sized allowance drops the response while the
	// run is still queued or barely started. (The in-process gate has no timer of its
	// own — it waits on the caller's context — so it is bounded by this budget rather
	// than by config; and two pointer-lock waits in a pathological contention can
	// exceed one allowance, which is the same knob to turn.)
	automationQueueAllowance = 30 * time.Second
	// automationServerDefaultTimeout is zen-cap's default for a blocking exec
	// (ZEN_CAP_SERVER_API.md: "A single background pass with no timeout keeps the
	// blocking default of 30s"). Used only to size the HTTP budget when the caller
	// did not name one and the call window is wider than it.
	automationServerDefaultTimeout = 30 * time.Second
	// automationListTimeout bounds the non-blocking actions (run/status/abort/lists).
	// A cut-off status GET is harmless: the background run keeps going either way.
	automationListTimeout = 15 * time.Second
	// automationDefaultStatusWait is the long-poll used when `wait` is not given.
	automationDefaultStatusWait = 10 * time.Second

	// automationMaxSteps caps a `steps` array before anything is marshalled. A
	// loop-free batch this large is already past what an agent should send in one
	// call; over the cap is a refusal, not a truncation.
	automationMaxSteps = 256
	// automationMaxRequestBytes caps the body we are about to POST.
	automationMaxRequestBytes = 1 << 20 // 1 MiB, the bridge.go body cap applied to requests
	// automationMinSendableTimeout is the smallest clamped timeout this tool will
	// print. The clamped value is rendered at millisecond resolution and zen-cap
	// answers "0s" with 400 "timeout must be positive" (api_automation.go:1018-1020
	// runTimeout) — a wall-clock report an agent cannot act on, where the refusal
	// below tells it to use run+status. Anything under 2 ms is refused instead.
	automationMinSendableTimeout = 2 * time.Millisecond
	// automationMaxResponseBytes bounds EVERY response body we read — success and
	// error alike, because zen-cap's failure envelope INLINES THE SAME PARTIAL TRACE
	// a success does (execErrorResponse, zen-cap api_automation.go:538-545,573-579). One cap
	// for both, so a 400 can never be truncated where a 200 would fit.
	//
	// The number is the server's own arithmetic, not a guess:
	//
	//   4096 trace entries   (pkg/automation/run.go maxTrackedResults)
	//     x 8 KiB            (maxTraceRefBytes: a payload of AT MOST this size is
	//                         EXEMPT from the run's 16 MiB byte budget — run.go:873,
	//                         `len(r.Data) > maxTraceRefBytes &&` — so 4096 of them
	//                         are legal and the 16 MiB figure does not bound them)
	//   = 32 MiB of step `data`
	//     + ~1 KiB per entry of small fields (index/action/ok/error/path/x/y) = 4 MiB
	//     + the log: maxTrackedLogs 2048 (exec) / the 4000-line retained tail
	//       (GET /automation/run), a generous 1 KiB a line                      = 4 MiB
	//     + envelope, variables, window state, slack                            = 1-2 MiB
	//                                                                            ~41 MiB
	//
	// Rounded up to 48 MiB. A body bigger than that did not come from the engine, so
	// saying so is always the honest answer — and saying it is the point: the old
	// 17 MiB cap truncated a legal ~32 MiB trace and reported "non-JSON body (HTTP
	// 200)" AFTER the desktop had been driven.
	//
	// The alternative, streaming the decode, was rejected: the tool strips base64 out
	// of the decoded value and re-marshals it for the model, so the whole decoded
	// document is in memory either way — a streaming decode would move the bytes,
	// not bound them, and would lose the "we read exactly the cap" truncation signal.
	automationMaxResponseBytes = 48 << 20
)

// automationActions is the accepted `action` set; the switch in dispatchAutomation
// must cover every entry (TestAutomationSchemaEnumMatchesTheDispatchSwitch parses the
// cases and diffs them against the enum, so a missing case is a test failure).
var automationActions = []string{
	"exec", "validate", "run", "status", "abort",
	"runs", "state", "scripts", "actions", "windows", "window", "files",
}

// zenCapError carries zen-cap's machine-readable `code` to the model, which is the
// deviation from capture.go:241-249 (that path keeps only the message and drops the
// code). The rendering follows the webserver precedent (webserver.go:1147-1153):
// the code lives IN the message string — "(code busy_timeout)" — so an agent can
// branch on it, and errors.As works for tests.
type zenCapError struct {
	Status  int    // HTTP status, 0 for transport errors
	Code    string // zen-cap's code: busy_timeout, window_not_found, pointer_busy, ...
	Message string // the server's `error` text, or a stand-in
	// Result is the PARTIAL ANSWER an error body still carries. zen-cap's
	// execErrorResponse inlines the run report on purpose (api_automation.go:538-545,573-579,
	// ZEN_CAP_SERVER_API.md "Response (Error)"): `steps`, `step_index`, the matched
	// `x`/`y`, `run_id`, `variables`, `last_found` — the exact data an agent needs to
	// resume. nil when the body was only an envelope ({status,error,code}), which is
	// every non-exec failure (busy_timeout, bad_request, …).
	Result map[string]any
}

func (e *zenCapError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("zen-cap automation: %s (code %s)", e.Message, e.Code)
	}
	return "zen-cap automation: " + e.Message
}

// AutomationCodeOf mirrors webserver.CodeOf: the code carried by a zen-cap error, "" otherwise.
func AutomationCodeOf(err error) string {
	var zc *zenCapError
	if errors.As(err, &zc) {
		return zc.Code
	}
	return ""
}

func defAutomation(workspace string, deps Deps) ToolDef {
	return ToolDef{
		Name:        "automation",
		Title:       "Zen-Cap Desktop Automation",
		Description: "Drive the zen-cap automation API on the local daemon. exec/validate are synchronous and must fit the call window: a blocking exec is clamped to (window - 3 s margin - 30 s pointer-lock queue), i.e. ~27 s in the default 60 s window, and a longer request is refused — use action \"run\" then poll with action \"status\" (a log cursor, not SSE). Branch on the error `code` in the answer: busy_timeout (another injector holds the per-display pointer lock — zen-cap serialises every process that moves the pointer; wait or retry), window_not_found / window_gone (re-resolve the window; a loop is the right answer), no_display / x_error (the target is not an X display, or X died), timeout (the run hit its own ceiling or api_max_run_duration_seconds), input_disabled (deny_api_input is on), run_not_found (ids are per-process: read the id out of the run answer, 30-min window), step_failed (the answer still carries the partial trace: steps, step_index, x/y, variables — resume from there). Note that an ABORTED run answers HTTP 200 with ok:false and code \"aborted\" — a 200 is not a success here. A non-x11 target (adb/wda/vnc/vfb) cannot use the x11-only actions (GET /automation/actions marks them x11_only). Step vocabulary: GET /automation/actions. action \"run\" caveats: loop:true refuses inline steps with no class/title selector, and refuses window_id, pid, launch and the \"active\"/whole-screen window aliases (a round must be re-findable); a SINGLE-PASS background run keeps the blocking 30 s ceiling unless timeout:\"none\". Screenshot steps return file paths; inline base64 is stripped from responses.",
		Schema: jsonSchema(map[string]any{
			"action":        strEnumProp("Action", automationActions),
			"steps":         map[string]any{"type": "array", "items": map[string]any{"type": "object"}, "description": "Inline step list (the YAML script vocabulary). Capped at 256 steps / 1 MiB of body."},
			"script":        strProp("Stored automation name or file under automation_dir (alternative to steps)"),
			"vars":          map[string]any{"type": "object", "description": "Variables to seed the run with (${name} interpolation)"},
			"last_found":    map[string]any{"type": "object", "description": `Seed "the last match" for a bare click: {"x":..,"y":..}`},
			"target":        map[string]any{"type": "object", "description": "Backend selector: {type: x11|adb|wda|vnc|vfb, display, host, port, serial, scale, ...}"},
			"display":       strProp("X display for the run, e.g. \":0\". Also forwarded as ?display= by action window/windows/state/abort — abort releases held buttons on the display NAMED (or the daemon's own $DISPLAY), so leaving it out of an abort of a run on :55 frees buttons on the wrong screen"),
			"window":        strProp("Window selector: \"active\", an id, or a title/class fragment"),
			"window_id":     strProp("Explicit window id (decimal or 0x…); takes precedence over window. Also the id for action=window"),
			"pid":           intProp("Target by process id"),
			"class":         strProp("WM_CLASS substring"),
			"title":         strProp("Window title substring"),
			"launch":        strProp("Command to start, then wait for its window"),
			"no_activate":   boolProp("true = never raise or focus the window"),
			"timeout":       strProp("Ceiling for a blocking exec, or for ONE round of run (Go duration, e.g. \"20s\"; run also takes \"none\"). Ignored by action validate, which has no server-side timeout field. Clamped to the call window minus the pointer-lock queue; refused if it cannot fit — use run+status"),
			"stop_on_error": boolProp("exec: stop at the first failed step (default true)"),
			"with_log":      boolProp("exec: include the run's log lines in the response (only POST /automation/exec reads it; a background run's log comes back through action status)"),
			"loop":          boolProp("run: restart the script when a round ends"),
			"between":       strProp("run: pause between loop rounds (default 5s)"),
			"run_id":        strProp("Background run id for status; abort names one run when set, aborts every in-flight + looping run when empty"),
			"since":         intProp("status: log cursor from the previous answer's `next` (cheap incremental polling)"),
			"trace":         boolProp("status: include the finished round's step trace in the answer (?trace=1)"),
			"wait":          strProp("status: long-poll duration (default 10s); returns as soon as the run ends"),
			"valid":         boolProp("scripts: filter by runnable (true) / broken (false)"),
			"kind":          strProp("files: filter by image|video|text|other"),
			"limit":         intProp("files: newest-first count, 1..500 (default 50)"),
		}, []string{"action"}),
		Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return HandleAutomation(ctx, workspace, deps, req), nil
		},
	}
}

func HandleAutomation(ctx context.Context, workspace string, deps Deps, req mcp.CallToolRequest) *mcp.CallToolResult {
	start := time.Now()
	args := req.GetArguments()
	action, _ := args["action"].(string)

	data, err := dispatchAutomation(ctx, action, args)
	if err != nil {
		// A zen-cap failure whose body still carries a RESULT (the partial trace of a
		// failed exec, the variables it had built, the coordinates it matched) goes
		// out through the same rendering path a success uses, with ok:false + code +
		// error added: an error TEXT cannot carry "how far did it get", and that is
		// the half of the answer the agent needs to resume (the request.go precedent
		// of returning the body as the answer). A plain envelope (busy_timeout,
		// bad_request) has nothing to say that is not in the message, so it stays on
		// the normal error path and keeps its retry suggestion.
		var zc *zenCapError
		if errors.As(err, &zc) && len(zc.Result) > 0 {
			return toolresponse.WrapSuccess(ctx, "automation", zc.Result, start)
		}
		return toolresponse.WrapErrorWithContext(ctx, "automation", err, start)
	}
	return toolresponse.WrapSuccess(ctx, "automation", data, start)
}

func dispatchAutomation(ctx context.Context, action string, args map[string]any) (map[string]any, error) {
	switch action {
	case "exec":
		return automationExec(ctx, args)
	case "validate":
		return automationValidate(ctx, args)
	case "run":
		return automationRun(ctx, args)
	case "status":
		return automationStatus(ctx, args)
	case "abort":
		return automationAbort(ctx, args)
	case "runs":
		return automationGET(ctx, "/automation/runs", nil)
	case "state":
		// ?display= is how state is read for a screen other than the daemon's own
		// (connectQuery at zen-cap api_automation.go:1266).
		q := url.Values{}
		automationAddDisplay(q, args)
		return automationGET(ctx, "/automation/state", q)
	case "actions":
		return automationGET(ctx, "/automation/actions", nil)
	case "windows":
		q := url.Values{}
		automationAddDisplay(q, args)
		return automationGET(ctx, "/automation/windows", q)
	case "scripts":
		q := url.Values{}
		if v, ok := args["valid"].(bool); ok {
			q.Set("valid", strconv.FormatBool(v))
		}
		return automationGET(ctx, "/automation/scripts", q)
	case "window":
		q := url.Values{}
		if id := automationStrArg(args, "window_id"); id != "" {
			q.Set("id", id)
		}
		if c := automationStrArg(args, "class"); c != "" {
			q.Set("class", c)
		}
		if t := automationStrArg(args, "title"); t != "" {
			q.Set("title", t)
		}
		if pid, ok := args["pid"].(float64); ok && int(pid) != 0 {
			q.Set("pid", strconv.Itoa(int(pid)))
		}
		if len(q) == 0 {
			return nil, fmt.Errorf(`action "window" needs window_id (or class/title/pid); GET /automation/windows lists windows`)
		}
		automationAddDisplay(q, args)
		return automationGET(ctx, "/automation/window", q)
	case "files":
		q := url.Values{}
		if k := automationStrArg(args, "kind"); k != "" {
			q.Set("kind", k)
		}
		if l, ok := args["limit"].(float64); ok && int(l) != 0 {
			q.Set("limit", strconv.Itoa(int(l)))
		}
		return automationGET(ctx, "/automation/files", q)
	default:
		return nil, fmt.Errorf("Unknown action: %s (expected one of: %s)", action, strings.Join(automationActions, ", "))
	}
}

// ---- blocking calls -------------------------------------------------------------

func automationExec(ctx context.Context, args map[string]any) (map[string]any, error) {
	body, err := automationExecBody(args)
	if err != nil {
		return nil, err
	}
	// `with_log` lives here and not in the shared body: POST /automation/exec is the
	// one handler that reads it (zen-cap api_automation.go:569,581 — it decides
	// whether res.Log survives the envelope). A background run ignores it; its log
	// comes back through action "status".
	if v, ok := args["with_log"].(bool); ok {
		body["with_log"] = v
	}
	// Clamp the daemon-side timeout to our own remaining window BEFORE sending:
	// zen-cap must stop driving the desktop before the MCP wrapper drops this call.
	sendTimeout, budget, err := automationExecTimeout(ctx, automationStrArg(args, "timeout"))
	if err != nil {
		return nil, err
	}
	if sendTimeout != "" {
		body["timeout"] = sendTimeout
	}
	raw, err := automationMarshalBody(body)
	if err != nil {
		return nil, err
	}
	data, aerr := automationRequest(ctx, http.MethodPost, "/automation/exec", raw, budget)
	if aerr != nil {
		return nil, aerr
	}
	automationStripInline(data)
	return data, nil
}

func automationValidate(ctx context.Context, args map[string]any) (map[string]any, error) {
	if _, err := automationStepsArg(args); err != nil {
		return nil, err
	}
	body := map[string]any{}
	if s, ok := args["steps"]; ok && s != nil {
		body["steps"] = s
	}
	if v := automationStrArg(args, "script"); v != "" {
		body["script"] = v
	}
	// validateRequest takes class/title so a step may inherit the window selector
	// exactly as the eventual run would (ZEN_CAP_SERVER_API.md, /automation/validate).
	if v := automationStrArg(args, "class"); v != "" {
		body["class"] = v
	}
	if v := automationStrArg(args, "title"); v != "" {
		body["title"] = v
	}
	raw, err := automationMarshalBody(body)
	if err != nil {
		return nil, err
	}
	// Validation opens no display, moves no pointer and takes no queue: it is the one
	// blocking POST that needs no pointer-lock allowance in its budget. It also has
	// no `timeout` FIELD (validateRequest is steps|script + class/title, zen-cap
	// api_automation.go:111-119), so the `timeout` argument is deliberately not
	// forwarded here — the client budget below is all that bounds it.
	budget := automationListTimeout
	if deadline, ok := ctx.Deadline(); ok {
		if left := time.Until(deadline) - automationMargin; left >= automationMinSendableTimeout {
			budget = left
		} else {
			return nil, fmt.Errorf("the remaining call window (%v) is smaller than the %s safety margin; there is no time left to even POST /automation/validate — retry once the current run is over (action \"state\" says whether one is)",
				time.Until(deadline).Truncate(time.Millisecond), automationMargin)
		}
	}
	data, aerr := automationRequest(ctx, http.MethodPost, "/automation/validate", raw, budget)
	if aerr != nil {
		return nil, aerr
	}
	return data, nil
}

// automationRun starts a background bot. zen-cap's RunRequest embeds ExecRequest
// (api_run.go `type RunRequest struct { ExecRequest; ... }`), so `steps` is accepted
// here exactly as by exec — the doc says so too ("everything /automation/exec takes").
// The call itself is non-blocking: no timeout clamp (a background round may outlive
// it by design), only a bounded client. What `timeout` means here is NOT what it means
// for exec: it bounds ONE round, and only `loop: true` with no timeout is unbounded —
// a SINGLE-PASS background run keeps the blocking default ceiling (api_run.go:687-690,
// `if req.Loop && req.Timeout == "" { spec.timeout = 0 }`), so a one-shot bot longer
// than 30 s has to say timeout: "none" or be polled by id.
func automationRun(ctx context.Context, args map[string]any) (map[string]any, error) {
	body, err := automationExecBody(args)
	if err != nil {
		return nil, err
	}
	if v, ok := args["loop"].(bool); ok {
		body["loop"] = v
	}
	if v := automationStrArg(args, "between"); v != "" {
		body["between"] = v
	}
	if v := automationStrArg(args, "timeout"); v != "" {
		// For a run, `timeout` bounds ONE round; "none" is accepted here and not by
		// exec. Validate it unless it is the literal "none".
		if v != "none" {
			if _, perr := time.ParseDuration(v); perr != nil {
				return nil, fmt.Errorf("timeout %q is not a Go duration (e.g. \"30s\") or \"none\": %v", v, perr)
			}
		}
		body["timeout"] = v
	}
	raw, err := automationMarshalBody(body)
	if err != nil {
		return nil, err
	}
	data, aerr := automationRequest(ctx, http.MethodPost, "/automation/run", raw, automationListTimeout)
	if aerr != nil {
		return nil, aerr
	}
	if id, ok := data["run_id"].(string); ok && id != "" {
		data["hint"] = fmt.Sprintf(`poll with automation({action: "status", run_id: %q, since: 0}) and stop it with automation({action: "abort", run_id: %q})`, id, id)
	}
	return data, nil
}

// automationStatus is the polling half: GET /automation/run?id=&since=&wait=&trace=.
// `next` from the answer feeds the next call's `since`. Not stream=1: SSE cannot be
// delivered by a one-shot MCP call.
func automationStatus(ctx context.Context, args map[string]any) (map[string]any, error) {
	id := automationStrArg(args, "run_id")
	if id == "" {
		return nil, fmt.Errorf(`status needs run_id (the id POST /automation/run returned); action "runs" lists them`)
	}
	q := url.Values{"id": []string{id}}
	// ?trace=1 (zen-cap api_run.go:901, snapshot(since, trace=="1")) is the ONLY way a
	// background run's step trace reaches a client: without it a finished round's
	// steps are unreachable through this tool.
	if v, ok := args["trace"].(bool); ok && v {
		q.Set("trace", "1")
	}
	if s, ok := args["since"].(float64); ok {
		if s < 0 || s != float64(int64(s)) {
			return nil, fmt.Errorf("since must be a non-negative integer, got %v", s)
		}
		q.Set("since", strconv.FormatInt(int64(s), 10))
	}
	wait := automationDefaultStatusWait
	if w := automationStrArg(args, "wait"); w != "" {
		d, err := time.ParseDuration(w)
		if err != nil {
			return nil, fmt.Errorf("wait %q is not a Go duration (e.g. \"10s\"): %v", w, err)
		}
		wait = d
	}
	// A long-poll is fine to truncate (nothing is cancelled by our side giving up —
	// the bot keeps running), but it must not outlive the wrapper.
	if deadline, ok := ctx.Deadline(); ok {
		if left := time.Until(deadline) - automationMargin; wait > left {
			if left <= 0 {
				left = 0
			}
			wait = left
		}
	}
	if wait > 0 {
		q.Set("wait", wait.String())
	}
	data, aerr := automationRequest(ctx, http.MethodGet, "/automation/run?"+q.Encode(), nil, wait+automationMargin)
	if aerr != nil {
		return nil, aerr
	}
	automationStripInline(data)
	return data, nil
}

// automationAbort names one run or, with an empty run_id, posts the documented
// "abort every in-flight run and every looping background run" body. A single-pass
// background run is the one thing a body-less abort leaves alone — the description
// and the server doc both say to stop those by id.
func automationAbort(ctx context.Context, args map[string]any) (map[string]any, error) {
	body := map[string]any{}
	if id := automationStrArg(args, "run_id"); id != "" {
		body["run_id"] = id
	}
	raw, err := automationMarshalBody(body)
	if err != nil {
		return nil, err
	}
	// The display matters on an ABORT, not just on a run: after cancelling the runs
	// the daemon releases the HELD BUTTONS on ?display= — or on its own $DISPLAY when
	// the request names none (zen-cap api_automation.go:1359-1366). Aborting a run on
	// :55 without the display therefore releases the mouse on the wrong screen and
	// leaves the buttons down where they were pressed.
	q := url.Values{}
	automationAddDisplay(q, args)
	path := "/automation/abort"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	data, aerr := automationRequest(ctx, http.MethodPost, path, raw, automationListTimeout)
	if aerr != nil {
		return nil, aerr
	}
	return data, nil
}

// automationAddDisplay copies the `display` argument into q as ?display=, the form the
// server reads in connectQuery (zen-cap api_automation.go:1372-1379) and when it
// releases held buttons on an abort (:1359-1366). Nothing is added when the caller
// named no display — the daemon's own $DISPLAY is used then, as before.
func automationAddDisplay(q url.Values, args map[string]any) {
	if d := automationStrArg(args, "display"); d != "" {
		q.Set("display", d)
	}
}

// ---- body / size / timeout discipline -------------------------------------------

// automationStrArg reads a string argument; the key also appears in the schema
// (additionalProperties:false makes a missing declaration a silent contract break,
// and automation_test.go pins schema vs. reads).
func automationStrArg(args map[string]any, key string) string {
	v, _ := args[key].(string)
	return strings.TrimSpace(v)
}

// automationStepsArg returns the bounded, decoded `steps` list (nil when absent).
func automationStepsArg(args map[string]any) ([]any, error) {
	raw, ok := args["steps"]
	if !ok || raw == nil {
		return nil, nil
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("steps must be an array of step objects")
	}
	if len(list) > automationMaxSteps {
		return nil, fmt.Errorf("steps has %d entries, over this tool's cap of %d; split the work across calls or store it as a script and pass script:", len(list), automationMaxSteps)
	}
	for i, s := range list {
		if _, ok := s.(map[string]any); !ok {
			return nil, fmt.Errorf("steps[%d] is not an object: %v", i, s)
		}
	}
	return list, nil
}

// automationExecBody assembles the shared exec/run request body. Keys are verbatim
// from ZEN_CAP_SERVER_API.md's exec request schema.
func automationExecBody(args map[string]any) (map[string]any, error) {
	steps, err := automationStepsArg(args)
	if err != nil {
		return nil, err
	}
	body := map[string]any{}
	if steps != nil {
		body["steps"] = steps
	}
	if v := automationStrArg(args, "script"); v != "" {
		body["script"] = v
	}
	if v := automationStrArg(args, "window"); v != "" {
		body["window"] = v
	}
	if v := automationStrArg(args, "window_id"); v != "" {
		body["window_id"] = v
	}
	if v := automationStrArg(args, "class"); v != "" {
		body["class"] = v
	}
	if v := automationStrArg(args, "title"); v != "" {
		body["title"] = v
	}
	if v := automationStrArg(args, "launch"); v != "" {
		body["launch"] = v
	}
	if v := automationStrArg(args, "display"); v != "" {
		body["display"] = v
	}
	if pid, ok := args["pid"].(float64); ok && int(pid) != 0 {
		body["pid"] = int(pid)
	}
	if v, ok := args["target"]; ok && v != nil {
		body["target"] = v
	}
	if v, ok := args["last_found"]; ok && v != nil {
		body["last_found"] = v
	}
	if v, ok := args["vars"]; ok && v != nil {
		body["vars"] = v
	}
	if v, ok := args["no_activate"].(bool); ok {
		body["no_activate"] = v
	}
	if v, ok := args["stop_on_error"].(bool); ok {
		body["stop_on_error"] = v
	}
	// `with_log` is NOT set here: only exec reads it (see automationExec), and a key
	// the run path ignores is a key an agent will not send again.
	return body, nil
}

// automationMarshalBody encodes and enforces the request-size cap BEFORE anything
// is sent (the 45 GB lesson: never let JSON-supplied bulk reach a writer unchecked).
func automationMarshalBody(body map[string]any) ([]byte, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("request body is not serialisable: %v", err)
	}
	if len(raw) > automationMaxRequestBytes {
		return nil, fmt.Errorf("request body would be %d bytes, over this tool's cap of %d; store the script under automation_dir and pass script: instead of inlining it", len(raw), automationMaxRequestBytes)
	}
	return raw, nil
}

// automationExecTimeout decides the `timeout` zen-cap enforces for a blocking call
// and the HTTP budget around it. Rules: an explicit timeout that cannot fit inside
// the window is REFUSED with a pointer at run+status — silently truncating it would
// let the agent believe 30 s ran when the wrapper cuts at 57 s; an absent timeout is
// clamped down when the window is tighter than zen-cap's default.
//
// The window is sized for THREE things, because that is what the daemon spends it on:
//
//	budget = run timeout + automationQueueAllowance + automationMargin
//
// and the largest run the tool may therefore ask for is
//
//	allowed = deadline - now - automationMargin - automationQueueAllowance
//
// The queue term is not decoration: the run's own timeout clock starts only AFTER
// the daemon has waited up to api_pointer_lock_wait_seconds for the pointer lock
// (zen-cap api_automation.go:830-917 — lock, gate, lock again — and
// pkg/automation/run.go:496 starts the watchdog inside RunSteps). Budgeting the run
// alone drops the response while the desktop is being driven, and the run is NOT
// cancelled by that hang-up.
func automationExecTimeout(ctx context.Context, explicit string) (send string, budget time.Duration, err error) {
	var requested time.Duration
	haveRequested := false
	if explicit != "" {
		d, perr := time.ParseDuration(explicit)
		if perr != nil {
			return "", 0, fmt.Errorf("timeout %q is not a Go duration (e.g. \"30s\"): %v", explicit, perr)
		}
		requested, haveRequested = d, true
	}
	// withQueue turns the run's ceiling into what this client must wait for.
	withQueue := func(run time.Duration) time.Duration {
		return run + automationQueueAllowance + automationMargin
	}

	deadline, ok := ctx.Deadline()
	if !ok {
		// No wrapper deadline to defend (direct call, tests): honour the request.
		if haveRequested {
			return explicit, withQueue(requested), nil
		}
		return "", withQueue(automationServerDefaultTimeout), nil
	}
	allowed := time.Until(deadline) - automationMargin - automationQueueAllowance
	if allowed < automationMinSendableTimeout {
		return "", 0, automationTooLateErr(deadline, allowed)
	}
	if haveRequested {
		if requested > allowed {
			return "", 0, fmt.Errorf("timeout %s does not fit inside this call's remaining window (%s, after the %s margin and the %s the daemon may spend queued for the pointer lock): zen-cap would still be driving the desktop when the response is dropped. Use action \"run\" and poll with action \"status\", or ask for at most %s", explicit, allowed.Truncate(time.Second), automationMargin, automationQueueAllowance, allowed.Truncate(time.Second))
		}
		return explicit, withQueue(requested), nil
	}
	if allowed < automationServerDefaultTimeout {
		clamped := allowed.Truncate(time.Millisecond)
		// The sub-millisecond window: Truncate can print "0s", which the server
		// rejects as "timeout must be positive" (api_automation.go:1018-1020) — an
		// opaque 400 for what is really "this call cannot fit a run". Refuse here.
		if clamped < automationMinSendableTimeout {
			return "", 0, automationTooLateErr(deadline, allowed)
		}
		return clamped.String(), withQueue(clamped), nil
	}
	// Leave the field unset: zen-cap applies its own default, which fits.
	return "", withQueue(automationServerDefaultTimeout), nil
}

func automationTooLateErr(deadline time.Time, allowed time.Duration) error {
	return fmt.Errorf("the remaining call window (%v) does not leave %v for a blocking exec once the %s safety margin and the %s pointer-lock queue are taken off it (%v left for the run itself): the desktop would still be moving when the response is cut off — use action \"run\" and poll with action \"status\" instead",
		time.Until(deadline).Truncate(time.Millisecond), automationMargin+automationQueueAllowance, automationMargin, automationQueueAllowance, allowed.Truncate(time.Millisecond))
}

// ---- HTTP -----------------------------------------------------------------------

func automationGET(ctx context.Context, path string, q url.Values) (map[string]any, error) {
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	data, aerr := automationRequest(ctx, http.MethodGet, path, nil, automationListTimeout)
	if aerr != nil {
		return nil, aerr
	}
	automationStripInline(data)
	return data, nil
}

// automationRequest is the one HTTP door: address from getZenCapAPIAddress (same
// seam as capture.go — no loopback literal here), every response body read under ONE
// cap (automationMaxResponseBytes, success and error alike), a body that trips the cap
// reported as the cap rather than as garbage, and every failure surfaced as a
// *zenCapError carrying the server's code — or, when it was OUR window that closed,
// the code and the warning in automationGaveUpErr.
func automationRequest(ctx context.Context, method, path string, body []byte, budget time.Duration) (map[string]any, *zenCapError) {
	apiAddr := getZenCapAPIAddress()
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	httpReq, err := http.NewRequestWithContext(ctx, method, "http://"+apiAddr+path, rdr)
	if err != nil {
		return nil, &zenCapError{Message: err.Error()}
	}
	if body != nil {
		httpReq.Header.Set("Content-Type", "application/json")
	}
	callCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	httpReq = httpReq.WithContext(callCtx)

	client := &http.Client{Timeout: budget}
	resp, err := client.Do(httpReq)
	if err != nil {
		if gave := automationGaveUpErr(apiAddr, budget, callCtx, ctx); gave != nil {
			return nil, gave
		}
		return nil, &zenCapError{Code: "unreachable", Message: fmt.Sprintf("Zen-Cap service is not running or not listening on %s. Error: %s", apiAddr, err.Error())}
	}
	defer resp.Body.Close()

	// One cap for both branches (see automationMaxResponseBytes): a failed exec's body
	// carries the same trace a successful one does, so an error body truncated at a
	// smaller size would lose the `code` along with the trace.
	raw, overCap, readErr := automationReadBody(resp.Body)
	if readErr != nil {
		// A body that stops arriving because OUR clock ran out is the same hazard as
		// a request that never got an answer.
		if gave := automationGaveUpErr(apiAddr, budget, callCtx, ctx); gave != nil {
			return nil, gave
		}
	}
	if overCap {
		// Named as itself: this is a response we chose not to read, not a daemon that
		// replied with garbage, and the difference matters because the desktop work
		// behind it already happened.
		return nil, &zenCapError{Status: resp.StatusCode, Code: "response_too_large", Message: fmt.Sprintf(
			"zen-cap sent more than this tool reads (%d bytes, HTTP %d %s). The ANSWER was dropped, the RUN was not: check automation({action: \"state\"}) or action \"files\" for what it did before sending it again",
			automationMaxResponseBytes, resp.StatusCode, http.StatusText(resp.StatusCode))}
	}

	if resp.StatusCode >= 400 {
		code, msg := automationErrorFields(raw)
		if msg == "" {
			msg = strings.TrimSpace(string(raw))
			if len(msg) > 300 {
				msg = msg[:300] + "…"
			}
			if msg == "" {
				msg = fmt.Sprintf("HTTP %d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
			}
		}
		return nil, &zenCapError{Status: resp.StatusCode, Code: code, Message: msg, Result: automationPartialResult(raw, code, msg)}
	}

	if len(strings.TrimSpace(string(raw))) == 0 {
		return map[string]any{}, nil
	}
	var data map[string]any
	if err := json.Unmarshal(raw, &data); err != nil {
		// HTML from a proxy, a plain-text 5xx: never pretend it parsed. (A body we
		// truncated is reported above, not here.)
		snip := strings.TrimSpace(string(raw))
		if len(snip) > 200 {
			snip = snip[:200] + "…"
		}
		return nil, &zenCapError{Status: resp.StatusCode, Message: fmt.Sprintf("zen-cap replied with a non-JSON body (HTTP %d): %s", resp.StatusCode, snip)}
	}
	return data, nil
}

// automationReadBody reads at most automationMaxResponseBytes (+1 byte, so that
// "exactly the cap" and "over the cap" are distinguishable) and reports whether the
// cap was hit and whether the read itself failed.
func automationReadBody(r io.Reader) (raw []byte, overCap bool, err error) {
	raw, err = io.ReadAll(io.LimitReader(r, automationMaxResponseBytes+1))
	if int64(len(raw)) > automationMaxResponseBytes {
		return raw[:automationMaxResponseBytes], true, err
	}
	return raw, false, err
}

// automationGaveUpErr separates the two failures an operator must not confuse.
// "Nothing is listening" is answered by starting the daemon. "We stopped listening"
// is NOT: zen-cap does not cancel an exec when the client hangs up (RunOptions takes
// no ctx and spec.stop is nil for exec — zen-cap api_automation.go:930-969), so the
// pointer is still moving while we read a timeout here. Saying "not running or not
// listening" in that case invites a daemon restart WHILE THE POINTER IS DOWN, which
// is how a pressed button never gets released. Returns nil when neither context is
// done — i.e. this really was a connect failure, and the plain sentence is correct.
func automationGaveUpErr(apiAddr string, budget time.Duration, callCtx, parent context.Context) *zenCapError {
	code := ""
	switch {
	case errors.Is(callCtx.Err(), context.DeadlineExceeded) || errors.Is(parent.Err(), context.DeadlineExceeded):
		code = "deadline_exceeded" // the vocabulary server/patch.go abortReason uses
	case callCtx.Err() != nil || parent.Err() != nil:
		code = "client_disconnect_cancel"
	}
	if code == "" {
		return nil
	}
	return &zenCapError{Code: code, Message: fmt.Sprintf(
		"no answer from zen-cap at %s within %s: the call window closed, and the run may still be driving the desktop — zen-cap does not cancel an exec when the client hangs up. Check automation({action: \"status\"}) / automation({action: \"state\"}) (in-flight runs, held buttons) before restarting anything.",
		apiAddr, budget)}
}

// automationPartialResult keeps the part of an error body that is a RESULT rather
// than a message. zen-cap's execErrorResponse inlines the run report on purpose
// (api_automation.go:538-545,573-579; ZEN_CAP_SERVER_API.md "Response (Error)"): `steps`,
// `step_index`, the matched `x`/`y`, `run_id`, `variables`, `last_found` — the data
// an agent needs to resume. The envelope keys are re-added on top of them (plus
// ok:false, which an aborted-or-failed body already carries). A body that is only
// {status,error,code} — busy_timeout, bad_request, a 404 — yields nil and stays on
// the plain error path, so the retry suggestion text is unchanged for those.
func automationPartialResult(raw []byte, code, msg string) map[string]any {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	out := map[string]any{}
	for k, v := range m {
		switch k {
		case "status", "error", "code": // re-added from the parsed pair below
		default:
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	out["status"] = "error"
	out["ok"] = false
	if code != "" {
		out["code"] = code
	}
	out["error"] = msg
	automationStripInline(out)
	return out
}

// automationErrorFields pulls the actionable pair out of an error body; a body that
// is not JSON at all yields ("", "") and the caller falls back to the raw text.
func automationErrorFields(raw []byte) (code, message string) {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return "", ""
	}
	if v, ok := m["code"].(string); ok {
		code = v
	}
	if v, ok := m["error"].(string); ok {
		message = v
	}
	return code, message
}

// automationStripInline replaces base64 image payloads with their size, so a
// `screenshot: inline true` step in a trace costs bytes on the wire, not megabytes
// in the model's context. The `path` of the same step is kept: the file on disk is
// the artifact (capture.go:256 convention — a path string, never the image).
func automationStripInline(v any) {
	switch t := v.(type) {
	case map[string]any:
		if b, ok := t["base64"].(string); ok {
			t["base64_bytes"] = len(b)
			delete(t, "base64")
		}
		for _, val := range t {
			automationStripInline(val)
		}
	case []any:
		for _, e := range t {
			automationStripInline(e)
		}
	}
}
