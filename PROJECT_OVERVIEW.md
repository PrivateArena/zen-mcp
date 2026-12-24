<!-- codegraph-file-count: 144, last-commit: 78455a622db589e45ef400fe70a0eaedc974622e -->
# zen-mcp — MCP Server for Zen IDE (Go 1.24)

## Purpose

zen-mcp is a Go-native, high-throughput MCP (Model Context Protocol) server that serves a Zen Browser/IDE with ~24 domain tools plus a terminal REPL and a CLI wrapper generator. It replaces the original TypeScript implementation: all tool logic (shell/run sandboxing, Firefox bridge automation, codegraph indexing/query, project memory, sequential thinking, async job pooling, skills/prompts, whiteboard-backed shared memory) is implemented directly in Go with zero runtime dependency on the TS codebase. The server runs in **stateless mode** (no MCP session ID negotiation) over a Streamable HTTP transport backed by `mark3labs/mcp-go`, with per-workspace `mcpserver` instances cached and LRU-reaped.

## Architecture

```
HTTP JSON-RPC (12 stateless routes, X-Workspace / body workspace detect)
  → server.routes.postMCP → serverCache.getOrCreate(workspace) → mcpserver
    → tools.AllDefs[defX] → HandleX → toolresponse.Wrap{Success,Error}
  Core subsystems: codegraph (tree-sitter→SQLite+FTS5) · projectmemory (.zenmcp brain)
  · pooling (async job registry) · gatekeeper (path/command safety) · shell/exec+tokenoptimizer
  Sidecars: terminal REPL (commander.ExecuteTool) · Firefox bridge · whiteboard client
```

## File Tree

```
zen-mcp/
  main.go                          # entry point: config load, 2 HTTP servers, terminal commander
  internal/
    server/                        # stateless MCP HTTP layer, server cache, pooling wiring, tools/list rewriter
    tools/                         # tool definitions (defX) + handlers (HandleX), Deps/ToolDef, AllDefs
    toolregistry/ toolresponse/    # registry, result wrapping, telemetry hooks, orphan detection
    toolstate/ toolsuggestions/    # enable-state layering, action validation & mistake correction
    pooling/                       # async job registry (registry.go) + handler wrapper (wrap.go)
    gatekeeper/                    # path/command safety: ValidatePathSafety, interactive confirmations
    shell/exec processes tokenoptimizer   # process execution, abort-all, output compaction
    codegraph/                     # tree-sitter indexer, SQLite+FTS5 storage, 10 language plugins
    projectmemory/                 # brain timeline (v1→v3), FTS index, git signals, virtual context
    prompts/ skills/               # prompt templates (YAML+frontmatter), CLI-mode transform, skill detection
    terminal/  terminal/handlers/  # raw-mode REPL (commander.go) + 14 CLI command handlers
    bridge/ agentbridge/           # Firefox bridge POST client + web-agent delegation
    analysis/ whiteboard/          # output file-type detection, whiteboard REST client
    mcpcfg/ shared/ workspace/     # config (merge+watch), KV store, path resolution
    telemetry/ logfilter/          # SQLite tool-call telemetry, leveled logging filter
```

## Component Roles

Single-language Go project. Grouped by layer; LOC approximate.

### Transport / server core

| File / Module | Role | LOC | Key Exports (with signatures) |
|---|---|---|---|
| internal/server/routes.go | Registers the 12 stateless HTTP routes; dispatches tools/call to cached mcpserver instances | ~460 | `SetupRoutes(mux *http.ServeMux, deps RouteDeps)`; `(d RouteDeps) postMCP(w, r)`; `detectWorkspace(msg rpcMessage, r *http.Request, st *shared.Store) string`; `autoDetectWorkspace(r *http.Request, st *shared.Store) string`; `serverCache.getOrCreate(logicalID, factory, registry) *mcpserver.MCPServer`; `SetRequestAbortObserver(fn func(method string, elapsedMs int64, reason string))` |
| internal/server/tools.go | Wires all registered tools, pool wrapping, tool catalog resource, disabled filtering | ~100 | `RegisterAllTools(ctx, srv *mcpserver.MCPServer, reg *toolregistry.ToolRegistry, deps tools.Deps, workspace string) error`; `wrapIfPooled(name string, handler toolregistry.Handler) toolregistry.Handler`; `FilterEnabled(reg) (ctx, tools) []mcp.Tool` |
| internal/server/pool.go | Global server-cache pool with idle reaping | ~66 | `StartIdleReaper() func()`; `snapshotServerCaches() []*serverCache` |
| internal/server/patch.go | Per-tool timeouts, aborted-request cause detection | ~129 | `WrapHandlerWithTimeout(name string, inner toolregistry.Handler, getTimeout func(string) time.Duration) toolregistry.Handler`; `abortReason(ctx) string` |
| internal/server/toolslist.go | Rewrites tools/list JSON to inject annotations | ~112 | `toolsListRewriter(w http.ResponseWriter) *bufferingWriter`; `rewriteToolsListJSON(body []byte) ([]byte, bool)` |
| internal/server/catalog.go | Publishes tools:catalog resource | ~81 | `buildToolCatalog(reg *toolregistry.ToolRegistry) string` |
| internal/server/shutdown.go | SIGINT/SIGTERM handling | ~33 | `SetupShutdownHandlers(mode string, logf func(format string, args ...any)) chan struct{}` |
| internal/pooling/registry.go | Async job registry backing the pool tool (new in f1354bb) | ~293 | `NewRegistry(ttl, grace time.Duration, max int) *Registry`; `Register(name string, job *Job) (string, error)`; `LongPoll(ctx, id, wait) PollOutcome`; `Complete(id, res *mcp.CallToolResult) bool`; `Cancel(id) bool`; `Global() *Registry` |
| internal/pooling/wrap.go | Detaches long-running tool calls into a pooled job | ~134 | `Wrap(name string, reg *Registry, inner toolregistry.Handler) toolregistry.Handler` |
| internal/toolregistry/registry.go | Registry of tool name → registration (handler, schema, enabled) | ~91 | `Create() *ToolRegistry`; `Track(reg ToolRegistration)`; `GetTool(name) (*ToolRegistration, bool)`; `SetToolEnabled(name string, enabled bool) bool` |
| internal/toolresponse/response.go | Uniform CallToolResult wrapping, telemetry, timeouts, orphan suppression | ~460 | `WrapSuccess(ctx, tool string, data any, start time.Time) *mcp.CallToolResult`; `WrapError(tool string, err error, start time.Time) *mcp.CallToolResult`; `RenderOutput(format string, data any) string`; `SetTimeoutObserver(fn func(tool, kind string, elapsedMs int64))` |
| internal/toolstate/toolstate.go | Workspace + global enable-state layering | ~150 | `ResolveToolState(name, workspaceRoot string, workspaceCfg map[string]bool, reg *toolregistry.ToolRegistry) ToolStateLayers`; `ApplyToolStates(workspaceRoot string, reg) ApplyResult`; `DiffToolStates(workspaceRoot string, reg) []string` (report-only, no mutation) |
| internal/toolsuggestions/suggestions.go | Validates tool calls, formats corrective suggestions | ~405 | `ValidateToolCall(toolName, action string, suppliedParams map[string]any, schema any) ValidationResult`; `FormatSuggestion(toolName, errorMessage, action string, schema any) string`; `FindMistakeCorrection(toolName, errorMessage, action string, schema any) *MistakeCorrection` |
| internal/shared/state.go | Concurrent string KV store, per-key change callbacks | ~79 | `NewStore() *Store`; `Set(key, value string)`; `Get(key) (string, bool)`; `OnChange(key string, fn func(string)) func()` |
| main.go | Entry: config init, newMcpServer, runHTTPServers (two ports) | ~260 | `newMcpServer(id, reg, deps) *mcpserver.MCPServer`; `newWorkspaceServer(id, catalog, deps) *mcpserver.MCPServer` — one tool registry per workspace, mirrored into the process-wide catalog | `runHTTPServers(startTime, cfg, store, shutdownCh) error` |

### MCP tools (definition + dispatch)

| File / Module | Role | LOC | Key Exports (with signatures) |
|---|---|---|---|
| internal/tools/types.go | Shared Deps/ToolDef types; the single registration axis for all tools | ~74 | `AllDefs(workspace string, deps Deps) []ToolDef`; `jsonSchema(properties map[string]any, required []string) map[string]any` |
| internal/tools/codegraph.go | Largest tool: 16 codegraph actions over layered root/sub-graph DBs | ~1320 | `HandleCodegraphAction(ctx, workspace string, deps Deps, req mcp.CallToolRequest) *mcp.CallToolResult`; `discoverGraphRoots(workspaceRoot string) []string`; `expandQueryPaths(query string, session *layeredGraphSession) []string`; `actionIndex/actionMap/actionNeighbors/actionUsage/actionSkeletons/actionRelated/actionImpact/actionShortestPath/actionFindCycles/actionExplain/...` |
| internal/tools/think.go | Sequential thinking + plan/task manager (plan.md persisted) | ~549 | `HandleThinkAction(ctx, workspace string, req mcp.CallToolRequest) *mcp.CallToolResult`; `(s *sequentialThinkingServer) processThought(input thoughtData) map[string]any`; `(p *planManager) createPlan(projectName, objective string, taskTitles []string) string` |
| internal/tools/browser.go | Firefox bridge browser control (navigate/read/chat/request/eval) | ~670 | `HandleBrowserAction(ctx, workspace string, deps Deps, req mcp.CallToolRequest) *mcp.CallToolResult`; `wrapBridgeOutput(ctx, action string, bridgeParams map[string]any, deps Deps, workspace string, start time.Time) any` |
| internal/tools/chat.go | The bridge `chat` flow as its own lite tool (provider x message fan-out, uploads, visual reasoning) | ~580 | `HandleChatAction(ctx, workspace string, deps Deps, req mcp.CallToolRequest) *mcp.CallToolResult`; `chatListParam(name string, v any) ([]string, error)`; `chatScreenshotParam(v any, alias any) (any, error)`; `chatBody(res map[string]any, providers []string) (string, error)`; `chatReplyDocument(action, reply, workspace string, deps Deps) (string, bool)` (shared with browser chat) |
| internal/tools/shell.go | Shell execution with gatekeeping + token-profile optimization | ~180 | `HandleShellAction(ctx, workspace string, deps Deps, req mcp.CallToolRequest) *mcp.CallToolResult`; `tokenOptConfig(cfg mcpcfg.ZenConfig) tokenoptimizer.Config`; `toBlacklist(entries) []tokenoptimizer.BlacklistEntry` |
| internal/tools/run.go | Sandboxed run tool with sandbox language config | ~199 | `HandleRunAction(ctx, deps Deps, req mcp.CallToolRequest) *mcp.CallToolResult`; `randHex() string` |
| internal/tools/capture.go | Screen/UI capture for a vision loop: launch an app, wait for its window and its first painted frame, capture it on a real or managed (Xvfb) display, report the pid, optionally stop everything again | ~840 | `HandleCaptureAction(ctx, workspace string, deps Deps, req mcp.CallToolRequest) *mcp.CallToolResult` (dispatches screenshot/windows/kill); `HandleScreenshotCapture(ctx, deps Deps, args map[string]any, start time.Time)`; `HandleCaptureWindows`, `HandleCaptureKill`; `parseCaptureRequest(args) (*captureRequest, error)`; `HandleCollaborateCapture(ctx, apiAddr, targetPath string, start time.Time, deps Deps)`; `NewCollaborationRegistry() *CollaborationRegistry` |
| internal/tools/args.go | Strict tool-argument readers: a CLI wrapper sends every flag as a string, so `-p 123` read with a bare `.(float64)` became 0 in silence | ~100 | `strArg(args, key) (string, bool, error)`; `numArg(args, key) (float64, bool, error)`; `boolArg(args, key) (bool, bool, error)` |
| internal/tools/automation.go | zen-cap automation HTTP API client (exec/validate/run/status/abort + window/script/action discovery) | ~855 | `HandleAutomation(ctx, workspace string, deps Deps, req mcp.CallToolRequest) *mcp.CallToolResult`; `AutomationCodeOf(err error) string`; `type zenCapError struct{Status int; Code, Message string; Result map[string]any}` |
| internal/tools/uivision.go | Launches a GUI binary for capturable UI, process-group isolation | ~115 | `HandleUiVisionAction(ctx, workspace string, deps Deps, req mcp.CallToolRequest) *mcp.CallToolResult`; `setPgidSysProcAttr() *unix.SysProcAttr` |
| internal/tools/memory.go | Save/load project memory state, recent commands, dependencies | ~268 | `HandleMemoryAction(ctx, workspace string, deps Deps, req mcp.CallToolRequest) *mcp.CallToolResult`; `actionSave(dataDir, memoryName, dbPath, workspace, sessionTitle, objective, sessionNotes string) map[string]any`; `actionScope(workspace, scope string) map[string]any` |
| internal/tools/context.go | Retrieves indexed project context | ~105 | `HandleContextAction(ctx, workspace string, deps Deps, req mcp.CallToolRequest) *mcp.CallToolResult`; `actionRetrieveContext(dbPath, query string) map[string]any` |
| internal/tools/memoryisolate.go | Whiteboard-backed isolated memory cards (load/save/scope) | ~215 | `HandleIsolateLoad/HandleIsolateSave/HandleIsolateScope(ctx, client *whiteboard.Client, ws string, args map[string]any, start time.Time) *mcp.CallToolResult` |
| internal/tools/memoryshared.go | Shared/multi-project memory via whiteboard REST | ~263 | `HandleSharedLoad(ctx, client *whiteboard.Client, ws string, args map[string]any, start time.Time) *mcp.CallToolResult`; `loadRelatedProjects() map[string][]string` |
| internal/tools/pool.go | Pool tool: poll/cancel/status/list over pooling.Registry; reports who holds the bridge turn. Intro-Commit f1354bbfea2fc72fbb2068b047639d5e603478a4 | ~130 | `HandlePoolAction(ctx, reg *pooling.Registry, req mcp.CallToolRequest) *mcp.CallToolResult`; `statusPayload(state, id string, reg) map[string]any` |
| internal/tools/skills.go | Skill list/get/outline with bundled resource resolution and markdown section filtering | ~200 | `HandleSkillsAction(ctx, workspace string, deps Deps, req mcp.CallToolRequest)`; `handleSkillsList(ctx, start)`; `handleSkillsGet(ctx, id string, sections []string, start)`; `handleSkillsOutline(ctx, id string, start)`; `loadSkill(id, action string)`, `skillFilterLine(path string, filter *skills.SectionFilterResult)` |
| internal/tools/workspace.go | Set active workspace (resolved via shared store); refreshes the workspace's codegraph index; conditionally reports `tools_changed` only when non-empty | ~150 | `HandleWorkspaceAction(ctx, path, workspace string, deps Deps) *mcp.CallToolResult`; `autoIndexCodegraph(root string, aliasMap map[string]string, gk *gatekeeper.Gatekeeper) string` (never skips silently: the reason is the return value); `registeredProjectsUnder(root, aliasMap) int` |
| internal/tools/colab.go | Collaboration card exchange with gateway | ~90 | `HandleColabAction(ctx, workspace string, deps Deps, req mcp.CallToolRequest) *mcp.CallToolResult` |

### codegraph engine

| File / Module | Role | LOC | Key Exports (with signatures) |
|---|---|---|---|
| internal/codegraph/engine.go | Top-level engine: index, search, map, skeleton, related, deadcode, impact, cycles | ~1132 | `NewCodeGraph(rootDir string) (*CodeGraph, error)`; `Index() (*IndexResult, error)`; `Search(query string, limit int) ([]NodeSearchResult, error)`; `GetSkeleton(relPath string) (string, error)`; `RelatedFiles(filePath string, limit int) ([]RelatedRecord, error)`; `FindDeadCode(query string, limit int) (*DeadcodeResult, error)` |
| internal/codegraph/storage.go | SQLite (modernc) persistence: schema, prepared statements, FTS5, relations | ~1349 | `NewStorage(dbPath string) (*Storage, error)`; `UpsertFile(fr FileRecord) (int64, error)`; `InsertNodes(nodes []NodeRecord) (int64, error)`; `GetRelatedForFile(filePath string, limit int) ([]RelatedRecord, error)`; `RunInTransaction(fn func(tx *sql.Tx) error) error` |
| internal/codegraph/scanner.go | Disk walk, incremental pro/profiling, ignore + exclusions, TS path aliases, per-language size budget | ~380 | `NewScanner(storage *Storage, rootDir string) *Scanner`; `GetFilesToProcess() ([]FileRecord, error)`; `GetFileDetails(relPath) (content string, hash string, mtime int64, language string, isTest bool, err error)`; `ResolveAlias(specifier string) string`; `fileSizeLimit(relPath) int64` (500 KB, 4 MB for `.gd` data-table scripts) |
| internal/codegraph/parser.go | Singleton tree-sitter parser + shared query helpers | ~247 | `GetParser() *Parser`; `Parse(ext string, src []byte) ([]ParsedNode, []ParsedRelation, error)`; `ExtractQueryMatches(lang, node, src, queryStr, symbolType, nodes)`; `DeduplicateNodes`, `DeduplicateRelations` |
| internal/codegraph/godotproject.go | `project.godot` manifest reader: autoload singletons, main scene, editor plugins | ~110 | `parseGodotProject(content string) []ParsedNode`; feeds `parseManifestContent`, so `[autoload]` names are resolvable edge targets before Phase 3 |
| internal/codegraph/types.go | Node/relation/result records | ~68 | `ParsedNode`, `ParsedRelation`, `RelatedRecord`, `DeadcodeResult`, `ShortestPathResult`, `CycleRecord` |
| internal/codegraph/languages_*.go (10 files) | Per-language tree-sitter grammar plugins (C, C++, GDScript, Go, Java, Lua, Python, Ruby, Rust, TS) | ~150–550 ea | each `func (p *<lang>Plugin) Parse(src []byte) ([]ParsedNode, []ParsedRelation, error)`; base surface in `languages_base.go`: `type LanguagePlugin interface{...}`; GDScript is one scope-tracking walk (`languages_gdscript.go`) because Godot member chains (`attribute`/`attribute_call`) and the script-as-class layout do not decompose into per-kind queries |

### project memory & prompts

| File / Module | Role | LOC | Key Exports (with signatures) |
|---|---|---|---|
| internal/projectmemory/ftsindex.go | Memory FTS index, virtual context, recent commands | ~499 | `GetDatabase(dbPath string) *sql.DB`; `IndexActiveMemory(dbPath string, items []MemoryIndexItem)`; `SearchIndexedMemory(dbPath, query string, limit int) []SearchResult`; `IndexVirtualContext(dbPath string, data VirtualContextData) string`; `RecentCommands(dbPath string) []RecentCommand` |
| internal/projectmemory/timeline.go | Brain event schema v1→v3 migration, JSONL append/reconstruct | ~384 | `MigrateToV3(raw map[string]any) BrainEvent`; `AppendEvent(dataDir, memoryName string, event BrainEvent) error`; `ReconstructState(dataDir, memoryName string) ReconstructedState`; `LatestEvent(dataDir, memoryName string) (BrainEvent, bool)` |
| internal/projectmemory/registermap.go | Ordered JSON registry map of registered projects | ~150 | `RegisterProjectInMap(projectPath string, dependencies []string)` |
| internal/projectmemory/gitsignals.go | Git signal extraction since last visit | ~88 | `GetGitSignals(workspaceRoot, lastVisitedIso string) GitSignals` |
| internal/projectmemory/markdown.go | Key-ordered JSON → markdown serialization | ~130 | `JSONToMarkdown(raw string) string` |
| internal/prompts/loader.go | Loads prompt defs from YAML dirs, modular prompts, and skill-generated prompts | ~229 | `LoadPromptDefinitions() ([]PromptDefinition, error)`; `GetPromptDefinition(name string) (PromptDefinition, bool)` |
| internal/prompts/registration.go | Registers prompts/resources on the MCP server | ~83 | `RegisterPrompts(srv *mcpserver.MCPServer, workspace string)`; `RegisterResources(srv *mcpserver.MCPServer)` |
| internal/prompts/resolver.go | Resolves prompt templates with args + string substitution | ~114 | `ResolvePrompt(p PromptDefinition, args map[string]string, workspace string) (string, error)`; `WriteDebugLog(msg string)` |
| internal/prompts/skilldetector.go | Detects skills from trigger phrases/names in args | ~185 | `DetectSkills(argText string, enableTrigger, enableName bool, alreadyInjected map[string]bool) ([]DetectedSkill, error)`; `LoadSkillContent(skillID string) (string, error)` |
| internal/prompts/climode.go | Rewrites MCP RPC text into CLI wrapper syntax (idempotent) | ~243 | `TransformMCPToCLI(text string) string`; `CLITool(mcpName string) string` |
| internal/prompts/parser.go + substitutions.go | Placeholder {{ARG}} parsing and template substitution | ~95 | `substitutePlaceholders(template string, args map[string]string, known map[string]bool) string`; `SubstituteTemplate(template string, args map[string]string, argDefs []PromptArgument) string` |
| internal/skills/reference_resolver.go | Loads skills, resolves file references and command hints | ~317 | `LoadSkills() ([]SkillRegistryEntry, error)`; `ResolveSkillContent(content, skillBaseDir, skillID string) ResolvedSkillContent`; `ScanKnowledgeBase(skillBaseDir, skillID string) ([]ResolvedReference, error)` |
| internal/skills/sections.go | ATX-heading parser for skill markdown: the `<idx> <level> <heading> <start:end>` outline, and filtering a skill down to the sections asked for | ~480 | `ParseSections(content string) []Section`; `(Section) Range() string`; `FilterSections(content string, selectors []string) SectionFilterResult` (Content, Blocks, Spans, Kept); `SectionOutline(sections []Section) string`; `SuggestSections(sections []Section, selectors []string, limit int) []string`; `TopSectionTitles(sections []Section) []string`; `LineCount(content string) int` |

### execution safety & shell

| File / Module | Role | LOC | Key Exports (with signatures) |
|---|---|---|---|
| internal/gatekeeper/gatekeeper.go | Path allow-lists, dangerous roots, interactive confirmations, command validation | ~552 | `New(store *shared.Store) *Gatekeeper`; `ValidatePathSafety(path, operationName string) error`; `ValidatePathSafetySync(path, operationName string) error`; `ValidateCommandPayload(command, execDir string) error`; `RequestUserConfirmation(description, targetPath string) Decision`; `IsPathAllowed(path string) bool` |
| internal/shell/exec/exec.go | Command + sandbox execution with double timeouts and PGID | ~311 | `Run(command, cwd string, timeoutMs, activityTimeoutMs int) Result`; `RunSandbox(name string, args []string, cwd, stdin string, activityMs, hardMs int) SandboxResult` |
| internal/shell/processes/processes.go | Global child-process registry + AbortAll | ~59 | `Register(cmd *exec.Cmd)`; `Unregister(cmd *exec.Cmd)`; `AbortAll()` |
| internal/shell/tokenoptimizer/tokenoptimizer.go | Output token savings engine: compactor per command, blacklist, profiles, redirect-to-file | ~1341 | `OptimizeOutput(command, output string, options Options, cfg Config) string`; `ApplyBlacklist(command, output string, blacklist []BlacklistEntry) *string`; `ApplyTokenProfiles(command, stdout, stderr string, options Options, cfg Config) ProfileResult`; `GetSavings(original, filtered string) int` |

### terminal & sidecars

| File / Module | Role | LOC | Key Exports (with signatures) |
|---|---|---|---|
| internal/terminal/commander.go | Raw-mode interactive REPL, command dispatch, tool execution | ~440 | `StartTerminalCommander(shutdownCh <-chan struct{})`; `ExecuteTool(name string, args map[string]any) string`; `MakeFakeRequest(args map[string]any) mcp.CallToolRequest`; `ParseCodegraphArgs(args []string) ParsedCodegraphArgs` |
| internal/terminal/exportcli.go | Generates `zen-*` shell wrapper scripts with short-flag aliases + array params | ~600 | `ExportCLI(w io.Writer, cliPort, mcpPort int)`; `ExportCLIWithShort(w io.Writer, cliPort, mcpPort int, short bool)`; `ExportCliClean(w io.Writer)`; `collectParams(schema map[string]any) []cliParam`; `shortAliasMap(params []cliParam) map[string]string`; `writeAtomic(dest, content string) error`; generated preamble resolves the workspace: `ZENMCP_WORKSPACE_ROOT` > nearest `.zenmcp/config.json` upward from pwd > the server's shared store > pwd (`--dry-run` prints `workspace_src`; `ZENMCP_DEBUG_WORKSPACE=1` logs the tier on stderr) |
| internal/terminal/handlers/*.go (14 files) | `init()`-registered CLI commands (browser, codegraph, gatekeeper, git, index, leech, memory, prompts, refactor, shell, skills, system, vision, workspace) | ~20–240 ea | init-only registration: `func init()` calling `commander.Register(name, handler)`; notable exports: `cd(args []string) error`, `runGitCommand(workdir string, args ...string) (string, error)`, `brainExtract(args []string) error` |
| internal/bridge/bridge.go | Firefox bridge JSON POST client + response sanitization | ~210 | `CallBridge(ctx, action string, params map[string]any) (map[string]any, error)`; `DecodeHTMLEntities(text string) string`; `FixMojibake(text string) string` |
| internal/bridge/gate.go | FIFO reservation queue over the single-resource bridge (one turn at a time, sequence-scoped) | ~380 | `DefaultGate() *Gate`; `(g *Gate) Acquire(ctx, label string) (release func(), err error)`; `(g *Gate) Status() Status`; `WithTurn(ctx, label string) (context.Context, func(), error)`; `Held(ctx) bool`; `QueueStatus() Status`; `ErrBridgeBusy` |
| internal/bridge/address.go | Tab-addressed routing: the bridge's TabRegistry id licenses parallel calls, queued per tab instead of per browser | ~215 | `CallTabAction`-style routing inside `CallBridge`; `TabID(res map[string]any) string`; `RegistryID(v any) string`; `WithTabTurn(ctx, tabID, label string) (context.Context, func(), error)`; `TabTurn(ctx) string`; `FocusBound(action string) bool`; `TabQueueStatus(tabID string) (Status, bool)` |
| internal/tools/tabflow.go | Tab-addressed page flows shared by fetch/search/browser read: own background tab, id on every step, tab closed on the way out | ~105 | `navigateParamsTab(targetURL string, timeoutMs int, container string) map[string]any`; `requireTabID(nav map[string]any, targetURL string) (string, error)`; `withTab`/`addressStep`/`tabStepParams`; `closeTabFlow(ctx, tabID)`; `verifyTab(res map[string]any, tabID, subject string) error` |
| internal/agentbridge/agentbridge.go | Delegates chat to a web agent through the bridge | ~72 | `DelegateToWebAgent(ctx, params AgentChatParams) (string, error)` |
| internal/whiteboard/client.go | REST client for the whiteboard card service | ~256 | `NewClient(baseURL, slug, title, owner string) *Client`; `EnsureBoard(ctx) error`; `UpsertCard(ctx, slug, title, content, group string) error`; `LoadBoardState(ctx) (BoardState, error)`; `LinkCards(ctx, fromCard, toCard string) error` |
| internal/analysis/analysis.go + filetype.go | Analyzes command output (file-type detection, saved analysis) | ~344 | `AnalyzeOutput(text string) OutputAnalysis`; `DetectFileType(text string) FileTypeResult`; `StoreOutputAnalysis(dbPath, virtID string, analysis OutputAnalysis) error` |

### config & logging

| File / Module | Role | LOC | Key Exports (with signatures) |
|---|---|---|---|
| internal/mcpcfg/config.go | Two-tier config: defaults + global config.json deep-merged, + fsnotify watch | ~520 | `Load() error`; `Get() *ZenConfig`; `GetToolConfig(toolName string) ToolConfig`; `WatchConfig(reload func()) func()`; `DaemonURL() string`; `FirefoxBridgeURL() string` |
| internal/mcpcfg/workspace.go | The project tier: `<workspace>/.zenmcp/config.json` deep-merged over the global config, cached per workspace | ~290 | `For(workspaceRoot string) *ZenConfig`; `LoadFor(workspaceRoot string) (*ZenConfig, error)`; `ProjectConfigFilePath(ws) string`; `ReadProjectConfigRaw(ws) map[string]any`; `ResetWorkspaceTiers()` |
| internal/mcpcfg/paths.go | Resolved config/wiki/map/prompt/skills/telemetry paths | ~58 | `ConfigFilePath() string`; `SkillsDir() string`; `TelemetryDir() string` |
| internal/workspace/resolver.go + resolve.go | Fuzzy workspace-path resolution + priority fallback chain | ~224 | `NewPathResolver(aliasMap map[string]string, cwd string) *PathResolver`; `Resolve(input string) (string, bool)`; `ResolveWorkspace(inputWorkspace, registrationWorkspace string, st *shared.Store) string` |
| internal/telemetry/telemetry.go | Tool-call telemetry to SQLite + CLI query | ~354 | `LogToolCall(tool, action string, success bool, errorMessage string, durationMs ...int64) error`; `QueryTelemetry(args []string) string`; `Close() error` |
| internal/logfilter/logfilter.go | Leveled logging with security bypass and stdio file redirect | ~169 | `Setup(level string)`; `SetStdioFile(path string) error`; `Info/Debug/Warn/Error(args ...any)`; `Infof/Debugf/Warnf/Errorf(format string, args ...any)` |

## Cross-References

Central files by fan-in/fan-out from codegraph `related`:

| File | Called by / calls | Why it's central |
|---|---|---|
| internal/server/routes.go | `main.go:runHTTPServers`; calls `shared.NewStore`, `workspace.Resolve`, `toolslist`, `patch.WrapHandlerWithTimeout`; tested by `routes_test.go` | Dispatches every incoming MCP call to the workspace-scoped mcpserver; 12 routes + workspace detection live here |
| internal/tools/types.go | All `defX` files (defBrowser, defShell, defThink, …), `server/tools.go:RegisterAllTools`, `terminal/exportcli.go:collectTools` | Single registration axis — every tool's schema flows through `AllDefs`/`Deps` |
| internal/toolresponse/response.go | Every `HandleX` wraps results via `WrapSuccess`/`WrapError`; `server/patch.go` timeout wrapper; `terminal/commander.go:ExecuteTool`; `tools/browser.go` … | Uniform result/error/telemetry/orphan handling for all tool output |
| internal/codegraph/engine.go | `tools/codegraph.go` (all 19 actions), `terminal/handlers/codegraph.go`; calls `storage.go`, `scanner.go`, `parser.go`, `languages_*.go` | Gateway to indexing + every graph query; layered session logic sits above it |
| internal/pooling/registry.go | `pooling/wrap.go`, `tools/pool.go:HandlePoolAction`, `server/tools.go:wrapIfPooled`; e2e via `server/pooling_e2e_test.go` | The 2025 async-pooling feature: job registration, long-poll, TTL/grace reaping |
| internal/logfilter/logfilter.go | `SetStdioFile`/`Setup`/`emit` referenced across all packages (810 refs) | Global leveled-logging glue; security-bypass filtering shared by every subsystem |

## Data Flow

```
MCP client ── HTTP JSON-RPC (POST /mcp, /tools/call, /initialize) ──▶ server.routes.SetupRoutes
   X-Workspace header or body.workspace ──▶ autoDetectWorkspace ─▶ serverCache.getOrCreate(logicalID)
      ──▶ mcpserver (mcp-go StreamableHTTPServer) ─▶ FilterEnabled ─▶ toolregistry handler
         ─▶ HandleX(ctx, req) ─▶ (gatekeeper|shell/exec|codegraph|projectmemory|pooling) ─▶ WrapSuccess/WrapError
Sidecars: Firefox bridge (POST) ◀─ tools/browser, bridge.CallBridge ; whiteboard REST ◀─ memoryisolate/shared
Terminal REPL ── commander.ExecuteTool ──▶ same tool handlers (MakeFakeRequest)
```

## Key Architectural Patterns

1. **Stateless per-workspace server cache**: `serverCache.getOrCreate(logicalID, factory, registry)` mints one `mcpserver` per workspace with LRU cap + `StartIdleReaper`; no MCP session IDs are ever stored (AGENTS.md routes.go:162).
2. **Tool = defX + HandleX pair**: each tool declares `defX(workspace, deps Deps) ToolDef` (JSON schema via `jsonSchema` helpers) plus a `HandleX(ctx, workspace, deps, req mcp.CallToolRequest) *mcp.CallToolResult` that dispatches on an `action` field; `tools.AllDefs` is the single registration list.
3. **Async job pooling behind a handler wrapper**: `pooling.Wrap(name, reg, inner)` runs the inner handler in a detached job and returns a reversible `pool_id`; `pooling.Registry` owns `Register/Complete/Cancel/LongPoll` with TTL+grace reaping and a live config toggle — the double-invocation hazard (a wrapped poll re-spawning a job) is explicitly guarded.
4. **Layered codegraph sessions**: `internal/tools/codegraph.go:discoverGraphRoots` finds the workspace root plus nested sub-graph DBs; `isolate` selects the graph layer, `sessionStale` triggers background re-index across root+sub-graphs in parallel.
5. **tree-sitter plugins + prepared-statement storage**: `LanguagePlugin` uniform interface over 10 grammar plugins feeding shared `ExtractQueryMatches` (GDScript walks its own scope-aware AST instead, see `languages_gdscript.go`); `storage.go` pre-compiles all SQL statements once and persists nodes/edges/relations/FTS5 into modernc SQLite. `Index()` parses manifests *before* Phase 3 so manifest-declared symbols (npm/go/cargo deps, Godot autoload singletons) are available as edge targets in the same run.
6. **Command-output token optimization**: `tokenoptimizer.OptimizeOutput` picks command-specific compactors (git status/diff/log, ls, grep, cat, test output), applies `ApplyBlacklist` and `ApplyTokenProfiles`, and `redirectToFile` spills huge output to disk instead of the context.
7. **Gatekeeper-guarded execution path**: `shell`/`run` handlers first pass through `gatekeeper.ValidatePathSafety` + `ValidateCommandPayload`; interactive operations use `RequestUserConfirmation` → `AcceptConfirmation`/`RejectConfirmation` round-trip.
8. **Terminal REPL reuses the MCP tool path**: `commander.ExecuteTool(name, args)` builds a `MakeFakeRequest` and calls the identical handlers the HTTP server would, so CLI state matches server state.
9. **The bridge queues, and tab ids lift the queue**: the bridge used to be a single-resource device (every action targeted the *active* tab), so `bridge.Gate` (gate.go) admits one operation at a time in strict arrival order and `WithTurn` makes a multi-step flow atomic. The TabRegistry changed the ceiling: `navigate` now reports the id of the tab it opened, frame actions echo the tab they really ran on, and a stale id is a hard `tab_not_found`, so a flow that carries its own id is independent of every other flow. `CallBridge` routes accordingly (address.go): a background navigation and any call addressed by registry id are queued **on that tab** (different tabs run in parallel, two callers on one tab still serialize), while active-tab calls keep the global turn and focus-bound actions (cursor/keyboard, `switch_tab`, `screenshot`) take it too. `fetch`/`search`/`browser read` are tab flows (tools/tabflow.go): own background tab, id on every step, tab closed unless `keep_tab`. Knobs: `bridge.maxConcurrent` (1), `bridge.queueTimeoutMs` (120000 -> `ErrBridgeBusy` naming the holder), `bridge.queueAgentActions` (chat/brainstorm exempt by default), `bridge.tabParallel` (true; false restores strict one-by-one for every call).
10. **Two-tier config with a project overlay**: config.json in the zen-mcp folder is the machine-wide tier; `<workspace>/.zenmcp/config.json` is a per-project overlay deep-merged on top of it — any nested key, siblings inherited, a nested explicit `null` resetting that value (a top-level `null` is ignored). `mcpcfg.For(workspace)` returns the merged result, cached per workspace and invalidated by the tier's content hash, config.json's stamp or a reload generation, so no per-project fsnotify watcher is needed. A tool that wants project scoping takes the `workspace` string it is already handed and reads `mcpcfg.For(workspace)` instead of `mcpcfg.Get()` — see `internal/tools/youtube.go`. Because a cached per-workspace `mcpserver` outlives the config it was built from, `RouteDeps.RefreshWorkspace` re-applies that workspace's tool states on every cache hit (`main.go workspaceRegistries`).

## Read Triggers

| If you need to… | Open these files |
|---|---|
| Add a new MCP tool | internal/tools/types.go (AllDefs + jsonSchema), a new defX/HandleX file, internal/server/tools.go (RegisterAllTools) |
| Change tool output wrapping/telemetry | internal/toolresponse/response.go (WrapSuccess/WrapError, SetTimeoutObserver, orphan flag) |
| Add or change a codegraph query action | internal/tools/codegraph.go (action* handlers), internal/codegraph/engine.go + storage.go (query impl) |
| Support a new language / file type in codegraph | internal/codegraph/languages_<lang>.go (plugin), parser.go (extension → plugin map), scanner.go (`isSupported`/`detectLanguage`/`isTest`/`fileSizeLimit`), server/livegraph.go (graph colour), tools/watcher.go (formatter); Godot extras: godotproject.go + engine.go `parseManifests` list |
| Tune shell output compaction | internal/shell/tokenoptimizer/tokenoptimizer.go, internal/tools/shell.go (tokenOptConfig / toBlacklist) |
| Override a config key for one project | `<workspace>/.zenmcp/config.json` (any nested key, deep-merged over config.json), internal/mcpcfg/workspace.go (`For`/`LoadFor`), internal/toolstate/toolstate.go, internal/tools/youtube.go (`newYoutubeService`) |
| Change pooling behavior (async jobs) | internal/pooling/registry.go + wrap.go, internal/server/tools.go (wrapIfPooled), internal/tools/pool.go, internal/mcpcfg config `pooling` block |
| Add/modify an HTTP route or workspace detection | internal/server/routes.go (SetupRoutes, detectWorkspace, autoDetectWorkspace), main.go (runHTTPServers) |
| Change project-memory brain schema | internal/projectmemory/timeline.go (MigrateToV3, AppendEvent), ftsindex.go (IndexActiveMemory) |
| Adjust safety/allow-list policy | internal/gatekeeper/gatekeeper.go (ValidatePathSafety, ValidateCommandPayload), internal/tools/shell.go |
| Adjust per-workspace config or workspace detection | internal/server/routes.go (detectWorkspace order: initialize → query → header → shared store; RouteDeps.RefreshWorkspace), internal/mcpcfg/workspace.go, main.go (newWorkspaceServer, workspaceRegistries) |
| Change when the codegraph index is refreshed | internal/tools/workspace.go (`autoIndexCodegraph`: index on `workspace`, guarded by `workspace_auto_index`, by system roots and by project containers), internal/tools/watcher.go (the opt-in fsnotify re-index loop, `codegraph_watcher`), internal/tools/codegraph.go (`actionIndex`, `discoverGraphRoots`) |
| Change how an app is launched and screenshotted (vision loop) | internal/tools/capture.go (actions, parseCaptureRequest, the zen-cap body), internal/tools/args.go (string-vs-number arguments), zen-cap `api.go`/`api_launch.go` (launch, window candidates, paint wait), zen-cap `pkg/virtualdisplay` (managed Xvfb) |
| Fetch only part of a long skill | internal/tools/skills.go (`filter_sections`, `action=outline`), internal/skills/sections.go (ParseSections / FilterSections / SectionOutline), internal/terminal/handlers/skills.go (`sg <id> [sections…]`, `so <id>`) |
| Edit prompt templates or CLI-mode rewriting | internal/prompts/loader.go, registration.go, resolver.go, climode.go (TransformMCPToCLI) |
| Add a terminal CLI command | internal/terminal/commander.go (Register/dispatch), new file under internal/terminal/handlers/ with `init()` |
| Touch the Firefox bridge protocol | internal/bridge/bridge.go (CallBridge), internal/tools/browser.go, internal/tools/chat.go, mcpcfg config `firefoxBridge` |
| Change bridge call serialization / concurrency | internal/bridge/gate.go (Gate, WithTurn, ErrBridgeBusy), mcpcfg config `bridge` block, internal/tools/bridge_race_test.go |
| Change tab addressing, provenance checks or tab cleanup | internal/bridge/address.go, internal/tools/tabflow.go, JS/bridge/tab_manager.mjs + server.mjs (provenance echo), internal/tools/tabflow_test.go |

## Dependencies

### MCP transport
| Package / Module | Role | Version |
|---|---|---|
| github.com/mark3labs/mcp-go | mcpserver, StreamableHTTPServer, mcp request/result types | v0.48.0 |

### Codegraph / parsing
| Package / Module | Role | Version |
|---|---|---|
| github.com/tree-sitter/go-tree-sitter | tree-sitter runtime binding | v0.25.0 |
| tree-sitter-grammars/tree-sitter-lua + 8 tree-sitter-* grammar packages | per-language grammars (C, C++, Go, Java, Lua, Python, Ruby, Rust, TS) | v0.23.x–v0.25.0 |
| github.com/prestonknopp/tree-sitter-gdscript | GDScript grammar (Godot 4) for the `.gd` plugin | v1.9.1-0.20251212183927-89e66b6bdc00 |
| github.com/sabhiram/go-gitignore | gitignore semantics for scanner exclusions | indirect |

### Storage & util
| Package / Module | Role | Version |
|---|---|---|
| modernc.org/sqlite | pure-Go SQLite driver (FTS5, codegraph + memory + telemetry DBs) | v1.34.5 |
| github.com/fsnotify/fsnotify | config-watch reload | v1.10.1 |
| gopkg.in/yaml.v3 | prompt/skill frontmatter + YAML loading | v3.0.1 |
| golang.org/x/sys | unix termios/raw terminal + process-group control | v0.30.0 |
| github.com/dustin/go-humanize | size/rate formatting (indirect) | indirect |

## Build & Run

| Command | Purpose |
|---|---|
| `go build .` | Build the zen-mcp server binary from main.go |
| `go test ./...` | Run full unit + e2e test suite |
| `go vet ./...` | Static analysis |
| `go run .` | Server run with env vars for config path / ports (see mcpcfg/paths.go) |
