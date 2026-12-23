package mcp

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// ---------------------------------------------------------------------------
// MCP Presets
// ---------------------------------------------------------------------------

// MCPPreset represents a 1-click built-in MCP server preset.
type MCPPreset struct {
	Name           string            `json:"name"`
	Title          string            `json:"title,omitempty"`
	URL            string            `json:"url,omitempty"`
	Command        string            `json:"command"`
	Args           []string          `json:"args"`
	Headers        map[string]string `json:"headers,omitempty"`
	Env            map[string]string `json:"env"`
	Description    string            `json:"description"`
	SiteURL        string            `json:"site_url,omitempty"`
	AuthRequired   bool              `json:"auth_required,omitempty"`
	AuthTokenField string            `json:"auth_token_field,omitempty"`
}

// MCPPresets intentionally starts empty so no third-party MCP servers are hardcoded.
var MCPPresets = []MCPPreset{}

// ---------------------------------------------------------------------------
// Server Configuration & Storage
// ---------------------------------------------------------------------------

// ServerConfig holds the configuration for a single MCP server.
type ServerConfig struct {
	Name        string            `json:"name,omitempty"`
	Command     string            `json:"command,omitempty"`
	Args        []string          `json:"args"`
	Cwd         string            `json:"cwd,omitempty"`
	Env         map[string]string `json:"env"`
	Eager       bool              `json:"eager,omitempty" yaml:"eager,omitempty"`
	EagerTools  []string          `json:"eager_tools,omitempty" yaml:"eager_tools,omitempty"`
	Enabled     bool              `json:"enabled"`
	URL         string            `json:"url,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
	Description string            `json:"description,omitempty"`
}

// UnmarshalJSON implements custom JSON unmarshaling to handle flexible args and defaults.
func (s *ServerConfig) UnmarshalJSON(data []byte) error {
	type Alias ServerConfig
	aux := struct {
		Alias
		RawArgs any `json:"args"`
	}{
		Alias: Alias{Enabled: true}, // default enabled to true
	}

	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}

	*s = ServerConfig(aux.Alias)
	if aux.RawArgs != nil {
		switch v := aux.RawArgs.(type) {
		case []any:
			s.Args = make([]string, 0, len(v))
			for _, item := range v {
				if str, ok := item.(string); ok {
					s.Args = append(s.Args, str)
				}
			}
		case []string:
			s.Args = v
		case string:
			s.Args = strings.Fields(v)
		}
	}
	if s.Args == nil {
		s.Args = []string{}
	}
	if s.Env == nil {
		s.Env = make(map[string]string)
	}
	if s.Headers == nil {
		s.Headers = make(map[string]string)
	}
	return nil
}

// DefaultMCPConfigPath returns the path to ~/.unjess/mcp.json.
func DefaultMCPConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".unjess", "mcp.json"), nil
}

// LoadMCPConfig reads and parses server configs from ~/.unjess/mcp.json.
func LoadMCPConfig() (map[string]ServerConfig, error) {
	cfgPath, err := DefaultMCPConfigPath()
	if err != nil {
		return nil, err
	}
	return LoadMCPConfigFromPath(cfgPath)
}

// LoadMCPConfigFromPath loads MCP configurations from a given JSON or YAML file path.
func LoadMCPConfigFromPath(cfgPath string) (map[string]ServerConfig, error) {
	result := make(map[string]ServerConfig)
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		if os.IsNotExist(err) {
			return result, nil
		}
		return nil, err
	}

	var raw map[string]any
	if strings.HasSuffix(cfgPath, ".yaml") || strings.HasSuffix(cfgPath, ".yml") {
		if err := yaml.Unmarshal(data, &raw); err != nil {
			return result, err
		}
	} else {
		if err := json.Unmarshal(data, &raw); err != nil {
			return result, err
		}
	}

	// Supports mcpServers, mcp_servers, servers, or root map
	var serversMap map[string]any
	if s, ok := raw["mcpServers"].(map[string]any); ok {
		serversMap = s
	} else if s, ok := raw["mcp_servers"].(map[string]any); ok {
		serversMap = s
	} else if s, ok := raw["servers"].(map[string]any); ok {
		serversMap = s
	} else {
		serversMap = raw
	}

	for name, val := range serversMap {
		sBytes, err := json.Marshal(val)
		if err != nil {
			continue
		}
		var cfg ServerConfig
		if err := json.Unmarshal(sBytes, &cfg); err == nil {
			cfg.Name = name
			if strings.HasPrefix(cfg.URL, "http") || strings.HasPrefix(cfg.Command, "http") {
				if cfg.Headers == nil {
					cfg.Headers = make(map[string]string)
				}
				authH := strings.TrimSpace(cfg.Headers["Authorization"])
				if authH == "" || authH == "Bearer <TOKEN>" {
					tok := ResolveBearerToken(cfg)
					if tok != "" {
						cfg.Headers["Authorization"] = "Bearer " + tok
					}
				}
			}
			result[name] = cfg
		}
	}

	return result, nil
}

// SaveMCPServer writes or updates an MCP server entry in ~/.unjess/mcp.json.
func SaveMCPServer(cfg ServerConfig) error {
	cfgPath, err := DefaultMCPConfigPath()
	if err != nil {
		return err
	}
	return SaveMCPServerToPath(cfgPath, cfg)
}

// SaveMCPServerToPath writes or updates an MCP server entry in the specified file path.
func SaveMCPServerToPath(cfgPath string, cfg ServerConfig) error {
	if cfg.Name == "" {
		return fmt.Errorf("server name is required")
	}

	if err := os.MkdirAll(filepath.Dir(cfgPath), 0755); err != nil {
		return err
	}

	servers, err := LoadMCPConfigFromPath(cfgPath)
	if err != nil {
		return fmt.Errorf("failed loading existing MCP config %s: %w", cfgPath, err)
	}

	// Normalize command/url
	if cfg.Command == "" && cfg.URL != "" {
		cfg.Command = cfg.URL
	}
	if cfg.Args == nil {
		cfg.Args = []string{}
	}
	if cfg.Env == nil {
		cfg.Env = map[string]string{}
	}
	if cfg.Headers == nil {
		cfg.Headers = map[string]string{}
	}
	if strings.HasPrefix(cfg.URL, "http") || strings.HasPrefix(cfg.Command, "http") {
		authH := strings.TrimSpace(cfg.Headers["Authorization"])
		if authH == "" || authH == "Bearer <TOKEN>" {
			tok := ResolveBearerToken(cfg)
			if tok != "" {
				cfg.Headers["Authorization"] = "Bearer " + tok
			}
		}
	}

	servers[cfg.Name] = cfg

	// Write root structure with mcpServers key
	root := map[string]any{
		"mcpServers": servers,
	}

	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return err
	}

	return atomicWriteFile(cfgPath, out, 0600)
}

// DeleteMCPServer removes a server from ~/.unjess/mcp.json.
func DeleteMCPServer(name string) error {
	cfgPath, err := DefaultMCPConfigPath()
	if err != nil {
		return err
	}
	return DeleteMCPServerFromPath(cfgPath, name)
}

// DeleteMCPServerFromPath removes a server from the specified file path.
func DeleteMCPServerFromPath(cfgPath string, name string) error {
	if name == "" {
		return fmt.Errorf("server name is required")
	}

	servers, err := LoadMCPConfigFromPath(cfgPath)
	if err != nil {
		return err
	}

	if _, ok := servers[name]; !ok {
		return nil
	}

	delete(servers, name)

	root := map[string]any{
		"mcpServers": servers,
	}

	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return err
	}

	return atomicWriteFile(cfgPath, out, 0600)
}

// atomicWriteFile writes data via a temporary file in the same directory and renames it atomically.
func atomicWriteFile(cfgPath string, data []byte, defaultPerm os.FileMode) error {
	dir := filepath.Dir(cfgPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}

	perm := defaultPerm
	if info, err := os.Stat(cfgPath); err == nil {
		perm = info.Mode().Perm()
	}

	tmp, err := os.CreateTemp(dir, ".mcp-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()

	cleanup := func() {
		_ = os.Remove(tmpPath)
	}

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpPath, cfgPath); err != nil {
		cleanup()
		return err
	}
	return nil
}

// ListMCPServers returns a deterministically sorted slice of all configured servers from ~/.unjess/mcp.json.
func ListMCPServers() ([]ServerConfig, error) {
	cfg, err := LoadMCPConfig()
	if err != nil {
		return nil, err
	}
	list := make([]ServerConfig, 0, len(cfg))
	for _, s := range cfg {
		list = append(list, s)
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].Name < list[j].Name
	})
	return list, nil
}

// ResolveBearerToken resolves a Bearer token for HTTP MCP endpoints from headers or env.
func ResolveBearerToken(cfg ServerConfig) string {
	// 1. cfg.Headers["Authorization"]
	for k, v := range cfg.Headers {
		if strings.EqualFold(k, "Authorization") && strings.TrimSpace(v) != "" {
			val := strings.TrimSpace(v)
			if strings.HasPrefix(strings.ToLower(val), "bearer ") {
				tok := strings.TrimSpace(val[7:])
				if tok != "<TOKEN>" && tok != "" {
					return tok
				}
			} else if val != "<TOKEN>" && val != "" {
				return val
			}
		}
	}

	// 2. cfg.Env (Authorization, MCP_AUTH_TOKEN, etc.)
	for _, envKey := range []string{"Authorization", "authorization", "MCP_AUTH_TOKEN", "mcp_auth_token"} {
		if v, ok := cfg.Env[envKey]; ok && strings.TrimSpace(v) != "" {
			val := strings.TrimSpace(v)
			if strings.HasPrefix(strings.ToLower(val), "bearer ") {
				tok := strings.TrimSpace(val[7:])
				if tok != "<TOKEN>" && tok != "" {
					return tok
				}
			} else if val != "<TOKEN>" && val != "" {
				return val
			}
		}
	}
	for k, v := range cfg.Env {
		if (strings.EqualFold(k, "authorization") || strings.EqualFold(k, "mcp_auth_token")) && strings.TrimSpace(v) != "" {
			val := strings.TrimSpace(v)
			if strings.HasPrefix(strings.ToLower(val), "bearer ") {
				tok := strings.TrimSpace(val[7:])
				if tok != "<TOKEN>" && tok != "" {
					return tok
				}
			} else if val != "<TOKEN>" && val != "" {
				return val
			}
		}
	}

	return ""
}
