package tools

// Tests for the automation tool. Conventions follow capture_test.go (the zen-cap
// address seam: writeZenCapConfig + resetZenCapCache) and browser_test.go (a fake
// service injected through config, never a literal the tool could hardcode): the
// httptest URL is what the HOME config points at, so no loopback literal appears
// in this file and no allowlist entry is needed.

import (
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	mcp "github.com/mark3labs/mcp-go/mcp"
)

func automationReq(args map[string]any) mcp.CallToolRequest {
	return mcp.CallToolRequest{
		Params: mcp.CallToolParams{
			Name:      "automation",
			Arguments: args,
		},
	}
}

// wentOutAsAnError reports whether the answer took toolresponse's ERROR path ("❌
// automation failed / Error: …") instead of the payload path. It matters here because
// a failed exec that still carries a trace is rendered as a payload ON PURPOSE: an
// error text cannot hold a step list.
func wentOutAsAnError(text string) bool {
	return strings.Contains(text, "automation failed")
}

// automationStub records every request the fake zen-cap receives and answers with
// a canned status/body. It is the zen-cap sibling of bridgeStub.
type automationStub struct {
	mu     sync.Mutex
	hits   int
	method string
	path   string
	query  map[string][]string
	raw    string // raw request body
	body   map[string]any

	status   int
	respBody string
	delay    time.Duration // answers only after this long (a client that gives up)
}

func (s *automationStub) handler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		s.mu.Lock()
		s.hits++
		s.method = r.Method
		s.path = r.URL.Path
		s.query = r.URL.Query()
		s.raw = string(raw)
		var b map[string]any
		if json.Unmarshal(raw, &b) == nil {
			s.body = b
		}
		status, respBody, delay := s.status, s.respBody, s.delay
		s.mu.Unlock()
		if delay > 0 {
			time.Sleep(delay)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		fmt.Fprint(w, respBody)
	}
}

func (s *automationStub) snapshot() (int, map[string]any, string, map[string][]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hits, s.body, s.raw, s.query
}

// pointZenCapAt starts the fake daemon and wires it through the HOME config, the
// same seam capture_test.go uses. The address must then be evicted from the
// one-minute cache or the previous test's server would still be aimed at.
func pointZenCapAt(t *testing.T, stub *automationStub) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(stub.handler())
	t.Cleanup(srv.Close)
	writeZenCapConfig(t, strings.TrimPrefix(srv.URL, "http://"))
	resetZenCapCache()
	t.Cleanup(resetZenCapCache)
	return srv
}

func automationAnswer(status int, body string) *automationStub {
	return &automationStub{status: status, respBody: body}
}

// ---- address ----------------------------------------------------------------------

// TestAutomationAddressComesFromHomeConfig pins that the tool resolves zen-cap via
// getZenCapAPIAddress (no literal): the fake is reachable only through the config.
func TestAutomationAddressComesFromHomeConfig(t *testing.T) {
	stub := automationAnswer(http.StatusOK, `{"status":"success","ok":true}`)
	pointZenCapAt(t, stub)

	res := HandleAutomation(context.Background(), t.TempDir(), Deps{}, automationReq(map[string]any{
		"action": "state",
	}))
	if hits, _, _, _ := stub.snapshot(); hits != 1 {
		t.Fatalf("fake zen-cap saw %d requests, want 1 (address must come from the HOME config)", hits)
	}
	if text := resultText(t, res); !strings.Contains(text, "success") {
		t.Errorf("result = %s", text)
	}
}

// ---- timeout discipline -------------------------------------------------------------

// TestAutomationExecClampsTimeoutToDeadline: with a 40 s call window, a 3 s margin and
// the 30 s the daemon may spend queued for the pointer lock, an unset timeout must be
// sent as (window - margin - queue) = ~7 s — well under zen-cap's 30 s default — so
// the daemon stops driving the desktop before the MCP response is dropped.
func TestAutomationExecClampsTimeoutToDeadline(t *testing.T) {
	stub := automationAnswer(http.StatusOK, `{"status":"success","ok":true}`)
	pointZenCapAt(t, stub)

	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(40*time.Second))
	defer cancel()
	HandleAutomation(ctx, t.TempDir(), Deps{}, automationReq(map[string]any{
		"action": "exec",
		"steps":  []any{map[string]any{"action": "wait", "duration": "1s"}},
	}))

	_, body, _, _ := stub.snapshot()
	send, ok := body["timeout"].(string)
	if !ok {
		t.Fatalf("exec body did not carry a clamped timeout: %v", body)
	}
	d, err := time.ParseDuration(send)
	if err != nil {
		t.Fatalf("timeout %q is not a duration", send)
	}
	if d >= 7*time.Second || d <= 6*time.Second {
		t.Errorf("clamped timeout = %v, want window(40s) - margin(3s) - queue(30s) minus slack", d)
	}
}

// TestAutomationExecFitsExplicitTimeout: an explicit timeout that fits is forwarded verbatim.
func TestAutomationExecFitsExplicitTimeout(t *testing.T) {
	stub := automationAnswer(http.StatusOK, `{"status":"success","ok":true}`)
	pointZenCapAt(t, stub)

	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(60*time.Second))
	defer cancel()
	HandleAutomation(ctx, t.TempDir(), Deps{}, automationReq(map[string]any{
		"action": "exec", "script": "bot.yaml", "timeout": "20s",
	}))

	_, body, _, _ := stub.snapshot()
	if body["timeout"] != "20s" {
		t.Errorf("timeout = %v, want the explicit 20s forwarded", body["timeout"])
	}
	if body["script"] != "bot.yaml" {
		t.Errorf("script = %v, want bot.yaml", body["script"])
	}
}

// TestAutomationExecRefusesImpossibleTimeout: "30s" inside a 5 s window is NOT silently
// truncated — the call fails before any HTTP request, pointing at run+status.
func TestAutomationExecRefusesImpossibleTimeout(t *testing.T) {
	stub := automationAnswer(http.StatusOK, `{"status":"success","ok":true}`)
	pointZenCapAt(t, stub)

	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(5*time.Second))
	defer cancel()
	res := HandleAutomation(ctx, t.TempDir(), Deps{}, automationReq(map[string]any{
		"action": "exec", "steps": []any{map[string]any{"action": "click", "x": 1, "y": 1}}, "timeout": "30s",
	}))

	if hits, _, _, _ := stub.snapshot(); hits != 0 {
		t.Fatalf("impossible timeout still reached the daemon (%d requests)", hits)
	}
	text := resultText(t, res)
	if !strings.Contains(text, "run") || !strings.Contains(text, "status") {
		t.Errorf("refusal must point at run+status, got: %s", text)
	}
}

// TestAutomationQueueAllowanceIsTheDaemonDefault pins the number to the documented
// api_pointer_lock_wait_seconds default (zen-cap pkg/config/config.go
// DefaultPointerLockWaitSeconds = 30). It is the operator's knob, and this constant is
// the tool's copy of it: if they ever drift, the tool drops responses mid-queue.
func TestAutomationQueueAllowanceIsTheDaemonDefault(t *testing.T) {
	if automationQueueAllowance != 30*time.Second {
		t.Errorf("automationQueueAllowance = %v, want the daemon's documented 30s pointer-lock wait", automationQueueAllowance)
	}
}

// TestAutomationExecBudgetCoversThePointerQueue: the run's `timeout` starts AFTER the
// daemon's queue wait, so the client budget must be run + queue + margin, not run +
// margin. A budget of run+margin gives up while the run has not even started.
func TestAutomationExecBudgetCoversThePointerQueue(t *testing.T) {
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(60*time.Second))
	defer cancel()

	send, budget, err := automationExecTimeout(ctx, "10s")
	if err != nil {
		t.Fatal(err)
	}
	if send != "10s" {
		t.Errorf("send = %q, want the explicit 10s", send)
	}
	if want := 10*time.Second + automationQueueAllowance + automationMargin; budget != want {
		t.Errorf("budget = %v, want %v (queue + run + response)", budget, want)
	}

	// An unnamed timeout is clamped to what is left for the RUN, once the queue and
	// the response have been paid for: 60 - 3 - 30 = 27s of desktop work at most.
	send, budget, err = automationExecTimeout(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	d, perr := time.ParseDuration(send)
	if perr != nil {
		t.Fatalf("clamped send %q is not a duration", send)
	}
	if d > 27*time.Second || d < 26*time.Second {
		t.Errorf("clamped timeout = %v, want ~27s (window - margin - queue)", d)
	}
	if want := d + automationQueueAllowance + automationMargin; budget != want {
		t.Errorf("budget = %v, want %v", budget, want)
	}
	if budget > 60*time.Second {
		t.Errorf("budget %v outlives the 60s call window", budget)
	}

	// No wrapper deadline (tests, direct calls) still has to survive the queue.
	if _, budget, err := automationExecTimeout(context.Background(), "10s"); err != nil || budget != 43*time.Second {
		t.Errorf("no-deadline budget = %v (err %v), want 43s", budget, err)
	}
}

// TestAutomationExecRefusesAWindowWithNoRoomForARun: with 30 s of queue plus a 3 s
// response margin taken off a 33.001 s window, under a millisecond is left for the run
// itself. Truncate would then print "0s", and zen-cap answers that with 400 "timeout
// must be positive" (api_automation.go:1018-1020) — an opaque error for what is
// really "this call cannot fit a run". The actionable refusal goes instead.
func TestAutomationExecRefusesAWindowWithNoRoomForARun(t *testing.T) {
	stub := automationAnswer(http.StatusOK, `{"status":"success","ok":true}`)
	pointZenCapAt(t, stub)

	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(automationMargin+automationQueueAllowance+time.Millisecond))
	defer cancel()
	res := HandleAutomation(ctx, t.TempDir(), Deps{}, automationReq(map[string]any{
		"action": "exec", "steps": []any{map[string]any{"action": "click", "x": 1, "y": 1}},
	}))
	if hits, _, _, _ := stub.snapshot(); hits != 0 {
		t.Fatal("a window with no room for a run still reached the daemon")
	}
	text := resultText(t, res)
	if !strings.Contains(text, "run") || !strings.Contains(text, "status") {
		t.Errorf("the refusal must point at run+status, got: %s", text)
	}

	// The same at the resolution boundary: the room printed above is what is left for
	// the RUN after the margin and the queue, and anything that truncates below the
	// millisecond it will be printed in is refused. 5 ms of room truncates to "4ms".
	for _, room := range []time.Duration{0, time.Millisecond, 1900 * time.Microsecond} {
		deadline := time.Now().Add(automationMargin + automationQueueAllowance + room)
		c2, cancel2 := context.WithDeadline(context.Background(), deadline)
		send, _, err := automationExecTimeout(c2, "")
		if err == nil {
			t.Errorf("room %v was accepted (send %q); it truncates below the printed resolution", room, send)
		}
		cancel2()
	}
	c3, cancel3 := context.WithDeadline(context.Background(), time.Now().Add(automationMargin+automationQueueAllowance+5*time.Millisecond))
	defer cancel3()
	send, _, err := automationExecTimeout(c3, "")
	if err != nil || send != "4ms" {
		t.Errorf("5ms of room should send \"4ms\", got %q (err %v)", send, err)
	}
}

// ---- error semantics ----------------------------------------------------------------

// TestAutomationBusyTimeoutSurfacesCode: a plain {status,error,code} envelope has no
// result to keep, so it stays on the error path — with its code and its message.
func TestAutomationBusyTimeoutSurfacesCode(t *testing.T) {
	stub := automationAnswer(http.StatusTooManyRequests, `{"status":"error","error":"another run held the pointer and this request ran out of time","code":"busy_timeout"}`)
	pointZenCapAt(t, stub)

	res := HandleAutomation(context.Background(), t.TempDir(), Deps{}, automationReq(map[string]any{
		"action": "exec", "steps": []any{map[string]any{"action": "click", "x": 1, "y": 1}},
	}))
	text := resultText(t, res)
	if !strings.Contains(text, "busy_timeout") {
		t.Errorf("the machine-readable code must reach the model, got: %s", text)
	}
	if !strings.Contains(text, "held the pointer") {
		t.Errorf("the server message must survive too, got: %s", text)
	}
	if !wentOutAsAnError(text) {
		t.Errorf("an envelope-only failure must stay on the error rendering path, got: %s", text)
	}
}

func TestAutomationGarbageBodyIsAnError(t *testing.T) {
	var got int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got++
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprint(w, "500 Internal Server Error\n")
	}))
	defer srv.Close()
	writeZenCapConfig(t, strings.TrimPrefix(srv.URL, "http://"))
	resetZenCapCache()
	defer resetZenCapCache()

	res := HandleAutomation(context.Background(), t.TempDir(), Deps{}, automationReq(map[string]any{"action": "state"}))
	text := resultText(t, res)
	if !strings.Contains(text, "500") {
		t.Errorf("a 5xx with a plain-text body must still say the status, got: %s", text)
	}
	if got != 1 {
		t.Errorf("hits = %d", got)
	}
}

// ---- run / status / abort -----------------------------------------------------------

// TestAutomationRunForwardsStepsAndReturnsRunID pins the finding that zen-cap's
// RunRequest embeds ExecRequest (api_run.go), so `steps` — not only `script` — is a
// valid background body; the tool must forward it and surface the 202's run_id.
func TestAutomationRunForwardsStepsAndReturnsRunID(t *testing.T) {
	stub := automationAnswer(http.StatusAccepted, `{"status":"started","run_id":"b7e3a-1","timeout_applied":"none"}`)
	pointZenCapAt(t, stub)

	res := HandleAutomation(context.Background(), t.TempDir(), Deps{}, automationReq(map[string]any{
		"action":  "run",
		"steps":   []any{map[string]any{"action": "wait", "duration": "1s"}},
		"loop":    true,
		"between": "20s",
		"vars":    map[string]any{"counter": float64(3)},
	}))

	_, body, _, _ := stub.snapshot()
	if body["loop"] != true || body["between"] != "20s" {
		t.Errorf("loop/between not forwarded: %v", body)
	}
	if steps, ok := body["steps"].([]any); !ok || len(steps) != 1 {
		t.Errorf("steps not forwarded: %v", body["steps"])
	}
	text := resultText(t, res)
	if !strings.Contains(text, "b7e3a-1") {
		t.Errorf("run_id missing from the response: %s", text)
	}
}

func TestAutomationStatusForwardsCursorAndReturnsNext(t *testing.T) {
	stub := automationAnswer(http.StatusOK, `{"status":"success","run":{"run_id":"b7e3a-1","status":"running","next":18420}}`)
	pointZenCapAt(t, stub)

	res := HandleAutomation(context.Background(), t.TempDir(), Deps{}, automationReq(map[string]any{
		"action": "status", "run_id": "b7e3a-1", "since": float64(18412), "wait": "2s",
	}))

	_, _, _, q := stub.snapshot()
	if q == nil || q["id"][0] != "b7e3a-1" || q["since"][0] != "18412" || q["wait"][0] != "2s" {
		t.Fatalf("status query = %v, want id/since/wait forwarded", q)
	}
	text := resultText(t, res)
	if !strings.Contains(text, "18420") {
		t.Errorf("the next cursor must reach the caller: %s", text)
	}
}

func TestAutomationStatusDefaultWait(t *testing.T) {
	stub := automationAnswer(http.StatusOK, `{"status":"success","run":{"next":3}}`)
	pointZenCapAt(t, stub)
	HandleAutomation(context.Background(), t.TempDir(), Deps{}, automationReq(map[string]any{
		"action": "status", "run_id": "b7e3a-1",
	}))
	_, _, _, q := stub.snapshot()
	if q == nil || q["wait"][0] != "10s" {
		t.Errorf("default wait = %v, want 10s", q)
	}
}

func TestAutomationAbortNamedRunAndLoops(t *testing.T) {
	stub := automationAnswer(http.StatusOK, `{"status":"success","aborted":1,"run_ids":["b7e3a-1"]}`)
	pointZenCapAt(t, stub)

	HandleAutomation(context.Background(), t.TempDir(), Deps{}, automationReq(map[string]any{
		"action": "abort", "run_id": "b7e3a-1",
	}))
	if _, _, raw, _ := stub.snapshot(); raw != `{"run_id":"b7e3a-1"}` {
		t.Errorf("named abort body = %s", raw)
	}

	HandleAutomation(context.Background(), t.TempDir(), Deps{}, automationReq(map[string]any{
		"action": "abort",
	}))
	// The documented "abort every in-flight run and every looping background run"
	// request is an empty body: no run_id key at all.
	if _, _, raw, _ := stub.snapshot(); raw != `{}` {
		t.Errorf("body-less abort = %s, want {} (the abort-the-loops request)", raw)
	}
}

// ---- which path and which query key each action uses -------------------------------

// TestAutomationActionsHitTheDocumentedPathAndQuery pins the wire contract per action:
// the exact method, path and query string. The server reads `id` on
// /automation/window (zen-cap api_automation.go:1201), `run_id` on /automation/abort
// and `display` on window/windows/state/abort (:1372) — a key renamed on either side
// is a 400 the tool would blame on the daemon, and no other test here sends those
// actions at all.
func TestAutomationActionsHitTheDocumentedPathAndQuery(t *testing.T) {
	step := []any{map[string]any{"action": "wait", "duration": "1ms"}}
	cases := []struct {
		name   string
		args   map[string]any
		method string
		path   string
		query  map[string][]string
	}{{
		name:   "exec",
		args:   map[string]any{"action": "exec", "steps": step},
		method: http.MethodPost, path: "/automation/exec",
	}, {
		name:   "validate",
		args:   map[string]any{"action": "validate", "steps": step},
		method: http.MethodPost, path: "/automation/validate",
	}, {
		name:   "run",
		args:   map[string]any{"action": "run", "script": "bot.yaml", "loop": true},
		method: http.MethodPost, path: "/automation/run",
	}, {
		name:   "status",
		args:   map[string]any{"action": "status", "run_id": "b7e3a-1", "since": float64(18412), "wait": "2s", "trace": true},
		method: http.MethodGet, path: "/automation/run",
		query: map[string][]string{"id": {"b7e3a-1"}, "since": {"18412"}, "wait": {"2s"}, "trace": {"1"}},
	}, {
		name:   "abort one run on a named display",
		args:   map[string]any{"action": "abort", "run_id": "b7e3a-1", "display": ":55"},
		method: http.MethodPost, path: "/automation/abort",
		query: map[string][]string{"display": {":55"}},
	}, {
		name:   "abort all (no display named)",
		args:   map[string]any{"action": "abort"},
		method: http.MethodPost, path: "/automation/abort",
	}, {
		name:   "runs",
		args:   map[string]any{"action": "runs"},
		method: http.MethodGet, path: "/automation/runs",
	}, {
		name:   "state",
		args:   map[string]any{"action": "state"},
		method: http.MethodGet, path: "/automation/state",
	}, {
		name:   "state on another display",
		args:   map[string]any{"action": "state", "display": ":55"},
		method: http.MethodGet, path: "/automation/state",
		query: map[string][]string{"display": {":55"}},
	}, {
		name:   "actions",
		args:   map[string]any{"action": "actions"},
		method: http.MethodGet, path: "/automation/actions",
	}, {
		name:   "windows",
		args:   map[string]any{"action": "windows"},
		method: http.MethodGet, path: "/automation/windows",
	}, {
		name:   "windows on another display",
		args:   map[string]any{"action": "windows", "display": ":55"},
		method: http.MethodGet, path: "/automation/windows",
		query: map[string][]string{"display": {":55"}},
	}, {
		name:   "window by id (the key is id, not window_id)",
		args:   map[string]any{"action": "window", "window_id": "0x400001"},
		method: http.MethodGet, path: "/automation/window",
		query: map[string][]string{"id": {"0x400001"}},
	}, {
		name:   "window by class/title/pid and display",
		args:   map[string]any{"action": "window", "class": "org.gnome.Terminal", "title": "Top", "pid": float64(4711), "display": ":55"},
		method: http.MethodGet, path: "/automation/window",
		query: map[string][]string{"class": {"org.gnome.Terminal"}, "title": {"Top"}, "pid": {"4711"}, "display": {":55"}},
	}, {
		name:   "scripts only the broken ones",
		args:   map[string]any{"action": "scripts", "valid": false},
		method: http.MethodGet, path: "/automation/scripts",
		query: map[string][]string{"valid": {"false"}},
	}, {
		name:   "files",
		args:   map[string]any{"action": "files", "kind": "image", "limit": float64(10)},
		method: http.MethodGet, path: "/automation/files",
		query: map[string][]string{"kind": {"image"}, "limit": {"10"}},
	}}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub := automationAnswer(http.StatusOK, `{"status":"success","ok":true}`)
			pointZenCapAt(t, stub)

			res := HandleAutomation(context.Background(), t.TempDir(), Deps{}, automationReq(tc.args))
			hits, _, _, got := stub.snapshot()
			if hits != 1 {
				t.Fatalf("fake zen-cap saw %d requests, want 1", hits)
			}
			stub.mu.Lock()
			method, path := stub.method, stub.path
			stub.mu.Unlock()
			if method != tc.method || path != tc.path {
				t.Errorf("%s %s, want %s %s", method, path, tc.method, tc.path)
			}
			if got == nil {
				got = map[string][]string{}
			}
			if len(got) != len(tc.query) {
				t.Fatalf("query = %v, want %v", got, tc.query)
			}
			for k, want := range tc.query {
				if !reflect.DeepEqual(got[k], want) {
					t.Errorf("query[%q] = %v, want %v", k, got[k], want)
				}
			}
			if text := resultText(t, res); wentOutAsAnError(text) {
				t.Errorf("the call was reported as an error: %s", text)
			}
		})
	}
}

// ---- with_log / timeout are per-action --------------------------------------------

// TestAutomationWithLogIsExecOnly: POST /automation/exec is the one handler that reads
// `with_log` (zen-cap api_automation.go:569,581). Sending it on run is an inert key
// the agent will believe it asked for.
func TestAutomationWithLogIsExecOnly(t *testing.T) {
	for _, tc := range []struct {
		action string
		want   bool
	}{{"exec", true}, {"run", false}} {
		stub := automationAnswer(http.StatusOK, `{"status":"success","ok":true}`)
		pointZenCapAt(t, stub)
		HandleAutomation(context.Background(), t.TempDir(), Deps{}, automationReq(map[string]any{
			"action": tc.action, "script": "bot.yaml", "with_log": true,
		}))
		_, body, _, _ := stub.snapshot()
		_, sent := body["with_log"]
		if sent != tc.want {
			t.Errorf("%s sent with_log = %v, want %v (body %v)", tc.action, sent, tc.want, body)
		}
	}
}

// TestAutomationValidateNeverForwardsTimeout: validateRequest has no timeout field
// (zen-cap api_automation.go:111-119), so a `timeout` on action validate is a promise
// the daemon never receives. It must not even reach the body.
func TestAutomationValidateNeverForwardsTimeout(t *testing.T) {
	stub := automationAnswer(http.StatusOK, `{"status":"success","ok":true}`)
	pointZenCapAt(t, stub)
	HandleAutomation(context.Background(), t.TempDir(), Deps{}, automationReq(map[string]any{
		"action": "validate", "steps": []any{map[string]any{"action": "wait", "duration": "1s"}}, "timeout": "5s",
	}))
	_, body, _, _ := stub.snapshot()
	if _, sent := body["timeout"]; sent {
		t.Errorf("validate forwarded a timeout the server would ignore: %v", body)
	}
}

// ---- the partial trace survives an error -------------------------------------------

// TestAutomationPartialTraceSurvivesAnErrorBody: zen-cap's execErrorResponse INLINES
// the run report on a >=400 (api_automation.go:536-551, ZEN_CAP_SERVER_API.md
// "Response (Error)") because "how far did it get, and what did it match" is the
// half of the answer an agent resumes from. Keeping only code+error loses it.
func TestAutomationPartialTraceSurvivesAnErrorBody(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   []string
	}{{
		name:   "409 window_gone keeps the trace and the match",
		status: http.StatusConflict,
		body: `{"status":"error","error":"window vanished","code":"window_gone","step_index":2,"run_id":"r9c4d-2","ok":false,"last_found":{"x":7,"y":9},` +
			`"variables":{"counter":3},"steps":[{"index":0,"action":"find_text","ok":true,"x":812,"y":233},{"index":1,"action":"click","ok":true}]}`,
		want: []string{"window_gone", "window vanished", "r9c4d-2", "step_index", "812", "233", "counter", "last_found", "find_text"},
	}, {
		name:   "400 step_failed keeps the trace",
		status: http.StatusBadRequest,
		body: `{"status":"error","error":"text \"Submit\" not found within timeout","code":"step_failed","step_index":1,"run_id":"r9c4d-3","ok":false,` +
			`"steps":[{"index":0,"action":"find_text","ok":true,"data":{"x":1357,"y":2468}}]}`,
		// Distinctive numbers: the tool's own description/example (480, 320) is part
		// of the rendered answer, and round coordinates would be matched by it.
		want: []string{"step_failed", "Submit", "r9c4d-3", "step_index", "1357", "2468", "find_text"},
	}}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub := automationAnswer(tc.status, tc.body)
			pointZenCapAt(t, stub)
			res := HandleAutomation(context.Background(), t.TempDir(), Deps{}, automationReq(map[string]any{
				"action": "exec", "steps": []any{map[string]any{"action": "wait", "duration": "1ms"}},
			}))
			text := resultText(t, res)
			for _, want := range tc.want {
				if !strings.Contains(text, want) {
					t.Errorf("the answer lost %q; got: %.200s", want, text)
				}
			}
			// The partial result travels on the SUCCESS rendering path (an error text
			// cannot carry a trace), with ok:false + code + error written on it.
			if wentOutAsAnError(text) {
				t.Errorf("a body that still carries a result must be rendered as one: %s", text)
			}
			if !strings.Contains(text, `"ok":false`) || !strings.Contains(text, `"error":`) {
				t.Errorf("the payload must say it failed: %s", text)
			}
		})
	}
}

// TestAutomationErrorBodyOverOneMiBCarriesItsCode: the error read used to be capped at
// 1 MiB while a failed exec's body carries the same multi-megabyte trace a success
// does. A truncated body parses as NOTHING, so everything written after the cut —
// the `code`, `step_index`, `run_id` in this fixture — vanished with it.
func TestAutomationErrorBodyOverOneMiBCarriesItsCode(t *testing.T) {
	big := strings.Repeat("y", (1<<20)+4096)
	body := fmt.Sprintf(`{"steps":[{"index":0,"action":"log","note":%q}],"status":"error","error":"the run stopped at step 3","code":"step_failed","step_index":3,"run_id":"r9c4d-4"}`, big)
	if len(body) < 1<<20 {
		t.Fatalf("the fixture must be over the cap under test (%d bytes)", len(body))
	}
	stub := automationAnswer(http.StatusBadRequest, body)
	pointZenCapAt(t, stub)

	res := HandleAutomation(context.Background(), t.TempDir(), Deps{}, automationReq(map[string]any{
		"action": "exec", "steps": []any{map[string]any{"action": "wait", "duration": "1ms"}},
	}))
	text := resultText(t, res)
	for _, want := range []string{"step_failed", "the run stopped at step 3", "step_index", "r9c4d-4"} {
		if !strings.Contains(text, want) {
			t.Errorf("a >1 MiB error body lost %q (truncated read?): got %.200s", want, text)
		}
	}
}

// ---- response size discipline -------------------------------------------------------

// TestAutomationResponseCapCoversTheEngineWorstCase pins the arithmetic behind
// automationMaxResponseBytes: the engine's 16 MiB trace budget EXEMPTS every payload
// of at most maxTraceRefBytes (zen-cap pkg/automation/run.go:873), so 4096 entries of
// 8 KiB each are legal — 32 MiB of step data alone. A cap under that truncates a
// LEGAL body after the desktop was already driven.
func TestAutomationResponseCapCoversTheEngineWorstCase(t *testing.T) {
	const (
		maxTraceEntries = 4096    // pkg/automation/run.go maxTrackedResults
		exemptPayload   = 8 << 10 // pkg/automation/run.go maxTraceRefBytes
		smallFields     = 1 << 10 // index/action/ok/error/path/x/y per entry
		logLines        = 4000    // the retained tail GET /automation/run answers with
		perLine         = 1 << 10 // a generous engine log line
		envelopeSlack   = 2 << 20 // variables, window state, envelope
	)
	want := maxTraceEntries*(exemptPayload+smallFields) + logLines*perLine + envelopeSlack
	if automationMaxResponseBytes < want {
		t.Errorf("automationMaxResponseBytes = %d, under the server's worst-case %d", automationMaxResponseBytes, want)
	}
}

// TestAutomationLargeSuccessBodyIsNotTruncated: 18 MiB of trace is over the OLD 17 MiB
// cap and legal under the engine's arithmetic; it must arrive parsed, not as the
// "non-JSON body (HTTP 200)" the truncation used to produce.
func TestAutomationLargeSuccessBodyIsNotTruncated(t *testing.T) {
	pad := strings.Repeat("z", 18<<20)
	if len(pad) <= 17<<20 {
		t.Fatal("fixture must exceed the old 17 MiB cap")
	}
	stub := automationAnswer(http.StatusOK, fmt.Sprintf(`{"status":"success","ok":true,"steps":[{"index":0,"note":%q}],"marker":"KEEPME"}`, pad))
	pointZenCapAt(t, stub)

	res := HandleAutomation(context.Background(), t.TempDir(), Deps{}, automationReq(map[string]any{
		"action": "exec", "steps": []any{map[string]any{"action": "wait", "duration": "1ms"}},
	}))
	text := resultText(t, res)
	if strings.Contains(text, "non-JSON") {
		t.Errorf("a legal 18 MiB answer was truncated: %s", text[:min(len(text), 200)])
	}
	if !strings.Contains(text, "KEEPME") {
		t.Errorf("the tail of a large body must survive (it was read to the end)")
	}
}

// repeatReader yields n bytes of 'x' without ever allocating them at once.
type repeatReader struct{ left int64 }

func (r *repeatReader) Read(p []byte) (int, error) {
	if r.left <= 0 {
		return 0, io.EOF
	}
	n := int64(len(p))
	if n > r.left {
		n = r.left
	}
	for i := int64(0); i < n; i++ {
		p[i] = 'x'
	}
	r.left -= n
	return int(n), nil
}

// TestAutomationReadBodyFlagsTheCap: "we chose to stop reading" must be a separate
// signal from "the body did not parse", and the cap must be exact (+1 byte tells).
func TestAutomationReadBodyFlagsTheCap(t *testing.T) {
	raw, over, err := automationReadBody(&repeatReader{left: automationMaxResponseBytes - 10})
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if over || int64(len(raw)) != automationMaxResponseBytes-10 {
		t.Errorf("a body under the cap flagged over=%v len=%d", over, len(raw))
	}

	raw, over, err = automationReadBody(&repeatReader{left: automationMaxResponseBytes * 2})
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !over {
		t.Errorf("a body over the cap did not flag it")
	}
	if int64(len(raw)) != automationMaxResponseBytes {
		t.Errorf("a flagged body was returned at %d bytes, want the cap %d", len(raw), automationMaxResponseBytes)
	}
}

// ---- "we gave up" is not "the daemon is down" ---------------------------------------

// TestAutomationWindowClosedIsNotReportedAsDown: the response budget can expire while
// zen-cap is still driving (an exec is NOT cancelled on hang-up, and the run may not
// even have started yet — it can still be queued for the pointer lock). Telling the
// operator "not running or not listening" there invites a daemon restart mid-click.
func TestAutomationWindowClosedIsNotReportedAsDown(t *testing.T) {
	stub := automationAnswer(http.StatusOK, `{"status":"success"}`)
	stub.delay = 2 * time.Second
	pointZenCapAt(t, stub)

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	res := HandleAutomation(ctx, t.TempDir(), Deps{}, automationReq(map[string]any{
		"action": "run", "script": "bot.yaml",
	}))
	text := resultText(t, res)
	if !strings.Contains(text, "the run may still be driving the desktop") {
		t.Errorf("a closed window must warn about the desktop, got: %s", text)
	}
	if !strings.Contains(text, "status") || !strings.Contains(text, "state") {
		t.Errorf("the message must point at status/state before restarting, got: %s", text)
	}
	if strings.Contains(text, "not running or not listening") {
		t.Errorf("a timeout must not be reported as a dead daemon: %s", text)
	}
}

// TestAutomationConnectFailureSaysDown: the mirror case. Nothing was listening, no
// desktop was touched, and restarting the daemon is exactly the right reaction.
func TestAutomationConnectFailureSaysDown(t *testing.T) {
	stub := automationAnswer(http.StatusOK, `{"status":"success"}`)
	srv := pointZenCapAt(t, stub)
	srv.Close() // the configured address now refuses connections

	res := HandleAutomation(context.Background(), t.TempDir(), Deps{}, automationReq(map[string]any{"action": "state"}))
	text := resultText(t, res)
	if !strings.Contains(text, "not running or not listening") {
		t.Errorf("a refused connection must say the daemon is down, got: %s", text)
	}
	if strings.Contains(text, "may still be driving the desktop") {
		t.Errorf("nothing ran; do not warn about the desktop: %s", text)
	}
}

// ---- validation happens before the socket -------------------------------------------

func TestAutomationUnknownActionNeverCallsHTTP(t *testing.T) {
	stub := automationAnswer(http.StatusOK, `{"status":"success"}`)
	pointZenCapAt(t, stub)

	res := HandleAutomation(context.Background(), t.TempDir(), Deps{}, automationReq(map[string]any{"action": "teleport"}))
	if hits, _, _, _ := stub.snapshot(); hits != 0 {
		t.Fatalf("unknown action reached the daemon (%d requests)", hits)
	}
	text := resultText(t, res)
	for _, want := range []string{"teleport", "exec", "status"} {
		if !strings.Contains(text, want) {
			t.Fatalf("refusal must name the action and the accepted set; missing %q in: %s", want, text)
		}
	}
}

func TestAutomationStepsCapRefusesBeforeHTTP(t *testing.T) {
	stub := automationAnswer(http.StatusOK, `{"status":"success"}`)
	pointZenCapAt(t, stub)

	steps := make([]any, automationMaxSteps+1)
	for i := range steps {
		steps[i] = map[string]any{"action": "wait", "duration": "1ms"}
	}
	res := HandleAutomation(context.Background(), t.TempDir(), Deps{}, automationReq(map[string]any{
		"action": "exec", "steps": steps,
	}))
	if hits, _, _, _ := stub.snapshot(); hits != 0 {
		t.Fatal("an over-cap steps array reached the daemon")
	}
	if !strings.Contains(resultText(t, res), "steps") {
		t.Errorf("error must name the steps cap: %s", resultText(t, res))
	}
}

func TestAutomationBodySizeCapRefusesBeforeHTTP(t *testing.T) {
	stub := automationAnswer(http.StatusOK, `{"status":"success"}`)
	pointZenCapAt(t, stub)

	// 200 steps (under the count cap) × ~8 KiB of template text: over the 1 MiB body cap.
	steps := make([]any, 200)
	filler := strings.Repeat("x", 8*1024)
	for i := range steps {
		steps[i] = map[string]any{"action": "log", "message": filler}
	}
	res := HandleAutomation(context.Background(), t.TempDir(), Deps{}, automationReq(map[string]any{
		"action": "exec", "steps": steps,
	}))
	if hits, _, _, _ := stub.snapshot(); hits != 0 {
		t.Fatal("an over-cap request body reached the daemon")
	}
	if !strings.Contains(resultText(t, res), "bytes") {
		t.Errorf("error must name the byte cap: %s", resultText(t, res))
	}
}

// TestAutomationInlineBase64Stripped: a screenshot step asked for inline data; the
// tool must pass the path through and never ship the decoded image to the model.
func TestAutomationInlineBase64Stripped(t *testing.T) {
	img := strings.Repeat("A", 5000)
	stub := automationAnswer(http.StatusOK, fmt.Sprintf(`{"status":"success","ok":true,"steps":[{"index":0,"action":"screenshot","ok":true,"data":{"path":"/tmp/shot.png","base64":%q}}]}`, img))
	pointZenCapAt(t, stub)

	res := HandleAutomation(context.Background(), t.TempDir(), Deps{}, automationReq(map[string]any{
		"action": "exec", "steps": []any{map[string]any{"action": "screenshot", "inline": true}},
	}))
	text := resultText(t, res)
	if strings.Contains(text, img) {
		t.Errorf("the base64 payload leaked into the response")
	}
	if !strings.Contains(text, "/tmp/shot.png") || !strings.Contains(text, "base64_bytes") {
		t.Errorf("path/size must survive: %s", text)
	}
}

// ---- schema vs. handler ---------------------------------------------------------------

// TestAutomationSchemaDeclaresEveryArgTheHandlerReads: the repo applies
// additionalProperties:false (types.go jsonSchema), so a key the handler reads but
// the schema does not declare is an argument that can never arrive — a silent
// contract break the compiler cannot see. This walks the tool's own source.
func TestAutomationSchemaDeclaresEveryArgTheHandlerReads(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "automation.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	read := map[string]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		switch e := n.(type) {
		case *ast.IndexExpr:
			if id, ok := e.X.(*ast.Ident); ok && id.Name == "args" {
				if lit, ok := e.Index.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					read[strings.Trim(lit.Value, `"`)] = true
				}
			}
		case *ast.CallExpr:
			if fn, ok := e.Fun.(*ast.Ident); ok && fn.Name == "automationStrArg" && len(e.Args) == 2 {
				if lit, ok := e.Args[1].(*ast.BasicLit); ok && lit.Kind == token.STRING {
					read[strings.Trim(lit.Value, `"`)] = true
				}
			}
		}
		return true
	})

	def := defAutomation(t.TempDir(), Deps{})
	props, _ := def.Schema["properties"].(map[string]any)
	for key := range read {
		if _, ok := props[key]; !ok {
			t.Errorf("handler reads args[%q] but the schema does not declare it (additionalProperties:false would drop it)", key)
		}
	}
	if len(read) < 10 {
		t.Errorf("expected the scan to find the argument reads, got %d", len(read))
	}
}

// automationDispatchCases parses the switch in dispatchAutomation and returns the
// action strings it actually handles. Comparing the schema against the SAME slice the
// schema was built from proves nothing — a missing `case "files":` was invisible.
func automationDispatchCases(t *testing.T) map[string]bool {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "automation.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		fd, ok := n.(*ast.FuncDecl)
		if !ok {
			return true
		}
		if fd.Name.Name != "dispatchAutomation" {
			return true
		}
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			sw, ok := n.(*ast.SwitchStmt)
			if !ok {
				return true
			}
			if id, ok := sw.Tag.(*ast.Ident); !ok || id.Name != "action" {
				return true
			}
			for _, stmt := range sw.Body.List {
				cc, ok := stmt.(*ast.CaseClause)
				if !ok {
					continue
				}
				for _, e := range cc.List {
					lit, ok := e.(*ast.BasicLit)
					if ok && lit.Kind == token.STRING {
						cases[strings.Trim(lit.Value, `"`)] = true
					}
				}
			}
			return true
		})
		return true
	})
	if len(cases) == 0 {
		t.Fatal("no `switch action` found in dispatchAutomation: the scan proves nothing")
	}
	return cases
}

// TestAutomationSchemaEnumMatchesTheDispatchSwitch: the webserver rule (a missing case
// is a runtime error, so it is made a test failure) — the enum an agent may send and
// the cases the code handles are diffed against each other, not against the list both
// are built from.
func TestAutomationSchemaEnumMatchesTheDispatchSwitch(t *testing.T) {
	def := defAutomation(t.TempDir(), Deps{})
	props, _ := def.Schema["properties"].(map[string]any)
	enum, _ := props["action"].(map[string]any)
	values, _ := enum["enum"].([]string)
	if len(values) == 0 {
		t.Fatal("the action enum is missing from the schema")
	}
	cases := automationDispatchCases(t)

	enumed := map[string]bool{}
	for _, v := range values {
		enumed[v] = true
	}
	if len(enumed) != len(values) {
		t.Errorf("the action enum has duplicates: %v", values)
	}
	for _, v := range values {
		if !cases[v] {
			t.Errorf("the schema offers %q but dispatchAutomation has no case for it", v)
		}
	}
	for c := range cases {
		if !enumed[c] {
			t.Errorf("dispatchAutomation handles %q but the enum does not offer it", c)
		}
	}
	for _, a := range automationActions {
		if !cases[a] {
			t.Errorf("automationActions lists %q but dispatchAutomation has no case for it", a)
		}
	}
}

func TestAutomationToolRegisteredInAllDefs(t *testing.T) {
	defs := AllDefs(t.TempDir(), Deps{})
	var idx int
	for i, d := range defs {
		if d.Name == "automation" {
			idx = i
			break
		}
	}
	if idx == 0 {
		t.Fatal("automation is not registered in AllDefs")
	}
	// It belongs to the zen-cap family (capture/uivision) and webserver stays last.
	if defs[len(defs)-1].Name != "webserver" {
		t.Errorf("webserver must remain the last def")
	}
	var seenCapture, seenAutomation bool
	for _, d := range defs[:idx] {
		if d.Name == "capture" {
			seenCapture = true
		}
		if d.Name == "automation" {
			seenAutomation = true
		}
	}
	if !seenCapture || seenAutomation {
		t.Errorf("automation must be registered right after capture")
	}
}
