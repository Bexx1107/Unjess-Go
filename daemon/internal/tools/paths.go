package tools

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unjess-daemon/internal/workspace"
)

func expandHomeDir(p string) string {
	trimmed := strings.TrimSpace(p)
	if trimmed == "~" || strings.HasPrefix(trimmed, "~/") || strings.HasPrefix(trimmed, `~\`) {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if trimmed == "~" {
				return home
			}
			return filepath.Join(home, trimmed[2:])
		}
	}
	return trimmed
}

func (t *ToolExecutor) resolveReadPath(targetPath string) (string, error) {
	strict := t != nil && t.StrictWorkspaceSandbox
	ws := ""
	if t != nil {
		ws = t.WorkspacePath
	}
	return resolveReadOrInspectPathWithMode(ws, targetPath, strict)
}

func (t *ToolExecutor) resolveWriteTargetPath(targetPath string) (string, error) {
	strict := t != nil && t.StrictWorkspaceSandbox
	ws := ""
	if t != nil {
		ws = t.WorkspacePath
	}
	return resolveWritePathWithMode(ws, targetPath, strict)
}

func (t *ToolExecutor) enforceLocalVisualTargetPath(tgt string) error {
	if t == nil || !t.StrictWorkspaceSandbox {
		return nil
	}
	trimmed := strings.TrimSpace(tgt)
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return nil
	}
	rawLocal := trimmed
	if strings.HasPrefix(lower, "file:///") {
		rawLocal = trimmed[len("file://"):]
		if len(rawLocal) >= 3 && rawLocal[0] == '/' && rawLocal[2] == ':' {
			rawLocal = rawLocal[1:]
		}
	} else if strings.HasPrefix(lower, "file://") {
		rawLocal = trimmed[len("file://"):]
	}
	_, err := t.resolveReadPath(rawLocal)
	return err
}

func resolveReadOrInspectPath(wsPath, targetPath string) (string, error) {
	return resolveReadOrInspectPathWithMode(wsPath, targetPath, false)
}

func resolveReadOrInspectPathWithMode(wsPath, targetPath string, strictSandbox bool) (string, error) {
	expanded := expandHomeDir(targetPath)
	cleanExpanded := filepath.Clean(expanded)

	// Whitelist 1: Check if path targets the user's global ~/.unjess/skills (always allowed) or ~/.unjess/logs (standard mode only)
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		globalSkills := filepath.Clean(filepath.Join(home, ".unjess", "skills"))
		normTarget := strings.ToLower(cleanExpanded)
		if normTarget == strings.ToLower(globalSkills) || strings.HasPrefix(normTarget, strings.ToLower(globalSkills)+string(filepath.Separator)) {
			return cleanExpanded, nil
		}
		if !strictSandbox {
			globalLogs := filepath.Clean(filepath.Join(home, ".unjess", "logs"))
			if normTarget == strings.ToLower(globalLogs) || strings.HasPrefix(normTarget, strings.ToLower(globalLogs)+string(filepath.Separator)) {
				return cleanExpanded, nil
			}
		}
	}

	// Whitelist 2: Check relative references to skills or logs (.unjess/skills, skills, .skills, .unjess/logs)
	relTrimmed := strings.TrimLeft(targetPath, `/\`)
	relSlash := filepath.ToSlash(relTrimmed)
	if strings.HasPrefix(relSlash, ".unjess/skills") || strings.HasPrefix(relSlash, "skills") || strings.HasPrefix(relSlash, ".skills") || (!strictSandbox && strings.HasPrefix(relSlash, ".unjess/logs")) {
		// First check active workspace
		wsCand := filepath.Join(wsPath, filepath.Clean(relTrimmed))
		if _, err := os.Stat(wsCand); err == nil {
			return wsCand, nil
		}
		// If not in workspace, check user global ~/.unjess/skills (or ~/.unjess/logs when not strict)
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if strings.HasPrefix(relSlash, ".unjess/skills") || strings.HasPrefix(relSlash, "skills") || strings.HasPrefix(relSlash, ".skills") {
				sub := strings.TrimPrefix(relSlash, ".unjess/skills")
				sub = strings.TrimPrefix(sub, ".skills")
				sub = strings.TrimPrefix(sub, "skills")
				sub = strings.TrimLeft(sub, "/")
				globalCand := filepath.Join(home, ".unjess", "skills", filepath.FromSlash(sub))
				if _, err := os.Stat(globalCand); err == nil {
					return globalCand, nil
				}
			} else if !strictSandbox && strings.HasPrefix(relSlash, ".unjess/logs") {
				sub := strings.TrimPrefix(relSlash, ".unjess/logs")
				sub = strings.TrimLeft(sub, "/")
				globalCand := filepath.Join(home, ".unjess", "logs", filepath.FromSlash(sub))
				if _, err := os.Stat(globalCand); err == nil {
					return globalCand, nil
				}
			}
		}
	}

	safePath, err := workspace.ResolveSafePath(wsPath, expanded)
	if err == nil {
		return safePath, nil
	}
	if strictSandbox {
		return "", fmt.Errorf("access denied (Strict Workspace Sandbox is enabled): path '%s' is outside the active workspace '%s'", targetPath, wsPath)
	}
	if filepath.IsAbs(expanded) && !strings.Contains(expanded, "..") {
		if sbErr := checkCommandSandbox(expanded, wsPath); sbErr == nil && !workspace.IsInternalUnjessDir(expanded) {
			return filepath.Clean(expanded), nil
		}
	}
	return "", err
}

func resolveWritePath(wsPath, targetPath string) (string, error) {
	return resolveWritePathWithMode(wsPath, targetPath, false)
}

func resolveWritePathWithMode(wsPath, targetPath string, strictSandbox bool) (string, error) {
	expanded := expandHomeDir(targetPath)
	cleanExpanded := filepath.Clean(expanded)

	if !strictSandbox {
		// Allow writes to ~/.unjess/skills and ~/.unjess/logs in standard mode
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			globalSkills := filepath.Clean(filepath.Join(home, ".unjess", "skills"))
			globalLogs := filepath.Clean(filepath.Join(home, ".unjess", "logs"))
			normTarget := strings.ToLower(cleanExpanded)
			if strings.HasPrefix(normTarget, strings.ToLower(globalSkills)+string(filepath.Separator)) {
				return cleanExpanded, nil
			}
			if strings.HasPrefix(normTarget, strings.ToLower(globalLogs)+string(filepath.Separator)) {
				return cleanExpanded, nil
			}
		}
	}

	safePath, err := workspace.ResolveSafePath(wsPath, expanded)
	if err == nil {
		return safePath, nil
	}
	if strictSandbox {
		return "", fmt.Errorf("access denied (Strict Workspace Sandbox is enabled): cannot write to path '%s' outside the active workspace '%s'", targetPath, wsPath)
	}
	if filepath.IsAbs(expanded) && !strings.Contains(expanded, "..") {
		if sbErr := checkCommandSandbox(expanded, wsPath); sbErr == nil && !workspace.IsInternalUnjessDir(expanded) {
			return filepath.Clean(expanded), nil
		}
	}
	return "", err
}

func isIgnoredDirName(name string) bool {
	lower := strings.ToLower(name)
	switch lower {
	case ".git", "__pycache__", "node_modules", "target", ".venv", "venv", "env",
		".pytest_cache", ".mypy_cache", ".ruff_cache", "dist", "build", "out",
		".next", ".nuxt", ".idea", ".vscode", ".vs", "engine", "unjess-portable",
		"standalone-test", "vendor", "coverage", "bin", "obj", ".gradle", ".cargo",
		"appdata", ".unjess_attachments":
		return true
	default:
		return false
	}
}

func isBinaryOrHeavyFile(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case ".exe", ".dll", ".so", ".dylib", ".bin", ".zip", ".tar", ".gz", ".7z",
		".iso", ".png", ".jpg", ".jpeg", ".webp", ".gif", ".ico", ".mp4", ".mp3",
		".wav", ".pyc", ".pyo", ".class", ".jar", ".woff", ".woff2", ".ttf":
		return true
	default:
		return false
	}
}
