package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"zen-mcp/internal/gatekeeper"
	"zen-mcp/internal/mcpcfg"
	"zen-mcp/internal/shared"
)

// loadWorkspaceConfig installs the merged config so mcpcfg.For has a base tier to
// merge a project tier onto.
func loadWorkspaceConfig(t *testing.T) {
	t.Helper()
	if err := mcpcfg.Load(); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

// workspaceTestEnv builds an isolated mcpcfg project root holding a registered
// project whose basename shares a token (`tts`) with the not-yet-existing
// path under test, mirroring the zen-tts / tts-stacks collision.
func workspaceTestEnv(t *testing.T) (projectRoot, registered, newPath string) {
	t.Helper()
	projectRoot = t.TempDir()
	old := mcpcfg.ProjectRoot
	mcpcfg.ProjectRoot = projectRoot
	t.Cleanup(func() { mcpcfg.ProjectRoot = old })

	registered = filepath.Join(projectRoot, "Deve", "zen-tts")
	if err := os.MkdirAll(filepath.Join(registered, ".zenmcp"), 0o755); err != nil {
		t.Fatal(err)
	}
	mapPath := filepath.Join(projectRoot, "map.json")
	body := "{\n  \"" + registered + "\": {}\n}\n"
	if err := os.WriteFile(mapPath, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	newPath = filepath.Join(projectRoot, "Deve3rd", "tts-stacks")
	return projectRoot, registered, newPath
}

func readMapKeys(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(mcpcfg.ProjectRoot, "map.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

// TestHandleWorkspaceAutoIndexesGraph pins the freshness behavior: setting a
// workspace also brings its codegraph index up to date, because this call is the
// one moment that knows the agent is about to read the project. Index() is
// incremental, so the cost is a directory walk (tens of ms) unless files changed.
func TestHandleWorkspaceAutoIndexesGraph(t *testing.T) {
	_, _, _ = workspaceTestEnv(t)
	loadWorkspaceConfig(t)

	root := filepath.Join(mcpcfg.ProjectRoot, "Deve", "graph-proj")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(root, "main.go")
	if err := os.WriteFile(src, []byte("package main\n\nfunc helper() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	deps := Deps{Store: shared.NewStore(), Gatekeeper: gatekeeper.New(shared.NewStore())}
	text := resultText(t, HandleWorkspaceAction(context.Background(), root, "", deps))

	if !strings.Contains(text, "indexed 1 file") {
		t.Errorf("want the index summary to report the new source file, got: %s", text)
	}
	if strings.Contains(text, "index skipped") {
		t.Errorf("index must run for a plain project directory, got: %s", text)
	}
	if _, err := os.Stat(filepath.Join(root, ".zenmcp", "codegraph.db")); err != nil {
		t.Errorf("expected a codegraph.db under the workspace: %v", err)
	}
}

// TestHandleWorkspaceAutoIndexDisabledByConfig pins the escape hatch:
// `workspace_auto_index: false` in the project tier leaves the graph untouched.
func TestHandleWorkspaceAutoIndexDisabledByConfig(t *testing.T) {
	_, _, _ = workspaceTestEnv(t)
	loadWorkspaceConfig(t)

	root := filepath.Join(mcpcfg.ProjectRoot, "Deve", "quiet-proj")
	if err := os.MkdirAll(filepath.Join(root, ".zenmcp"), 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"workspace_auto_index": false, "tool_suggestions_enabled": false}`
	if err := os.WriteFile(filepath.Join(root, ".zenmcp", "config.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	deps := Deps{Store: shared.NewStore(), Gatekeeper: gatekeeper.New(shared.NewStore())}
	text := resultText(t, HandleWorkspaceAction(context.Background(), root, "", deps))

	if !strings.Contains(text, "workspace_auto_index is false") {
		t.Errorf("want the skip to name the config key, got: %s", text)
	}
	if _, err := os.Stat(filepath.Join(root, ".zenmcp", "codegraph.db")); !os.IsNotExist(err) {
		t.Errorf("no index may be built when auto-index is off, stat err = %v", err)
	}
}

// TestHandleWorkspaceSkipsProjectContainer pins the guard that replaced the
// watcher's worst failure mode: a workspace that is a *folder of projects* must
// never be indexed in one go, because that is what pinned a CPU.
func TestHandleWorkspaceSkipsProjectContainer(t *testing.T) {
	_, registered, _ := workspaceTestEnv(t)
	loadWorkspaceConfig(t)

	container := filepath.Dir(registered)
	deps := Deps{Store: shared.NewStore(), Gatekeeper: gatekeeper.New(shared.NewStore())}
	text := resultText(t, HandleWorkspaceAction(context.Background(), container, "", deps))

	if !strings.Contains(text, "index skipped") || !strings.Contains(text, "registered project") {
		t.Errorf("want a skip that names the contained registered projects, got: %s", text)
	}
	if _, err := os.Stat(filepath.Join(container, ".zenmcp", "codegraph.db")); !os.IsNotExist(err) {
		t.Errorf("a project container must not be indexed, stat err = %v", err)
	}
}

// TestHandleWorkspaceSkipsSystemRoot pins the other half of the same guard: the
// home directory itself is a workspace the indexer must never walk.
func TestHandleWorkspaceSkipsSystemRoot(t *testing.T) {
	_, _, _ = workspaceTestEnv(t)
	loadWorkspaceConfig(t)

	home := t.TempDir()
	t.Setenv("HOME", home)

	deps := Deps{Store: shared.NewStore(), Gatekeeper: gatekeeper.New(shared.NewStore())}
	text := resultText(t, HandleWorkspaceAction(context.Background(), home, "", deps))

	if !strings.Contains(text, "system root") {
		t.Errorf("want a system-root skip, got: %s", text)
	}
	if _, err := os.Stat(filepath.Join(home, ".zenmcp", "codegraph.db")); !os.IsNotExist(err) {
		t.Errorf("a system root must not be indexed, stat err = %v", err)
	}
}

// TestHandleWorkspaceNewAbsolutePath pins the bug fix: `workspace` with an
// explicit absolute path that does not exist yet must create the directory,
// symlink .zenmcp/map.json and add a fresh map.json entry — it must never
// redirect to the registered project that shares a token with the path.
func TestHandleWorkspaceNewAbsolutePath(t *testing.T) {
	_, registered, newPath := workspaceTestEnv(t)

	deps := Deps{Store: shared.NewStore()}
	res := HandleWorkspaceAction(context.Background(), newPath, "", deps)

	text := resultText(t, res)
	if strings.Contains(text, "failed") || strings.Contains(text, `"error":true`) {
		t.Fatalf("unexpected error payload: %s", text)
	}

	if got, _ := deps.Store.Get("workspace-root"); got != newPath {
		t.Errorf("workspace-root = %q, want %q (hijacked to %q?)", got, newPath, registered)
	}
	if _, err := os.Stat(filepath.Join(newPath, ".zenmcp", "map.json")); err != nil {
		t.Errorf("expected .zenmcp/map.json symlink under the new root: %v", err)
	}

	found := false
	for _, k := range readMapKeys(t) {
		if k == newPath {
			found = true
		}
	}
	if !found {
		t.Errorf("map.json keys %v missing new entry %q", readMapKeys(t), newPath)
	}
}

// TestHandleWorkspaceMissingRelativePathErrors pins that a relative path which
// resolves to nothing is an error, not a fuzzy guess and not a created
// directory relative to the server process.
func TestHandleWorkspaceMissingRelativePathErrors(t *testing.T) {
	_, _, _ = workspaceTestEnv(t)

	deps := Deps{Store: shared.NewStore()}
	res := HandleWorkspaceAction(context.Background(), "no/such/dir", "", deps)

	text := resultText(t, res)
	if !strings.Contains(text, "path does not exist") {
		t.Errorf("want a 'path does not exist' error payload, got: %s", text)
	}
	if got, ok := deps.Store.Get("workspace-root"); ok {
		t.Errorf("workspace-root must stay unchanged, got %q", got)
	}
}

// TestHandleWorkspaceEmptyPathErrors pins the explicit-empty-input guard.
func TestHandleWorkspaceEmptyPathErrors(t *testing.T) {
	_, _, _ = workspaceTestEnv(t)

	deps := Deps{Store: shared.NewStore()}
	res := HandleWorkspaceAction(context.Background(), "   ", "", deps)

	text := resultText(t, res)
	if !strings.Contains(text, "path is required") {
		t.Errorf("want a 'path is required' error payload, got: %s", text)
	}
}
