package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	mcp "github.com/mark3labs/mcp-go/mcp"

	"zen-mcp/internal/mcpcfg"
	"zen-mcp/internal/shared"
)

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

// TestHandleWorkspaceNewAbsolutePath pins the bug fix: `workspace` with an
// explicit absolute path that does not exist yet must create the directory,
// symlink .zenmcp/map.json and add a fresh map.json entry — it must never
// redirect to the registered project that shares a token with the path.
func TestHandleWorkspaceNewAbsolutePath(t *testing.T) {
	_, registered, newPath := workspaceTestEnv(t)

	deps := Deps{Store: shared.NewStore()}
	res := HandleWorkspaceAction(context.Background(), newPath, "", deps)

	text := ""
	for _, c := range res.Content {
		if tc, ok := c.(mcp.TextContent); ok {
			text += tc.Text
		}
	}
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

	text := ""
	for _, c := range res.Content {
		if tc, ok := c.(mcp.TextContent); ok {
			text += tc.Text
		}
	}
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

	text := ""
	for _, c := range res.Content {
		if tc, ok := c.(mcp.TextContent); ok {
			text += tc.Text
		}
	}
	if !strings.Contains(text, "path is required") {
		t.Errorf("want a 'path is required' error payload, got: %s", text)
	}
}
