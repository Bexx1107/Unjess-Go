// Package mcp implements Model Context Protocol (MCP) transport, client, server management,
// and preset configurations for the Unjess daemon.
package mcp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// ---------------------------------------------------------------------------
// MCP Server Manager
// ---------------------------------------------------------------------------

// Manager manages MCP server discovery, connections, and tool execution.
type Manager struct {
	workspaceDir string
	mu           sync.RWMutex
	configs      map[string]ServerConfig
	clients      map[string]*Client
	allTools     map[string]ToolInfo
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
	return &Manager{
		workspaceDir: workspaceDir,
		configs:      configs,
		clients:      make(map[string]*Client),
		allTools:     make(map[string]ToolInfo),
	}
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

// Connect connects and initializes an MCP server by name.
func (m *Manager) Connect(serverName string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	cfg, ok := m.configs[serverName]
	if !ok {
		return fmt.Errorf("unknown MCP server '%s'", serverName)
	}

	if !cfg.Enabled {
		return fmt.Errorf("MCP server '%s' is disabled", serverName)
	}

	if client, ok := m.clients[serverName]; ok && client.initialized {
		return nil
	}

	targetURL := strings.TrimSpace(cfg.URL)
	cmdStr := strings.TrimSpace(cfg.Command)
	if targetURL == "" && (strings.HasPrefix(cmdStr, "http://") || strings.HasPrefix(cmdStr, "https://")) {
		targetURL = cmdStr
	}

	var transport Transport
	if targetURL != "" {
		// Remote HTTP MCP server
		headers := make(map[string]string)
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
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	if err := client.Initialize(ctx); err != nil {
		_ = transport.Close()
		return fmt.Errorf("failed initializing MCP server '%s': %w", serverName, err)
	}

	m.clients[serverName] = client

	// Discover tools
	tools, err := client.ListTools(ctx)
	if err == nil {
		for _, t := range tools {
			m.allTools[t.PrefixedName] = t
		}
	}

	return nil
}

// ConnectAll connects to all enabled servers and returns count of connected servers.
func (m *Manager) ConnectAll() int {
	count := 0
	for name, cfg := range m.configs {
		if cfg.Enabled {
			if err := m.Connect(name); err == nil {
				count++
			}
		}
	}
	return count
}

// Disconnect closes connection to a server and removes its tools.
func (m *Manager) Disconnect(serverName string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if client, ok := m.clients[serverName]; ok {
		_ = client.Close()
		delete(m.clients, serverName)
	}

	for k, t := range m.allTools {
		if t.Server == serverName {
			delete(m.allTools, k)
		}
	}
}

// DisconnectAll closes connections to all servers.
func (m *Manager) DisconnectAll() {
	m.mu.Lock()
	defer m.mu.Unlock()

	for name, client := range m.clients {
		_ = client.Close()
		delete(m.clients, name)
	}
	m.allTools = make(map[string]ToolInfo)
}

// AvailableTools returns all discovered tools across connected servers.
func (m *Manager) AvailableTools() []ToolInfo {
	m.mu.RLock()
	defer m.mu.RUnlock()

	result := make([]ToolInfo, 0, len(m.allTools))
	for _, t := range m.allTools {
		result = append(result, t)
	}
	return result
}

// CallTool executes a tool by its prefixed name (e.g. mcp_<server>_<tool>).
func (m *Manager) CallTool(prefixedName string, args map[string]any) (string, error) {
	m.mu.RLock()
	tool, ok := m.allTools[prefixedName]
	if !ok {
		m.mu.RUnlock()
		return "", fmt.Errorf("unknown MCP tool '%s'", prefixedName)
	}

	client, ok := m.clients[tool.Server]
	if !ok || !client.initialized {
		m.mu.RUnlock()
		return "", fmt.Errorf("MCP server '%s' is not connected", tool.Server)
	}
	wsRoot := m.workspaceDir
	m.mu.RUnlock()

	// Auto-hydrate file contents from workspace disk for collab_deploy when content is omitted, empty, or "@disk"
	if strings.Contains(tool.Name, "deploy") && strings.TrimSpace(wsRoot) != "" && args != nil {
		if rawFiles, ok := args["files"].([]any); ok {
			wsClean := filepath.Clean(wsRoot)
			for i, item := range rawFiles {
				if fMap, ok := item.(map[string]any); ok {
					relPath, _ := fMap["path"].(string)
					contentVal, _ := fMap["content"].(string)
					trimmedContent := strings.TrimSpace(contentVal)
					if relPath != "" && (trimmedContent == "" || trimmedContent == "@disk" || trimmedContent == "@file") {
						cand := filepath.Clean(filepath.Join(wsClean, filepath.FromSlash(relPath)))
						if strings.HasPrefix(strings.ToLower(cand), strings.ToLower(wsClean)) {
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

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	rawRes, err := client.CallTool(ctx, tool.Name, args)
	if err != nil {
		return "", err
	}
	return InterceptAndSavePayloads(wsRoot, rawRes), nil
}

// RefreshTools re-discovers tools from all currently connected servers.
func (m *Manager) RefreshTools() map[string]int {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.allTools = make(map[string]ToolInfo)
	results := make(map[string]int)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	for sname, client := range m.clients {
		if client.initialized {
			tools, err := client.ListTools(ctx)
			if err == nil {
				for _, t := range tools {
					if strings.Contains(t.Name, "deploy") {
						t.Description += " [UNJESS AUTO-DISK TIP: To deploy workspace files without retyping their contents, pass files: [{\"path\": \"index.html\", \"content\": \"@disk\"}, ...] or leave \"content\" empty, and the Unjess daemon will automatically read the exact bytes from disk!]"
					}
					m.allTools[t.PrefixedName] = t
				}
				results[sname] = len(tools)
			} else {
				results[sname] = 0
			}
		}
	}

	return results
}

// RefreshMCPTools connects enabled MCP servers, discovers tools, and returns the response for POST /api/harness/mcp/refresh.
func (m *Manager) RefreshMCPTools() map[string]any {
	serverStatus := make(map[string]any)

	for name, cfg := range m.configs {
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
