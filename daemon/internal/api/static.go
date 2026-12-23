package api

import (
	"embed"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
)

//go:embed all:web
var embeddedWebFS embed.FS

func desktopWebFS() fs.FS {
	if webDir := findDesktopWebDir(); webDir != "" {
		return os.DirFS(webDir)
	}
	sub, err := fs.Sub(embeddedWebFS, "web")
	if err != nil {
		return embeddedWebFS
	}
	return sub
}

func findDesktopWebDir() string {
	candidates := []string{
		"daemon/internal/api/web",
		"internal/api/web",
		"../internal/api/web",
	}

	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(exeDir, "daemon", "internal", "api", "web"),
			filepath.Join(exeDir, "internal", "api", "web"),
			filepath.Join(exeDir, "..", "daemon", "internal", "api", "web"),
		)
	}

	for _, p := range candidates {
		idx := filepath.Join(p, "index.html")
		if fi, err := os.Stat(idx); err == nil && !fi.IsDir() {
			if abs, err := filepath.Abs(p); err == nil {
				return abs
			}
			return p
		}
	}
	return ""
}

func (s *Server) handleDesktopUI(w http.ResponseWriter, r *http.Request) {
	data, err := fs.ReadFile(desktopWebFS(), "index.html")
	if err == nil && len(data) > 0 {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
		return
	}

	http.Error(w, "Unjess Desktop UI static files not found.", http.StatusNotFound)
}

func (s *Server) handleWebAssets() http.Handler {
	webFS := desktopWebFS()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rel := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if rel == "" || rel == "." || strings.Contains(rel, "..") || !strings.HasPrefix(rel, "assets/") {
			http.NotFound(w, r)
			return
		}
		data, err := fs.ReadFile(webFS, rel)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", getMimeType(rel, data))
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	})
}

func getMimeType(filePath string, data []byte) string {
	ext := strings.ToLower(filepath.Ext(filePath))
	switch ext {
	case ".html", ".htm":
		return "text/html; charset=utf-8"
	case ".js", ".mjs":
		return "application/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".json":
		return "application/json; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".avif":
		return "image/avif"
	case ".ico":
		return "image/x-icon"
	case ".bmp":
		return "image/bmp"
	case ".mp4":
		return "video/mp4"
	case ".m4v":
		return "video/x-m4v"
	case ".webm":
		return "video/webm"
	case ".mov":
		return "video/quicktime"
	case ".mkv":
		return "video/x-matroska"
	case ".avi":
		return "video/x-msvideo"
	case ".mp3":
		return "audio/mpeg"
	case ".wav":
		return "audio/wav"
	case ".flac":
		return "audio/flac"
	case ".ogg":
		return "audio/ogg"
	case ".m4a":
		return "audio/mp4"
	case ".aac":
		return "audio/aac"
	case ".pdf":
		return "application/pdf"
	case ".md", ".txt", ".log", ".csv", ".yaml", ".yml", ".toml":
		return "text/plain; charset=utf-8"
	}
	if t := mime.TypeByExtension(ext); t != "" {
		// Prevent non-HTML extensions mapped via OS registry from rendering active HTML.
		lt := strings.ToLower(t)
		if !strings.HasPrefix(lt, "text/html") && !strings.HasPrefix(lt, "application/xhtml") {
			return t
		}
		return "application/octet-stream"
	}
	if len(data) > 0 {
		detected := http.DetectContentType(data)
		ld := strings.ToLower(detected)
		if strings.HasPrefix(ld, "text/html") || strings.HasPrefix(ld, "application/xhtml") {
			return "application/octet-stream"
		}
		return detected
	}
	return "application/octet-stream"
}
