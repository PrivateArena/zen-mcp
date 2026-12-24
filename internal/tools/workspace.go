package tools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	mcp "github.com/mark3labs/mcp-go/mcp"

	"zen-mcp/internal/gatekeeper"
	"zen-mcp/internal/logfilter"
	"zen-mcp/internal/mcpcfg"
	"zen-mcp/internal/projectmemory"
	"zen-mcp/internal/toolresponse"
	"zen-mcp/internal/toolstate"
	wspkg "zen-mcp/internal/workspace"
)

func defWorkspace(workspace string, deps Deps) ToolDef {
	return ToolDef{
		Name:        "workspace",
		Title:       "Project Workspace",
		Description: "Set the workspace root directory for the current session. Also refreshes the codegraph index of that project (incremental), so later codegraph calls already see its files.",
		Schema: jsonSchema(map[string]any{
			"path": strProp("Absolute or relative path to set as workspace root"),
		}, []string{"path"}),
		Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			path := req.GetArguments()["path"].(string)
			return HandleWorkspaceAction(ctx, path, workspace, deps), nil
		},
	}
}

func HandleWorkspaceAction(ctx context.Context, path, workspace string, deps Deps) *mcp.CallToolResult {
	start := time.Now()
	cwd, _ := os.Getwd()
	workspaceRoot := workspace
	if workspaceRoot == "" {
		workspaceRoot = cwd
	}

	prevPath := workspaceRoot
	if v, ok := deps.Store.Get("workspace-root"); ok && v != "" {
		prevPath = v
	}

	if strings.TrimSpace(path) == "" {
		return toolresponse.WrapErrorWithContext(ctx, "workspace", &workspaceErr{msg: "path is required"}, start)
	}

	aliasMap := wspkg.LoadAliasMap()
	resolver := wspkg.NewPathResolver(aliasMap, "")
	newRoot, ok := resolver.Resolve(path)
	if !ok {
		if !filepath.IsAbs(path) {
			return toolresponse.WrapErrorWithContext(ctx, "workspace", &workspaceErr{msg: "path does not exist: " + path + " (use an absolute path to create a new workspace)"}, start)
		}
		// An explicit absolute path that does not exist yet is a new workspace:
		// create and register it below instead of guessing a registered project
		// whose name merely shares a token with it.
		newRoot = filepath.Clean(path)
	}

	deps.Store.Set("workspace-root", newRoot)
	actualNewRoot := newRoot

	// Write/update the project-root map.json and symlink .zenmcp/map.json to it.
	mapFile := mcpcfg.MapFilePath()
	if _, err := os.Stat(mapFile); os.IsNotExist(err) {
		if err := os.WriteFile(mapFile, []byte("{}"), 0o644); err != nil {
			logfilter.Debugf("[Workspace] Failed to write map.json: %v", err)
		}
	}
	zenmcpDir := filepath.Join(actualNewRoot, ".zenmcp")
	if err := os.MkdirAll(zenmcpDir, 0o755); err != nil {
		logfilter.Debugf("[Workspace] Failed to create .zenmcp dir: %v", err)
	}
	linkPath := filepath.Join(zenmcpDir, "map.json")
	_ = os.Remove(linkPath)
	if err := os.Symlink(mapFile, linkPath); err != nil {
		logfilter.Info("[Workspace] Failed to create .zenmcp/map.json symlink: " + err.Error())
	}

	// Register only after the directory tree exists: RegisterProjectInMap skips
	// projects without a .zenmcp dir, and this call is what creates it for a new
	// workspace.
	projectmemory.RegisterProjectInMap(actualNewRoot, nil)

	toolsChanged := []string{}
	resolvedNewRoot := actualNewRoot
	if resolvedNewRoot != prevPath && deps.Reg != nil {
		// Reported only: the MCP server instance for the new root applies its own
		// tool states when it is built, so this call cannot mis-flag whichever
		// workspace the request happened to arrive on.
		if changed := toolstate.DiffToolStates(resolvedNewRoot, deps.Reg); changed != nil {
			toolsChanged = changed
		}
	}

	result := map[string]any{
		//"path":      resolvedNewRoot,
		//"prev_path": prevPath,
		"message": "Workspace -> " + resolvedNewRoot,
	}
	if len(toolsChanged) > 0 {
		result["tools_changed"] = toolsChanged
	}
	if note := autoIndexCodegraph(resolvedNewRoot, aliasMap, deps.Gatekeeper); note != "" {
		result["codegraph"] = note
	}
	return toolresponse.WrapSuccess(ctx, "workspace", result, start)
}

// autoIndexCodegraph brings the codegraph index of a workspace root up to date so
// the next codegraph call can already answer questions about files nobody has
// opened yet. Index() is incremental (mtime plus content-hash diff), so a project
// with no edits costs one directory walk and parses nothing: about 40 ms for 180
// files, against about 2.5 s to index those same 180 files from scratch.
//
// This is the simple replacement for the fsnotify watcher (see watcher.go), whose
// per-event re-index of broad trees could pin a CPU. Here the work happens once,
// synchronously, over exactly the tree the caller just named, and the caller gets
// the summary back in its own response. Every reason NOT to index is reported the
// same way, so an agent is never left wondering why a graph query has no data.
func autoIndexCodegraph(root string, aliasMap map[string]string, gk *gatekeeper.Gatekeeper) string {
	if c := mcpcfg.For(root); c != nil && !c.WorkspaceAutoIndex {
		// Opt-out, machine-wide or in the project's own .zenmcp/config.json.
		return "index skipped: workspace_auto_index is false"
	}
	if gk != nil && gk.IsPathUnderRestrictedRoot(root) {
		return "index skipped: " + root + " is a system root, not a project"
	}
	if n := registeredProjectsUnder(root, aliasMap); n > 0 {
		return fmt.Sprintf("index skipped: %s holds %d registered project(s); set the workspace to the project you work on", root, n)
	}

	session, err := getSessionByWorkspace(root)
	if err != nil || len(session.entries) == 0 {
		return "index skipped: no codegraph could be opened for " + root
	}
	summary, err := actionIndex(session, 0)
	if err != nil {
		return "index skipped: " + err.Error()
	}
	if summary == "" {
		return "index skipped: no graph scope under " + root
	}
	logfilter.Debugf("[Workspace] codegraph auto-index %s: %s", root, summary)
	return summary
}

// registeredProjectsUnder counts the projects registered in map.json that live
// inside root. A workspace holding other registered projects is a container of
// projects rather than one, and indexing it would parse every project under it.
func registeredProjectsUnder(root string, aliasMap map[string]string) int {
	count := 0
	seen := make(map[string]bool, len(aliasMap))
	for _, project := range aliasMap {
		if seen[project] {
			continue
		}
		seen[project] = true
		rel, err := filepath.Rel(root, project)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, "../") {
			continue
		}
		count++
	}
	return count
}

type workspaceErr struct{ msg string }

func (e *workspaceErr) Error() string { return e.msg }
