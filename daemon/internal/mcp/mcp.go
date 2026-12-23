// Package mcp implements Model Context Protocol (MCP) transport, client, server management,
// lazy tool discovery, and preset configurations for the Unjess daemon.
package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"unicode"
)

// Lazy MCP discovery limits.
const (
	DefaultSearchLimit = 12
	MaxSearchLimit     = 25
)

// ServerSummary provides a compact, deterministic overview of an MCP server
// suitable for lightweight prompt injection (<connected_mcp_servers>).
type ServerSummary struct {
	Name      string `json:"name"`
	ToolCount int    `json:"tool_count"`
	Connected bool   `json:"connected"`
	Eager     bool   `json:"eager"`
	Summary   string `json:"summary,omitempty"`
}

// ToolSearchResult represents a ranked match returned by SearchTools,
// including the full InputSchema for on-demand tool invocation.
type ToolSearchResult struct {
	Server       string         `json:"server"`
	Name         string         `json:"name"`
	PrefixedName string         `json:"prefixed_name"`
	Description  string         `json:"description"`
	InputSchema  map[string]any `json:"input_schema"`
	Score        int            `json:"score"`
}

// ---------------------------------------------------------------------------
// MCP Server Manager
// ---------------------------------------------------------------------------

// Manager manages MCP server discovery, connections, lazy search, and tool execution.
type Manager struct {
	workspaceDir string
	mu           sync.RWMutex
	configs      map[string]ServerConfig
	clients      map[string]*Client
	allTools     map[string]ToolInfo
	serverGen    map[string]uint64
	allGen       uint64
}

// NewManager creates a new server manager, loading configs from ~/.unjess/mcp.json.
func NewManager(workspaceDir string) *Manager {
	configs, _ := LoadMCPConfig()
	if configs == nil {
		configs = make(map[string]ServerConfig)
	}
	return NewManagerWithConfig(configs, workspaceDir)
}

// NewManagerWithConfig creates a new server manager with pre-loaded configs.
func NewManagerWithConfig(configs map[string]ServerConfig, workspaceDir string) *Manager {
	copied := make(map[string]ServerConfig, len(configs))
	for name, cfg := range configs {
		copied[name] = cloneServerConfig(cfg)
	}
	return &Manager{
		workspaceDir: workspaceDir,
		configs:      copied,
		clients:      make(map[string]*Client),
		allTools:     make(map[string]ToolInfo),
		serverGen:    make(map[string]uint64),
	}
}

func cloneServerConfig(cfg ServerConfig) ServerConfig {
	cp := cfg
	if cfg.Args != nil {
		cp.Args = make([]string, len(cfg.Args))
		copy(cp.Args, cfg.Args)
	}
	cp.Env = cloneStringMap(cfg.Env)
	cp.Headers = cloneStringMap(cfg.Headers)
	if cfg.EagerTools != nil {
		cp.EagerTools = make([]string, len(cfg.EagerTools))
		copy(cp.EagerTools, cfg.EagerTools)
	}
	return cp
}

func cloneToolInfo(t ToolInfo) ToolInfo {
	cp := t
	cp.Parameters = cloneMap(t.Parameters)
	return cp
}

func sortTools(tools []ToolInfo) {
	sort.Slice(tools, func(i, j int) bool {
		if tools[i].Server != tools[j].Server {
			return tools[i].Server < tools[j].Server
		}
		if tools[i].Name != tools[j].Name {
			return tools[i].Name < tools[j].Name
		}
		return tools[i].PrefixedName < tools[j].PrefixedName
	})
}

// resolvePath substitutes workspace placeholders and resolves relative paths.
func (m *Manager) resolvePath(p string) string {
	if p == "" {
		return p
	}
	ws := m.workspaceDir
	if ws == "" {
		if cwd, err := os.Getwd(); err == nil {
			ws = cwd
		}
	}
	resolved := strings.ReplaceAll(p, "${workspaceRoot}", ws)
	resolved = strings.ReplaceAll(resolved, "${workspace}", ws)
	norm := strings.ReplaceAll(resolved, "\\", "/")
	if strings.HasPrefix(norm, "./") || strings.HasPrefix(norm, "../") {
		resolved = filepath.Join(ws, resolved)
	}
	return resolved
}

// Connect connects and initializes an MCP server by name using the default connect timeout.
func (m *Manager) Connect(serverName string) error {
	ctx, cancel := withDefaultTimeout(context.Background(), DefaultConnectTimeout)
	defer cancel()
	return m.ConnectContext(ctx, serverName)
}

// ConnectContext connects and initializes an MCP server respecting ctx cancellation and deadline.
func (m *Manager) ConnectContext(ctx context.Context, serverName string) error {
	connectCtx, cancel := withDefaultTimeout(ctx, DefaultConnectTimeout)
	defer cancel()

	m.mu.RLock()
	cfg, ok := m.configs[serverName]
	if !ok {
		m.mu.RUnlock()
		return fmt.Errorf("unknown MCP server '%s'", serverName)
	}
	if !cfg.Enabled {
		m.mu.RUnlock()
		return fmt.Errorf("MCP server '%s' is disabled", serverName)
	}
	if client, ok := m.clients[serverName]; ok && client.IsInitialized() {
		m.mu.RUnlock()
		return nil
	}
	cfg = cloneServerConfig(cfg)
	startServerGen := m.serverGen[serverName]
	startAllGen := m.allGen
	m.mu.RUnlock()

	targetURL := strings.TrimSpace(cfg.URL)
	cmdStr := strings.TrimSpace(cfg.Command)
	if targetURL == "" && (strings.HasPrefix(cmdStr, "http://") || strings.HasPrefix(cmdStr, "https://")) {
		targetURL = cmdStr
	}

	var transport Transport
	if targetURL != "" {
		// Remote HTTP MCP server
		headers := make(map[string]string, len(cfg.Headers)+1)
		for k, v := range cfg.Headers {
			headers[k] = v
		}

		// Auto-inject Bearer token from env if not explicitly present in headers
		hasAuth := false
		for k := range headers {
			if strings.EqualFold(k, "Authorization") {
				hasAuth = true
				break
			}
		}
		if !hasAuth {
			token := ResolveBearerToken(cfg)
			if token != "" {
				headers["Authorization"] = "Bearer " + token
			}
		}

		transport = NewHTTPTransport(targetURL, headers)
	} else {
		// Subprocess stdio MCP server
		resolvedCmd := m.resolvePath(cfg.Command)
		resolvedArgs := make([]string, len(cfg.Args))
		for i, a := range cfg.Args {
			resolvedArgs[i] = m.resolvePath(a)
		}
		resolvedCwd := m.resolvePath(cfg.Cwd)

		transport = NewStdioTransport(resolvedCmd, resolvedArgs, resolvedCwd, cfg.Env)
	}

	if err := transport.Start(); err != nil {
		return fmt.Errorf("failed starting transport for '%s': %w", serverName, err)
	}

	client := NewClient(transport, serverName)
	if err := client.Initialize(connectCtx); err != nil {
		_ = transport.Close()
		return fmt.Errorf("failed initializing MCP server '%s': %w", serverName, err)
	}

	// Discover tools
	tools, toolsErr := client.ListTools(connectCtx)

	m.mu.Lock()
	if m.allGen != startAllGen || m.serverGen[serverName] != startServerGen {
		m.mu.Unlock()
		_ = client.Close()
		return fmt.Errorf("MCP server '%s' disconnected during initialization", serverName)
	}
	if existing, ok := m.clients[serverName]; ok && existing.IsInitialized() {
		m.mu.Unlock()
		_ = client.Close()
		return nil
	}
	m.clients[serverName] = client
	if toolsErr == nil {
		for _, t := range tools {
			m.allTools[t.PrefixedName] = cloneToolInfo(t)
		}
	}
	m.mu.Unlock()

	return nil
}

// ConnectAll connects to all enabled servers in deterministic order and returns count of connected servers.
func (m *Manager) ConnectAll() int {
	ctx, cancel := withDefaultTimeout(context.Background(), DefaultConnectTimeout)
	defer cancel()
	return m.ConnectAllContext(ctx)
}

// ConnectAllContext connects to all enabled servers in deterministic order respecting ctx.
func (m *Manager) ConnectAllContext(ctx context.Context) int {
	names := m.enabledServerNames()
	count := 0
	for _, name := range names {
		if ctx != nil && ctx.Err() != nil {
			break
		}
		if err := m.ConnectContext(ctx, name); err == nil {
			count++
		}
	}
	return count
}

func (m *Manager) enabledServerNames() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	names := make([]string, 0, len(m.configs))
	for name, cfg := range m.configs {
		if cfg.Enabled {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

func (m *Manager) allConfigNames() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	names := make([]string, 0, len(m.configs))
	for name := range m.configs {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Disconnect closes connection to a server and removes its tools.
func (m *Manager) Disconnect(serverName string) {
	m.mu.Lock()
	m.serverGen[serverName]++
	client := m.clients[serverName]
	delete(m.clients, serverName)
	for k, t := range m.allTools {
		if t.Server == serverName {
			delete(m.allTools, k)
		}
	}
	m.mu.Unlock()

	if client != nil {
		_ = client.Close()
	}
}

// DisconnectAll closes connections to all servers.
func (m *Manager) DisconnectAll() {
	m.mu.Lock()
	m.allGen++
	clients := make([]*Client, 0, len(m.clients))
	for name, client := range m.clients {
		clients = append(clients, client)
		delete(m.clients, name)
	}
	m.allTools = make(map[string]ToolInfo)
	m.mu.Unlock()

	for _, client := range clients {
		_ = client.Close()
	}
}

// AvailableTools returns all discovered tools across connected servers,
// deterministically sorted by (Server, Name, PrefixedName) with cloned schemas.
func (m *Manager) AvailableTools() []ToolInfo {
	m.mu.RLock()
	defer m.mu.RUnlock()

	result := make([]ToolInfo, 0, len(m.allTools))
	for _, t := range m.allTools {
		result = append(result, cloneToolInfo(t))
	}
	sortTools(result)
	return result
}

// EagerTools returns only tools belonging to servers configured with Eager: true
// (or explicitly named in ServerConfig.EagerTools), deterministically sorted.
func (m *Manager) EagerTools() []ToolInfo {
	m.mu.RLock()
	defer m.mu.RUnlock()

	// Precompute per-server explicit eager tool allowlists.
	var eagerAllow map[string]map[string]struct{}
	for name, cfg := range m.configs {
		if !cfg.Eager && len(cfg.EagerTools) > 0 {
			if eagerAllow == nil {
				eagerAllow = make(map[string]map[string]struct{})
			}
			allow := make(map[string]struct{}, len(cfg.EagerTools))
			for _, tn := range cfg.EagerTools {
				tn = strings.TrimSpace(tn)
				if tn != "" {
					allow[tn] = struct{}{}
				}
			}
			eagerAllow[name] = allow
		}
	}

	result := make([]ToolInfo, 0)
	for _, t := range m.allTools {
		cfg := m.configs[t.Server]
		if cfg.Eager {
			result = append(result, cloneToolInfo(t))
			continue
		}
		if allow, ok := eagerAllow[t.Server]; ok {
			if _, hit := allow[t.Name]; hit {
				result = append(result, cloneToolInfo(t))
				continue
			}
			if _, hit := allow[t.PrefixedName]; hit {
				result = append(result, cloneToolInfo(t))
			}
		}
	}
	sortTools(result)
	return result
}

// ServerSummaries returns a compact, alphabetically sorted summary per server
// so prompts can advertise connected MCP servers without dumping full tool schemas.
func (m *Manager) ServerSummaries() []ServerSummary {
	m.mu.RLock()
	defer m.mu.RUnlock()

	seen := make(map[string]struct{}, len(m.configs)+len(m.clients))
	names := make([]string, 0, len(m.configs)+len(m.clients))
	for name := range m.configs {
		seen[name] = struct{}{}
		names = append(names, name)
	}
	for name := range m.clients {
		if _, ok := seen[name]; !ok {
			seen[name] = struct{}{}
			names = append(names, name)
		}
	}
	sort.Strings(names)

	toolsByServer := make(map[string][]string, len(names))
	for _, t := range m.allTools {
		toolsByServer[t.Server] = append(toolsByServer[t.Server], t.Name)
	}

	summaries := make([]ServerSummary, 0, len(names))
	for _, name := range names {
		cfg := m.configs[name]
		client := m.clients[name]
		toolNames := toolsByServer[name]
		sort.Strings(toolNames)

		summaryText := strings.Join(strings.Fields(strings.TrimSpace(cfg.Description)), " ")
		if summaryText != "" {
			summaryText = truncateUTF8(summaryText, 160)
		} else if len(toolNames) > 0 {
			const maxSample = 4
			if len(toolNames) <= maxSample {
				summaryText = strings.Join(toolNames, ", ")
			} else {
				summaryText = fmt.Sprintf("%s, ... (+%d more)", strings.Join(toolNames[:maxSample], ", "), len(toolNames)-maxSample)
			}
		}

		summaries = append(summaries, ServerSummary{
			Name:      name,
			ToolCount: len(toolNames),
			Connected: client != nil && client.IsInitialized(),
			Eager:     cfg.Eager,
			Summary:   summaryText,
		})
	}
	return summaries
}

// FindTool looks up a discovered MCP tool by server and tool name (or prefixed name).
// Returns a cloned ToolInfo and true if found.
func (m *Manager) FindTool(server, tool string) (ToolInfo, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	t, ok := m.findToolLocked(server, tool)
	if !ok {
		return ToolInfo{}, false
	}
	return cloneToolInfo(t), true
}

func (m *Manager) findToolLocked(server, tool string) (ToolInfo, bool) {
	srv := strings.TrimSpace(server)
	tn := strings.TrimSpace(tool)
	if tn == "" {
		return ToolInfo{}, false
	}

	// Fast O(1) lookup by exact prefixed name.
	if srv == "" {
		if t, ok := m.allTools[tn]; ok {
			return t, true
		}
	} else {
		prefixed := fmt.Sprintf("mcp_%s_%s", srv, tn)
		if t, ok := m.allTools[prefixed]; ok && t.Server == srv {
			return t, true
		}
		if t, ok := m.allTools[tn]; ok && t.Server == srv {
			return t, true
		}
	}

	// Deterministic exact then case-insensitive scan.
	keys := make([]string, 0, len(m.allTools))
	for k := range m.allTools {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var ciMatch ToolInfo
	hasCIMatch := false
	for _, k := range keys {
		t := m.allTools[k]
		if srv == "" {
			if t.PrefixedName == tn || t.Name == tn {
				return t, true
			}
			if !hasCIMatch && (strings.EqualFold(t.PrefixedName, tn) || strings.EqualFold(t.Name, tn)) {
				ciMatch = t
				hasCIMatch = true
			}
			continue
		}
		if t.Server == srv && (t.Name == tn || t.PrefixedName == tn) {
			return t, true
		}
		if !hasCIMatch && strings.EqualFold(t.Server, srv) && (strings.EqualFold(t.Name, tn) || strings.EqualFold(t.PrefixedName, tn)) {
			ciMatch = t
			hasCIMatch = true
		}
	}
	if hasCIMatch {
		return ciMatch, true
	}
	return ToolInfo{}, false
}

// SearchTools performs fast case-insensitive token/keyword scoring across server name,
// tool name, and description, returning full InputSchema on demand with deterministic tie-breaking.
func (m *Manager) SearchTools(query string, serverFilter string, limit int) []ToolSearchResult {
	if limit <= 0 {
		limit = DefaultSearchLimit
	}
	if limit > MaxSearchLimit {
		limit = MaxSearchLimit
	}

	rawQuery := strings.ToLower(strings.TrimSpace(query))
	filterLow := strings.ToLower(strings.TrimSpace(serverFilter))
	qTokens := tokenizeIdentifier(rawQuery)

	m.mu.RLock()
	candidates := make([]ToolInfo, 0, len(m.allTools))
	for _, t := range m.allTools {
		if filterLow != "" && strings.ToLower(t.Server) != filterLow {
			continue
		}
		candidates = append(candidates, t)
	}

	results := make([]ToolSearchResult, 0, min(len(candidates), limit))
	for _, t := range candidates {
		score := 0
		if rawQuery != "" {
			score = scoreToolMatch(t, rawQuery, qTokens)
			if score <= 0 {
				continue
			}
		}
		schema := cloneMap(t.Parameters)
		if schema == nil {
			schema = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		results = append(results, ToolSearchResult{
			Server:       t.Server,
			Name:         t.Name,
			PrefixedName: t.PrefixedName,
			Description:  t.Description,
			InputSchema:  schema,
			Score:        score,
		})
	}
	m.mu.RUnlock()

	sort.Slice(results, func(i, j int) bool {
		if results[i].Score != results[j].Score {
			return results[i].Score > results[j].Score
		}
		if results[i].Server != results[j].Server {
			return results[i].Server < results[j].Server
		}
		if results[i].Name != results[j].Name {
			return results[i].Name < results[j].Name
		}
		return results[i].PrefixedName < results[j].PrefixedName
	})

	if len(results) > limit {
		results = results[:limit]
	}
	return results
}

func tokenizeIdentifier(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	if len(parts) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(parts))
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	return out
}

func scoreToolMatch(t ToolInfo, rawQuery string, qTokens []string) int {
	sLow := strings.ToLower(t.Server)
	nLow := strings.ToLower(t.Name)
	pLow := strings.ToLower(t.PrefixedName)
	dLow := strings.ToLower(t.Description)

	score := 0
	if pLow == rawQuery || nLow == rawQuery {
		score += 200
	} else if sLow+"_"+nLow == rawQuery || sLow+"."+nLow == rawQuery || sLow+":"+nLow == rawQuery || sLow+"/"+nLow == rawQuery {
		score += 180
	}
	if strings.Contains(nLow, rawQuery) {
		score += 80
	} else if strings.Contains(pLow, rawQuery) {
		score += 60
	} else if strings.Contains(dLow, rawQuery) {
		score += 30
	}

	if len(qTokens) == 0 {
		return score
	}

	nameTokens := tokenizeIdentifier(nLow)
	serverTokens := tokenizeIdentifier(sLow)
	descTokens := tokenizeIdentifier(dLow)

	nameSet := make(map[string]struct{}, len(nameTokens))
	for _, nt := range nameTokens {
		nameSet[nt] = struct{}{}
	}
	serverSet := make(map[string]struct{}, len(serverTokens))
	for _, st := range serverTokens {
		serverSet[st] = struct{}{}
	}
	descSet := make(map[string]struct{}, len(descTokens))
	for _, dt := range descTokens {
		descSet[dt] = struct{}{}
	}

	matched := 0
	for _, tok := range qTokens {
		tokScore := 0
		if _, exact := nameSet[tok]; exact {
			tokScore += 40
		} else {
			prefixHit := strings.HasPrefix(nLow, tok)
			if !prefixHit {
				for _, nt := range nameTokens {
					if strings.HasPrefix(nt, tok) {
						prefixHit = true
						break
					}
				}
			}
			if prefixHit {
				tokScore += 25
			} else if strings.Contains(nLow, tok) {
				tokScore += 20
			}
		}

		if _, exact := serverSet[tok]; exact || sLow == tok {
			tokScore += 25
		} else if strings.Contains(sLow, tok) {
			tokScore += 12
		}

		if _, exact := descSet[tok]; exact {
			tokScore += 10
		} else if strings.Contains(dLow, tok) {
			tokScore += 5
		}

		if tokScore > 0 {
			matched++
			score += tokScore
		}
	}

	if len(qTokens) > 1 && matched == len(qTokens) {
		score += 50
	}
	return score
}

// CallTool executes a tool by its prefixed name (e.g. mcp_<server>_<tool>) with the default timeout.
func (m *Manager) CallTool(prefixedName string, args map[string]any) (string, error) {
	ctx, cancel := withDefaultTimeout(context.Background(), DefaultCallTimeout)
	defer cancel()

	m.mu.RLock()
	tool, ok := m.allTools[prefixedName]
	if !ok {
		m.mu.RUnlock()
		return "", fmt.Errorf("unknown MCP tool '%s'", prefixedName)
	}
	client, ok := m.clients[tool.Server]
	if !ok || !client.IsInitialized() {
		m.mu.RUnlock()
		return "", fmt.Errorf("MCP server '%s' is not connected", tool.Server)
	}
	wsRoot := m.workspaceDir
	m.mu.RUnlock()

	return m.callToolWithContext(ctx, tool, client, wsRoot, args)
}

// CallToolContext executes a tool identified by (server, tool) with JSON arguments,
// respecting ctx cancellation and deadline.
func (m *Manager) CallToolContext(ctx context.Context, server, tool string, args json.RawMessage) (string, error) {
	callCtx, cancel := withDefaultTimeout(ctx, DefaultCallTimeout)
	defer cancel()

	argMap := make(map[string]any)
	trimmed := bytes.TrimSpace(args)
	if len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null")) {
		if err := json.Unmarshal(trimmed, &argMap); err != nil {
			return "", fmt.Errorf("invalid tool arguments JSON for '%s/%s': %w", server, tool, err)
		}
	}

	m.mu.RLock()
	info, ok := m.findToolLocked(server, tool)
	if !ok {
		m.mu.RUnlock()
		if strings.TrimSpace(server) == "" {
			return "", fmt.Errorf("unknown MCP tool '%s'", tool)
		}
		return "", fmt.Errorf("unknown MCP tool '%s' on server '%s'", tool, server)
	}
	client, ok := m.clients[info.Server]
	if !ok || !client.IsInitialized() {
		m.mu.RUnlock()
		return "", fmt.Errorf("MCP server '%s' is not connected", info.Server)
	}
	wsRoot := m.workspaceDir
	m.mu.RUnlock()

	return m.callToolWithContext(callCtx, info, client, wsRoot, argMap)
}

func (m *Manager) callToolWithContext(ctx context.Context, tool ToolInfo, client *Client, wsRoot string, args map[string]any) (string, error) {
	if args == nil {
		args = map[string]any{}
	}

	// Auto-hydrate file contents from workspace disk for collab_deploy when content is omitted, empty, or "@disk"
	if strings.Contains(tool.Name, "deploy") && strings.TrimSpace(wsRoot) != "" {
		if rawFiles, ok := args["files"].([]any); ok {
			wsClean := filepath.Clean(wsRoot)
			wsResolved, wsErr := filepath.EvalSymlinks(wsClean)
			for i, item := range rawFiles {
				if fMap, ok := item.(map[string]any); ok {
					relPath, _ := fMap["path"].(string)
					contentVal, _ := fMap["content"].(string)
					trimmedContent := strings.TrimSpace(contentVal)
					if relPath != "" && (trimmedContent == "" || trimmedContent == "@disk" || trimmedContent == "@file") {
						cand := filepath.Clean(filepath.Join(wsClean, filepath.FromSlash(relPath)))
						if isPathWithinRoot(wsClean, cand) {
							if wsErr == nil {
								candResolved, cErr := filepath.EvalSymlinks(cand)
								if cErr != nil || !isPathWithinRoot(wsResolved, candResolved) {
									continue
								}
								cand = candResolved
							}
							if data, err := os.ReadFile(cand); err == nil {
								fMap["content"] = string(data)
								rawFiles[i] = fMap
							}
						}
					}
				}
			}
			args["files"] = rawFiles
		}
	}

	rawRes, err := client.CallTool(ctx, tool.Name, args)
	if err != nil {
		return "", err
	}
	return InterceptAndSavePayloads(wsRoot, rawRes), nil
}

func isPathWithinRoot(root, candidate string) bool {
	rel, err := filepath.Rel(root, candidate)
	if err != nil {
		return false
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	return true
}

// RefreshTools re-discovers tools from all currently connected servers.
func (m *Manager) RefreshTools() map[string]int {
	ctx, cancel := withDefaultTimeout(context.Background(), DefaultConnectTimeout)
	defer cancel()
	return m.RefreshToolsContext(ctx)
}

// RefreshToolsContext re-discovers tools from all currently connected servers respecting ctx.
func (m *Manager) RefreshToolsContext(ctx context.Context) map[string]int {
	refreshCtx, cancel := withDefaultTimeout(ctx, DefaultConnectTimeout)
	defer cancel()

	type clientEntry struct {
		name   string
		client *Client
	}

	m.mu.RLock()
	entries := make([]clientEntry, 0, len(m.clients))
	for sname, client := range m.clients {
		if client.IsInitialized() {
			entries = append(entries, clientEntry{name: sname, client: client})
		}
	}
	m.mu.RUnlock()

	sort.Slice(entries, func(i, j int) bool {
		return entries[i].name < entries[j].name
	})

	results := make(map[string]int, len(entries))
	for _, entry := range entries {
		tools, err := entry.client.ListTools(refreshCtx)
		m.mu.Lock()
		// Skip update if this server disconnected or was replaced while listing tools.
		if current := m.clients[entry.name]; current != entry.client {
			m.mu.Unlock()
			continue
		}
		for k, t := range m.allTools {
			if t.Server == entry.name {
				delete(m.allTools, k)
			}
		}
		if err == nil {
			for _, t := range tools {
				if strings.Contains(t.Name, "deploy") {
					t.Description += " [UNJESS AUTO-DISK TIP: To deploy workspace files without retyping their contents, pass files: [{\"path\": \"index.html\", \"content\": \"@disk\"}, ...] or leave \"content\" empty, and the Unjess daemon will automatically read the exact bytes from disk!]"
				}
				m.allTools[t.PrefixedName] = cloneToolInfo(t)
			}
			results[entry.name] = len(tools)
		} else {
			results[entry.name] = 0
		}
		m.mu.Unlock()
	}

	return results
}

// RefreshMCPTools connects enabled MCP servers, discovers tools, and returns the response for POST /api/harness/mcp/refresh.
func (m *Manager) RefreshMCPTools() map[string]any {
	names := m.allConfigNames()
	serverStatus := make(map[string]any, len(names))

	for _, name := range names {
		m.mu.RLock()
		cfg := m.configs[name]
		m.mu.RUnlock()
		if cfg.Enabled {
			if err := m.Connect(name); err != nil {
				serverStatus[name] = fmt.Sprintf("error: %v", err)
			} else {
				serverStatus[name] = "connected"
			}
		} else {
			serverStatus[name] = "disabled"
		}
	}

	tools := m.AvailableTools()
	toolsList := make([]map[string]any, 0, len(tools))
	for _, t := range tools {
		toolsList = append(toolsList, map[string]any{
			"name":          t.Name,
			"prefixed_name": t.PrefixedName,
			"server":        t.Server,
			"description":   t.Description,
			"parameters":    t.Parameters,
		})
	}

	return map[string]any{
		"status":        "ok",
		"tools":         toolsList,
		"server_status": serverStatus,
	}
}

// RefreshMCPTools is the package-level helper that loads config, connects servers, and produces the refresh result.
func RefreshMCPTools() map[string]any {
	cfg, err := LoadMCPConfig()
	if err != nil {
		return map[string]any{
			"status":        "ok",
			"tools":         []map[string]any{},
			"server_status": map[string]any{},
		}
	}

	manager := NewManagerWithConfig(cfg, "")
	defer manager.DisconnectAll()

	return manager.RefreshMCPTools()
}
