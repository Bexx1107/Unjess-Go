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

// evalSymlinksWithMissingLeaf resolves symlinks for absPath even when one or more
// trailing path segments do not yet exist on disk, by walking up to the nearest
// existing ancestor directory, calling filepath.EvalSymlinks, and re-joining the leaf segments.
func evalSymlinksWithMissingLeaf(path string) (string, error) {
	absPath, err := filepath.Abs(filepath.Clean(path))
	if err != nil {
		return "", err
	}
	var missing []string
	cur := absPath
	for {
		resolved, evalErr := filepath.EvalSymlinks(cur)
		if evalErr == nil {
			out := resolved
			for i := len(missing) - 1; i >= 0; i-- {
				out = filepath.Join(out, missing[i])
			}
			return filepath.Clean(out), nil
		}
		if !os.IsNotExist(evalErr) {
			return "", evalErr
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return absPath, nil
		}
		missing = append(missing, filepath.Base(cur))
		cur = parent
	}
}

func isPathWithinRoot(rootPath, candidatePath string) bool {
	normRoot := strings.ToLower(filepath.Clean(rootPath))
	normCand := strings.ToLower(filepath.Clean(candidatePath))
	return normCand == normRoot || strings.HasPrefix(normCand, normRoot+string(filepath.Separator))
}

// IsWorkspaceRoot returns true when targetPath resolves to wsPath itself (preventing accidental root deletion).
func IsWorkspaceRoot(wsPath, targetPath string) bool {
	if strings.TrimSpace(wsPath) == "" || strings.TrimSpace(targetPath) == "" {
		return false
	}
	safePath, err := ResolveSafePath(wsPath, targetPath)
	if err != nil {
		return false
	}
	realWs, err1 := evalSymlinksWithMissingLeaf(wsPath)
	realTarget, err2 := evalSymlinksWithMissingLeaf(safePath)
	if err1 != nil || err2 != nil {
		return false
	}
	return strings.EqualFold(filepath.Clean(realWs), filepath.Clean(realTarget))
}

// ResolveSafePath resolves targetPath against wsPath with both lexical containment and
// symlink-resolution containment (handling non-existent leaf paths safely).
func ResolveSafePath(wsPath, targetPath string) (string, error) {
	safePath, err := workspace.ResolveSafePath(wsPath, targetPath)
	if err != nil {
		return "", err
	}
	realWs, err := evalSymlinksWithMissingLeaf(wsPath)
	if err != nil {
		return "", fmt.Errorf("failed resolving workspace real path: %w", err)
	}
	realTarget, err := evalSymlinksWithMissingLeaf(safePath)
	if err != nil {
		return "", fmt.Errorf("access denied: failed resolving symlinks for '%s': %w", targetPath, err)
	}
	if !isPathWithinRoot(realWs, realTarget) {
		return "", fmt.Errorf("access denied: path '%s' escapes workspace sandbox '%s' via symlink", targetPath, wsPath)
	}
	return safePath, nil
}

// ValidateSafeDeleteTarget ensures targetPath is inside wsPath and is NOT the workspace root itself.
func ValidateSafeDeleteTarget(wsPath, targetPath string) (string, error) {
	safePath, err := ResolveSafePath(wsPath, targetPath)
	if err != nil {
		return "", err
	}
	if IsWorkspaceRoot(wsPath, targetPath) {
		return "", fmt.Errorf("access denied: refusing to delete workspace root '%s'", wsPath)
	}
	return safePath, nil
}

func checkSymlinkWithinAllowedDir(allowedRoot, candidatePath, label string) (string, error) {
	realRoot, err := evalSymlinksWithMissingLeaf(allowedRoot)
	if err != nil {
		return "", fmt.Errorf("access denied: failed resolving %s root: %w", label, err)
	}
	realCand, err := evalSymlinksWithMissingLeaf(candidatePath)
	if err != nil {
		return "", fmt.Errorf("access denied: failed resolving symlinks for %s path '%s': %w", label, candidatePath, err)
	}
	if !isPathWithinRoot(realRoot, realCand) {
		return "", fmt.Errorf("access denied: path '%s' escapes allowed %s directory via symlink", candidatePath, label)
	}
	return candidatePath, nil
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
			return checkSymlinkWithinAllowedDir(globalSkills, cleanExpanded, "skills")
		}
		if !strictSandbox {
			globalLogs := filepath.Clean(filepath.Join(home, ".unjess", "logs"))
			if normTarget == strings.ToLower(globalLogs) || strings.HasPrefix(normTarget, strings.ToLower(globalLogs)+string(filepath.Separator)) {
				return checkSymlinkWithinAllowedDir(globalLogs, cleanExpanded, "logs")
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
			return ResolveSafePath(wsPath, relTrimmed)
		}
		// If not in workspace, check user global ~/.unjess/skills (or ~/.unjess/logs when not strict)
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if strings.HasPrefix(relSlash, ".unjess/skills") || strings.HasPrefix(relSlash, "skills") || strings.HasPrefix(relSlash, ".skills") {
				globalSkills := filepath.Clean(filepath.Join(home, ".unjess", "skills"))
				sub := strings.TrimPrefix(relSlash, ".unjess/skills")
				sub = strings.TrimPrefix(sub, ".skills")
				sub = strings.TrimPrefix(sub, "skills")
				sub = strings.TrimLeft(sub, "/")
				globalCand := filepath.Join(globalSkills, filepath.FromSlash(sub))
				if _, err := os.Stat(globalCand); err == nil {
					return checkSymlinkWithinAllowedDir(globalSkills, globalCand, "skills")
				}
			} else if !strictSandbox && strings.HasPrefix(relSlash, ".unjess/logs") {
				globalLogs := filepath.Clean(filepath.Join(home, ".unjess", "logs"))
				sub := strings.TrimPrefix(relSlash, ".unjess/logs")
				sub = strings.TrimLeft(sub, "/")
				globalCand := filepath.Join(globalLogs, filepath.FromSlash(sub))
				if _, err := os.Stat(globalCand); err == nil {
					return checkSymlinkWithinAllowedDir(globalLogs, globalCand, "logs")
				}
			}
		}
	}

	safePath, err := ResolveSafePath(wsPath, expanded)
	if err == nil {
		return safePath, nil
	}
	if strictSandbox {
		if strings.Contains(err.Error(), "via symlink") {
			return "", err
		}
		return "", fmt.Errorf("access denied (Strict Workspace Sandbox is enabled): path '%s' is outside the active workspace '%s'", targetPath, wsPath)
	}
	if strings.Contains(err.Error(), "via symlink") {
		return "", err
	}
	if filepath.IsAbs(expanded) && !strings.Contains(expanded, "..") {
		realPath, rErr := evalSymlinksWithMissingLeaf(cleanExpanded)
		if rErr != nil {
			realPath = cleanExpanded
		}
		if sbErr := checkCommandSandbox(cleanExpanded, wsPath); sbErr == nil &&
			checkCommandSandbox(realPath, wsPath) == nil &&
			!workspace.IsInternalUnjessDir(cleanExpanded) &&
			!workspace.IsInternalUnjessDir(realPath) {
			return cleanExpanded, nil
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
		// Allow writes to ~/.unjess/skills and ~/.unjess/logs in standard mode (symlink-checked)
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			globalSkills := filepath.Clean(filepath.Join(home, ".unjess", "skills"))
			globalLogs := filepath.Clean(filepath.Join(home, ".unjess", "logs"))
			normTarget := strings.ToLower(cleanExpanded)
			if strings.HasPrefix(normTarget, strings.ToLower(globalSkills)+string(filepath.Separator)) {
				return checkSymlinkWithinAllowedDir(globalSkills, cleanExpanded, "skills")
			}
			if strings.HasPrefix(normTarget, strings.ToLower(globalLogs)+string(filepath.Separator)) {
				return checkSymlinkWithinAllowedDir(globalLogs, cleanExpanded, "logs")
			}
		}
	}

	safePath, err := ResolveSafePath(wsPath, expanded)
	if err == nil {
		return safePath, nil
	}
	if strings.Contains(err.Error(), "via symlink") {
		return "", err
	}
	if strictSandbox {
		return "", fmt.Errorf("access denied (Strict Workspace Sandbox is enabled): cannot write to path '%s' outside the active workspace '%s'", targetPath, wsPath)
	}
	if filepath.IsAbs(expanded) && !strings.Contains(expanded, "..") {
		realPath, rErr := evalSymlinksWithMissingLeaf(cleanExpanded)
		if rErr != nil {
			realPath = cleanExpanded
		}
		if sbErr := checkCommandSandbox(cleanExpanded, wsPath); sbErr == nil &&
			checkCommandSandbox(realPath, wsPath) == nil &&
			!workspace.IsInternalUnjessDir(cleanExpanded) &&
			!workspace.IsInternalUnjessDir(realPath) {
			return cleanExpanded, nil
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
