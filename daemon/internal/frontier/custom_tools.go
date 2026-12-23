package frontier

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// CustomTool represents a dynamically synthesized or user-defined custom tool.
type CustomTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Language    string         `json:"language"` // "python", "powershell", "node", "go"
	Code        string         `json:"code"`
	ScriptPath  string         `json:"script_path"`
	Parameters  map[string]any `json:"parameters"`
	CreatedAt   string         `json:"created_at"`
}

var (
	customToolsMu sync.RWMutex
	toolNameRegex = regexp.MustCompile(`[^a-z0-9_]`)
)

// GetCustomToolsDir returns the base directory for storing custom tools.
// Can be overridden via UNJESS_CUSTOM_TOOLS_DIR environment variable.
func GetCustomToolsDir() string {
	if d := os.Getenv("UNJESS_CUSTOM_TOOLS_DIR"); d != "" {
		return d
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".", ".unjess", "custom_tools")
	}
	return filepath.Join(home, ".unjess", "custom_tools")
}

func getToolsJSONPath() string {
	return filepath.Join(GetCustomToolsDir(), "tools.json")
}

func sanitizeToolName(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	s = strings.ReplaceAll(s, "-", "_")
	s = toolNameRegex.ReplaceAllString(s, "")
	if s == "" {
		s = "tool"
	}
	if !strings.HasPrefix(s, "custom_") {
		s = "custom_" + s
	}
	return s
}

// SynthesizeTool generates, compiles (if Go), and persists a new custom tool.
func SynthesizeTool(name, description, language, code string, parameters map[string]any) (*CustomTool, error) {
	customToolsMu.Lock()
	defer customToolsMu.Unlock()

	sanitizedName := sanitizeToolName(name)
	lang := strings.ToLower(strings.TrimSpace(language))
	ext := ".sh"
	switch lang {
	case "python", "py":
		lang = "python"
		ext = ".py"
	case "powershell", "ps1", "posh":
		lang = "powershell"
		ext = ".ps1"
	case "node", "js", "javascript":
		lang = "node"
		ext = ".js"
	case "go", "golang":
		lang = "go"
		ext = ".go"
	default:
		if lang == "" {
			lang = "python"
			ext = ".py"
		}
	}

	baseDir := GetCustomToolsDir()
	binDir := filepath.Join(baseDir, "bin")
	if err := os.MkdirAll(binDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create custom tools bin directory: %w", err)
	}

	scriptPath := filepath.Join(binDir, sanitizedName+ext)
	if err := os.WriteFile(scriptPath, []byte(code), 0755); err != nil {
		return nil, fmt.Errorf("failed to write tool script: %w", err)
	}

	// If Go, compile it to a native binary for maximum execution speed
	if lang == "go" {
		exeName := sanitizedName
		if runtime.GOOS == "windows" {
			exeName += ".exe"
		}
		binPath := filepath.Join(binDir, exeName)
		buildCtx, buildCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer buildCancel()

		cmd := exec.CommandContext(buildCtx, "go", "build", "-o", binPath, scriptPath)
		cmd.Dir = binDir
		setupProcessTreeKill(cmd)
		out, err := cmd.CombinedOutput()
		if err != nil {
			return nil, fmt.Errorf("failed to compile go tool (%s): %w (output: %s)", scriptPath, err, string(out))
		}
		scriptPath = binPath
	}

	if parameters == nil {
		parameters = map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		}
	}

	tool := CustomTool{
		Name:        sanitizedName,
		Description: description,
		Language:    lang,
		Code:        code,
		ScriptPath:  scriptPath,
		Parameters:  parameters,
		CreatedAt:   time.Now().UTC().Format(time.RFC3339),
	}

	tools, _ := loadCustomToolsLocked()
	updated := false
	for i, t := range tools {
		if t.Name == sanitizedName {
			tools[i] = tool
			updated = true
			break
		}
	}
	if !updated {
		tools = append(tools, tool)
	}

	if err := saveCustomToolsLocked(tools); err != nil {
		return nil, fmt.Errorf("failed to save tools.json: %w", err)
	}

	return &tool, nil
}

// LoadCustomTools retrieves all registered custom tools from tools.json.
func LoadCustomTools() ([]CustomTool, error) {
	customToolsMu.RLock()
	defer customToolsMu.RUnlock()
	return loadCustomToolsLocked()
}

func loadCustomToolsLocked() ([]CustomTool, error) {
	path := getToolsJSONPath()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return []CustomTool{}, nil
		}
		return nil, err
	}
	var tools []CustomTool
	if err := json.Unmarshal(data, &tools); err != nil {
		return []CustomTool{}, nil
	}
	return tools, nil
}

func saveCustomToolsLocked(tools []CustomTool) error {
	path := getToolsJSONPath()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(tools, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tools-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpPath, 0644); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// DeleteCustomTool removes a tool from tools.json and deletes its script or binary file.
func DeleteCustomTool(name string) error {
	customToolsMu.Lock()
	defer customToolsMu.Unlock()

	sanitized := sanitizeToolName(name)
	tools, err := loadCustomToolsLocked()
	if err != nil {
		return err
	}

	var filtered []CustomTool
	var foundTool *CustomTool
	for _, t := range tools {
		if t.Name == sanitized || t.Name == name {
			toolCopy := t
			foundTool = &toolCopy
		} else {
			filtered = append(filtered, t)
		}
	}

	if foundTool != nil && foundTool.ScriptPath != "" {
		_ = os.Remove(foundTool.ScriptPath)
		if strings.HasSuffix(foundTool.ScriptPath, ".exe") {
			_ = os.Remove(strings.TrimSuffix(foundTool.ScriptPath, ".exe") + ".go")
		}
	}

	return saveCustomToolsLocked(filtered)
}

// ExecuteCustomTool runs a custom tool by name with arguments and returns (output, found, err).
func ExecuteCustomTool(ctx context.Context, wsPath, name string, args map[string]any) (string, bool, error) {
	tools, err := LoadCustomTools()
	if err != nil {
		return "", false, err
	}

	sanitized := sanitizeToolName(name)
	var target *CustomTool
	for _, t := range tools {
		if t.Name == sanitized || t.Name == name {
			toolCopy := t
			target = &toolCopy
			break
		}
	}

	if target == nil {
		return "", false, nil
	}

	execCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	argsJSON, err := json.Marshal(args)
	if err != nil {
		return "", true, fmt.Errorf("failed to marshal tool args: %w", err)
	}

	var cmd *exec.Cmd
	switch target.Language {
	case "python":
		pyExec := "python"
		if runtime.GOOS != "windows" {
			if _, err := exec.LookPath("python3"); err == nil {
				pyExec = "python3"
			}
		}
		cmd = exec.CommandContext(execCtx, pyExec, target.ScriptPath)
	case "powershell":
		psExec := "powershell"
		if runtime.GOOS != "windows" {
			if _, err := exec.LookPath("pwsh"); err == nil {
				psExec = "pwsh"
			}
		}
		cmd = exec.CommandContext(execCtx, psExec, "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", target.ScriptPath)
	case "node":
		cmd = exec.CommandContext(execCtx, "node", target.ScriptPath)
	case "go":
		if strings.HasSuffix(target.ScriptPath, ".exe") || !strings.HasSuffix(target.ScriptPath, ".go") {
			cmd = exec.CommandContext(execCtx, target.ScriptPath)
		} else {
			cmd = exec.CommandContext(execCtx, "go", "run", target.ScriptPath)
		}
	default:
		cmd = exec.CommandContext(execCtx, target.ScriptPath)
	}

	if wsPath != "" {
		cmd.Dir = wsPath
	}
	setupProcessTreeKill(cmd)
	cmd.Env = append(os.Environ(), "UNJESS_TOOL_ARGS="+string(argsJSON))
	cmd.Stdin = bytes.NewReader(argsJSON)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	execErr := cmd.Run()
	outStr := strings.TrimSpace(stdout.String())
	errStr := strings.TrimSpace(stderr.String())

	var combined string
	if outStr != "" && errStr != "" {
		combined = outStr + "\n" + errStr
	} else if outStr != "" {
		combined = outStr
	} else {
		combined = errStr
	}

	return combined, true, execErr
}

// CustomToolDefinitions returns standard function-calling definitions for all registered custom tools.
func CustomToolDefinitions() []map[string]any {
	tools, err := LoadCustomTools()
	if err != nil {
		return []map[string]any{}
	}

	sort.Slice(tools, func(i, j int) bool {
		return tools[i].Name < tools[j].Name
	})

	defs := make([]map[string]any, 0, len(tools))
	for _, t := range tools {
		params := t.Parameters
		if params == nil {
			params = map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			}
		}
		defs = append(defs, map[string]any{
			"type":        "function",
			"name":        t.Name,
			"description": t.Description,
			"parameters":  params,
			"function": map[string]any{
				"name":        t.Name,
				"description": t.Description,
				"parameters":  params,
			},
		})
	}
	return defs
}
