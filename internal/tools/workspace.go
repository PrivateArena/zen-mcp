package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	mcp "github.com/mark3labs/mcp-go/mcp"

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
		Description: "Set the workspace root directory for the current session.",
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

	resolver := wspkg.NewPathResolver(wspkg.LoadAliasMap(), "")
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
	return toolresponse.WrapSuccess(ctx, "workspace", result, start)
}

type workspaceErr struct{ msg string }

func (e *workspaceErr) Error() string { return e.msg }
