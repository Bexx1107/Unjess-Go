package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unjess-daemon/internal/config"
	"unjess-daemon/internal/tools"
	"unjess-daemon/internal/workspace"
	"unjess-daemon/internal/worktree"
)

var (
	errPathEscapes = errors.New("access denied: path escapes workspace sandbox")
	errPathBlocked = errors.New("access denied: sensitive or restricted path")
)

var windowsReservedNames = map[string]bool{
	"con": true, "prn": true, "aux": true, "nul": true,
	"com1": true, "com2": true, "com3": true, "com4": true, "com5": true,
	"com6": true, "com7": true, "com8": true, "com9": true,
	"lpt1": true, "lpt2": true, "lpt3": true, "lpt4": true, "lpt5": true,
	"lpt6": true, "lpt7": true, "lpt8": true, "lpt9": true,
}

func isUNCPath(p string) bool {
	return strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, `//`)
}

func hasReservedWindowsDeviceName(p string) bool {
	if runtime.GOOS != "windows" {
		return false
	}
	for _, seg := range strings.FieldsFunc(p, func(r rune) bool { return r == '\\' || r == '/' }) {
		base := seg
		if dot := strings.IndexByte(base, '.'); dot >= 0 {
			base = base[:dot]
		}
		if windowsReservedNames[strings.ToLower(base)] {
			return true
		}
	}
	return false
}

func pathsEqual(a, b string) bool {
	ca := filepath.Clean(a)
	cb := filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

func pathWithinRoot(target, root string) bool {
	ct := filepath.Clean(target)
	cr := filepath.Clean(root)
	if runtime.GOOS == "windows" {
		lt := strings.ToLower(ct)
		lr := strings.ToLower(cr)
		if lt == lr {
			return true
		}
		if strings.HasSuffix(lr, string(filepath.Separator)) {
			return strings.HasPrefix(lt, lr)
		}
		return strings.HasPrefix(lt, lr+string(filepath.Separator))
	}
	if ct == cr {
		return true
	}
	if strings.HasSuffix(cr, string(filepath.Separator)) {
		return strings.HasPrefix(ct, cr)
	}
	return strings.HasPrefix(ct, cr+string(filepath.Separator))
}

// evalSymlinksNearest canonicalizes p via filepath.EvalSymlinks, walking up to the nearest
// existing ancestor when p (or intermediate directories) does not yet exist.
func evalSymlinksNearest(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	cur := filepath.Clean(abs)
	var missing []string
	for {
		resolved, err := filepath.EvalSymlinks(cur)
		if err == nil {
			for i := len(missing) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, missing[i])
			}
			return filepath.Clean(resolved), nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return filepath.Clean(abs), nil
		}
		missing = append(missing, filepath.Base(cur))
		cur = parent
	}
}

func isSensitivePath(canonPath string) bool {
	clean := filepath.Clean(canonPath)
	base := strings.ToLower(filepath.Base(clean))
	if base == ".session_secret" || base == "keys.yaml" {
		return true
	}
	// Block Unjess config/state secrets while allowing ~/.unjess/workspaces/* quick-chat workspaces.
	var secretRoots []string
	if config.DefaultConfigDir != "" {
		secretRoots = append(secretRoots, config.DefaultConfigDir)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		secretRoots = append(secretRoots, filepath.Join(home, ".unjess"))
	}
	for _, root := range secretRoots {
		canonRoot, err := evalSymlinksNearest(root)
		if err != nil {
			continue
		}
		if pathWithinRoot(clean, canonRoot) {
			wsRoot := filepath.Join(canonRoot, "workspaces")
			if !pathWithinRoot(clean, wsRoot) {
				return true
			}
		}
	}
	return false
}

func isDangerousSystemPath(canonPath string) bool {
	clean := filepath.Clean(canonPath)
	if runtime.GOOS == "windows" {
		lower := strings.ToLower(clean)
		for _, root := range []string{`c:\windows`, `c:\program files`, `c:\program files (x86)`, `c:\programdata`} {
			if lower == root || strings.HasPrefix(lower, root+`\`) {
				return true
			}
		}
		if sysRoot := os.Getenv("SystemRoot"); sysRoot != "" {
			ls := strings.ToLower(filepath.Clean(sysRoot))
			if lower == ls || strings.HasPrefix(lower, ls+`\`) {
				return true
			}
		}
		return false
	}
	for _, root := range []string{"/etc", "/proc", "/sys", "/dev", "/boot", "/root"} {
		if pathWithinRoot(clean, root) {
			return true
		}
	}
	return false
}

// resolveContainedPath enforces lexical workspace containment PLUS filepath.EvalSymlinks
// resolution (including symlink targets and dangling symlinks) so workspace files cannot escape.
func resolveContainedPath(ws, rawPath string) (string, string, error) {
	trimmed := strings.TrimSpace(rawPath)
	if trimmed == "" {
		return "", "", errors.New("path is required")
	}
	if strings.ContainsRune(trimmed, '\x00') || isUNCPath(trimmed) || hasReservedWindowsDeviceName(trimmed) {
		return "", "", errPathBlocked
	}
	safePath, err := workspace.ResolveSafePath(ws, trimmed)
	if err != nil {
		return "", "", fmt.Errorf("%w: %v", errPathEscapes, err)
	}
	canonWs, err := evalSymlinksNearest(ws)
	if err != nil {
		return "", "", fmt.Errorf("failed resolving workspace root: %w", err)
	}
	// Guard dangling symlinks pointing outside the workspace.
	if fi, lErr := os.Lstat(safePath); lErr == nil && fi.Mode()&os.ModeSymlink != 0 {
		if linkDest, rErr := os.Readlink(safePath); rErr == nil {
			if !filepath.IsAbs(linkDest) {
				linkDest = filepath.Join(filepath.Dir(safePath), linkDest)
			}
			canonDest, dErr := evalSymlinksNearest(linkDest)
			if dErr != nil || !pathWithinRoot(canonDest, canonWs) {
				return "", "", errPathEscapes
			}
		} else {
			return "", "", errPathEscapes
		}
	}
	canonTarget, err := evalSymlinksNearest(safePath)
	if err != nil {
		return "", "", fmt.Errorf("failed resolving target path: %w", err)
	}
	if !pathWithinRoot(canonTarget, canonWs) {
		return "", "", errPathEscapes
	}
	if isSensitivePath(canonTarget) {
		return "", "", errPathBlocked
	}
	return canonTarget, canonWs, nil
}

func pathErrorStatus(err error) int {
	if errors.Is(err, errPathEscapes) || errors.Is(err, errPathBlocked) {
		return http.StatusForbidden
	}
	return http.StatusBadRequest
}

type fileMediaInfo struct {
	Category        string
	IsVideo         bool
	IsAudio         bool
	IsImage         bool
	BrowserPlayable bool
}

func classifyFileMedia(ext string) fileMediaInfo {
	switch strings.ToLower(ext) {
	case ".mp4", ".m4v", ".webm":
		return fileMediaInfo{Category: "video", IsVideo: true, BrowserPlayable: true}
	case ".mov", ".mkv", ".avi", ".wmv", ".flv", ".mxf", ".r3d", ".braw", ".prores":
		// ProRes / .mov and non-WebView2 codecs require external playback.
		return fileMediaInfo{Category: "video", IsVideo: true, BrowserPlayable: false}
	case ".mp3", ".wav", ".flac", ".ogg", ".m4a", ".aac":
		return fileMediaInfo{Category: "audio", IsAudio: true, BrowserPlayable: true}
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".avif", ".svg", ".ico", ".bmp":
		return fileMediaInfo{Category: "image", IsImage: true, BrowserPlayable: true}
	case ".pdf":
		return fileMediaInfo{Category: "pdf", BrowserPlayable: true}
	case ".html", ".htm", ".txt", ".md", ".json", ".js", ".mjs", ".ts", ".tsx", ".jsx",
		".css", ".go", ".rs", ".py", ".yaml", ".yml", ".toml", ".xml", ".csv", ".log", ".sh", ".ps1":
		return fileMediaInfo{Category: "text", BrowserPlayable: true}
	default:
		return fileMediaInfo{Category: "binary", BrowserPlayable: false}
	}
}

func (s *Server) activeWS(r *http.Request) string {
	ws := strings.TrimSpace(r.URL.Query().Get("workspace"))
	if ws == "" && s.Harness != nil {
		ws = s.Harness.ActiveWorkspace()
	}
	return ws
}

func (s *Server) handleListFiles(w http.ResponseWriter, r *http.Request) {
	ws := s.activeWS(r)
	if strings.TrimSpace(ws) == "" {
		ws = "."
	}
	files := workspace.ListWorkspaceFiles(ws, 400)
	htmlFiles := make([]string, 0)
	for _, f := range files {
		if !f.IsDir {
			ext := strings.ToLower(filepath.Ext(f.Path))
			if ext == ".html" || ext == ".htm" {
				htmlFiles = append(htmlFiles, f.Path)
			}
		}
	}
	gitInfo := workspace.GetGitInfo(ws)
	writeJSON(w, http.StatusOK, map[string]any{
		"status":     "ok",
		"workspace":  ws,
		"files":      files,
		"html_files": htmlFiles,
		"git_info":   gitInfo,
	})
}

func (s *Server) handleReadFile(w http.ResponseWriter, r *http.Request) {
	ws := s.activeWS(r)
	relPath := r.URL.Query().Get("path")
	if strings.TrimSpace(relPath) == "" {
		writeError(w, http.StatusBadRequest, "path is required")
		return
	}
	safePath, _, err := resolveContainedPath(ws, relPath)
	if err != nil {
		writeError(w, pathErrorStatus(err), err.Error())
		return
	}
	fi, err := os.Stat(safePath)
	if err != nil || fi.IsDir() {
		writeError(w, http.StatusNotFound, fmt.Sprintf("File not found: %s", relPath))
		return
	}
	data, err := os.ReadFile(safePath)
	if err != nil {
		writeError(w, http.StatusNotFound, fmt.Sprintf("File not found: %s", relPath))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path":    relPath,
		"content": string(data),
		"size":    len(data),
	})
}

func (s *Server) handleWriteFile(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	ws, _ := body["workspace"].(string)
	if strings.TrimSpace(ws) == "" && s.Harness != nil {
		ws = s.Harness.ActiveWorkspace()
	}
	relPath, _ := body["path"].(string)
	relPath = strings.TrimSpace(relPath)
	if relPath == "" {
		writeError(w, http.StatusBadRequest, "path is required")
		return
	}
	content, _ := body["content"].(string)
	safePath, _, err := resolveContainedPath(ws, relPath)
	if err != nil {
		writeError(w, pathErrorStatus(err), err.Error())
		return
	}
	if err := os.MkdirAll(filepath.Dir(safePath), 0755); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := os.WriteFile(safePath, []byte(content), 0644); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"path":   relPath,
		"size":   len(content),
	})
}

func (s *Server) handleDeleteFile(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)

	ws, _ := body["workspace"].(string)
	if strings.TrimSpace(ws) == "" {
		ws = r.URL.Query().Get("workspace")
	}
	if strings.TrimSpace(ws) == "" && s.Harness != nil {
		ws = s.Harness.ActiveWorkspace()
	}
	relPath, _ := body["path"].(string)
	if strings.TrimSpace(relPath) == "" {
		relPath = r.URL.Query().Get("path")
	}
	relPath = strings.TrimSpace(relPath)
	if relPath == "" || relPath == "." || relPath == "./" || relPath == `.\` || relPath == "/" || relPath == `\` {
		writeError(w, http.StatusBadRequest, "refusing to delete empty or workspace root path")
		return
	}
	safePath, canonWs, err := resolveContainedPath(ws, relPath)
	if err != nil {
		writeError(w, pathErrorStatus(err), err.Error())
		return
	}
	if pathsEqual(safePath, canonWs) || filepath.Dir(safePath) == safePath {
		writeError(w, http.StatusBadRequest, "refusing to delete workspace root or filesystem root")
		return
	}
	if err := os.RemoveAll(safePath); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "deleted",
		"path":   relPath,
	})
}

// handleFileInfo returns canonical metadata without reading file contents (used for
// media cards and ProRes .mov external-player fallback).
func (s *Server) handleFileInfo(w http.ResponseWriter, r *http.Request) {
	ws := s.activeWS(r)
	rawPath := strings.TrimSpace(r.URL.Query().Get("path"))
	if rawPath == "" {
		writeError(w, http.StatusBadRequest, "path is required")
		return
	}
	if strings.ContainsRune(rawPath, '\x00') || isUNCPath(rawPath) || hasReservedWindowsDeviceName(rawPath) {
		writeError(w, http.StatusForbidden, errPathBlocked.Error())
		return
	}

	var (
		canonPath   string
		canonWs     string
		inWorkspace bool
		err         error
	)
	if ws != "" {
		canonPath, canonWs, err = resolveContainedPath(ws, rawPath)
		if err == nil {
			inWorkspace = true
		}
	}
	if !inWorkspace {
		strict := s.Settings != nil && s.Settings.StrictWorkspaceSandbox
		// Allow metadata-only lookup for explicit absolute outside-workspace paths ONLY on
		// loopback Desktop when StrictWorkspaceSandbox is disabled (never for relative escapes
		// or symlinks originating inside the workspace).
		if !filepath.IsAbs(rawPath) || strict || !isLoopbackRemote(r) {
			if err != nil {
				writeError(w, pathErrorStatus(err), err.Error())
				return
			}
			writeError(w, http.StatusForbidden, errPathEscapes.Error())
			return
		}
		canonPath, err = evalSymlinksNearest(rawPath)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if isSensitivePath(canonPath) || isDangerousSystemPath(canonPath) {
			writeError(w, http.StatusForbidden, errPathBlocked.Error())
			return
		}
		if ws != "" {
			if cw, cwErr := evalSymlinksNearest(ws); cwErr == nil && pathWithinRoot(canonPath, cw) {
				inWorkspace = true
				canonWs = cw
			}
		}
	}

	relOut := ""
	if inWorkspace && canonWs != "" {
		if rel, rErr := filepath.Rel(canonWs, canonPath); rErr == nil {
			relOut = filepath.ToSlash(rel)
		}
	}

	ext := strings.ToLower(filepath.Ext(canonPath))
	media := classifyFileMedia(ext)
	mimeType := getMimeType(canonPath, nil)

	fi, statErr := os.Stat(canonPath)
	exists := statErr == nil
	var size int64
	isDir := false
	if exists {
		size = fi.Size()
		isDir = fi.IsDir()
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":           "ok",
		"path":             canonPath,
		"abs_path":         canonPath,
		"rel_path":         relOut,
		"name":             filepath.Base(canonPath),
		"ext":              ext,
		"exists":           exists,
		"is_dir":           isDir,
		"size":             size,
		"mime":             mimeType,
		"category":         media.Category,
		"is_video":         media.IsVideo,
		"is_audio":         media.IsAudio,
		"is_image":         media.IsImage,
		"browser_playable": media.BrowserPlayable,
		"in_workspace":     inWorkspace,
	})
}

func (s *Server) handleRawFile(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("meta") == "1" {
		s.handleFileInfo(w, r)
		return
	}
	ws := s.activeWS(r)
	relPath := r.URL.Query().Get("path")
	if strings.TrimSpace(relPath) == "" {
		relPath = "index.html"
	}
	safePath, _, err := resolveContainedPath(ws, relPath)
	if err != nil {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(pathErrorStatus(err))
		_, _ = w.Write([]byte("Access denied"))
		return
	}
	f, err := os.Open(safePath)
	if err != nil {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte("File not found in workspace"))
		return
	}
	defer f.Close()

	fi, err := f.Stat()
	if err != nil || fi.IsDir() {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte("File not found in workspace"))
		return
	}

	contentType := getMimeType(safePath, nil)
	ext := strings.ToLower(filepath.Ext(safePath))
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")

	// Isolate active web content so user files cannot execute XSS against Unjess's origin.
	switch ext {
	case ".html", ".htm":
		w.Header().Set("Content-Security-Policy", "sandbox allow-scripts allow-forms allow-popups")
	case ".svg":
		w.Header().Set("Content-Security-Policy", "sandbox")
	case ".js", ".mjs", ".xhtml", ".xml":
		w.Header().Set("Content-Security-Policy", "sandbox")
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": fi.Name()}))
	}
	if r.URL.Query().Get("download") == "1" {
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": fi.Name()}))
	}

	// Stream directly with full HTTP Range / 206 Partial Content support (zero full-file RAM buffering).
	http.ServeContent(w, r, fi.Name(), fi.ModTime(), f)
}

func (s *Server) handleExec(w http.ResponseWriter, r *http.Request) {
	if !isLoopbackRemote(r) {
		pinEnabled := s.Settings != nil && s.Settings.EnablePinAuth && s.Settings.MobilePin != ""
		if !pinEnabled {
			writeError(w, http.StatusForbidden, "Remote command execution requires PIN authentication to be enabled")
			return
		}
		if ok, _ := s.isRequestAuthorized(r); !ok {
			writeError(w, http.StatusUnauthorized, "Invalid or missing PIN")
			return
		}
	}
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	cmd, _ := body["command"].(string)
	ws, _ := body["workspace"].(string)
	if strings.TrimSpace(ws) == "" && s.Harness != nil {
		ws = s.Harness.ActiveWorkspace()
	}
	if strings.TrimSpace(ws) == "" {
		ws = "."
	}
	timeout := 120
	if s.Settings != nil && s.Settings.CommandTimeout > 0 {
		timeout = s.Settings.CommandTimeout
	}
	executor := tools.NewToolExecutor(ws, timeout)
	if s.Settings != nil && s.Settings.StrictWorkspaceSandbox {
		executor.StrictWorkspaceSandbox = true
	}
	out, success := executor.Execute(r.Context(), "run_command", map[string]any{"command": cmd})
	rc := 0
	if !success {
		rc = 1
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":     "ok",
		"command":    cmd,
		"stdout":     out,
		"stderr":     "",
		"output":     out,
		"returncode": rc,
		"cwd":        ws,
	})
}

// -----------------------------------------------------------------------------
// v2.1.0 Handlers (Revert Hunk, Watchdog, Custom Tools, Security Duel, Compact)
// -----------------------------------------------------------------------------

func (s *Server) handleRevertHunk(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}
	relPath := getString(body, "path", "file_path", "file")
	if strings.TrimSpace(relPath) == "" {
		writeError(w, http.StatusBadRequest, "Missing required field: path")
		return
	}
	diffText := getString(body, "diff", "diff_text")
	hunkIndex := getInt(body, "hunk_index")

	ws := s.Harness.ActiveWorkspace()
	if ws == "" {
		ws = "."
	}
	if _, _, err := resolveContainedPath(ws, relPath); err != nil {
		writeError(w, pathErrorStatus(err), err.Error())
		return
	}

	updatedDiff, err := worktree.RevertHunkInFile(ws, relPath, hunkIndex, diffText)
	if err != nil {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("Failed to revert hunk: %v", err))
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":          "ok",
		"path":            relPath,
		"hunk_index":      hunkIndex,
		"updated_diff":    updatedDiff,
		"workspace_files": workspace.ListWorkspaceFiles(ws, 400),
		"git_info":        workspace.GetGitInfo(ws),
	})
}
