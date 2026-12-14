package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func TestDesktopUIAndAllAssets(t *testing.T) {
	srv := NewServer(0, "127.0.0.1", nil, nil)
	handler := srv.Routes()

	uiRoutes := []string{"/", "/desktop", "/mobile", "/app", "/openclaw", "/studio"}
	var indexHTML string
	for _, route := range uiRoutes {
		req := httptest.NewRequest(http.MethodGet, route, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s returned %d, expected 200", route, rec.Code)
		}
		ct := rec.Header().Get("Content-Type")
		if !strings.Contains(ct, "text/html") {
			t.Fatalf("GET %s returned Content-Type %q, expected text/html", route, ct)
		}
		body := rec.Body.String()
		if !strings.Contains(body, "<title>Unjess") {
			t.Fatalf("GET %s missing Unjess HTML title", route)
		}
		if route == "/" {
			indexHTML = body
		}
	}

	extRefRe := regexp.MustCompile(`(?i)<(?:script[^>]+src|link[^>]+href)="https?://[^"]+"`)
	if ext := extRefRe.FindAllString(indexHTML, -1); len(ext) > 0 {
		t.Fatalf("expected 0 external CDN script/link tags in index.html for 100%% offline support, found: %v", ext)
	}

	assetRe := regexp.MustCompile(`(?:href|src)="(/assets/[^"]+)"`)
	matches := assetRe.FindAllStringSubmatch(indexHTML, -1)
	if len(matches) < 35 {
		t.Fatalf("expected >= 35 local /assets/ links in index.html, got %d", len(matches))
	}

	seen := map[string]bool{}
	for _, m := range matches {
		assetURL := m[1]
		if seen[assetURL] {
			continue
		}
		seen[assetURL] = true

		req := httptest.NewRequest(http.MethodGet, assetURL, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s returned %d, expected 200", assetURL, rec.Code)
		}
		b, _ := io.ReadAll(rec.Result().Body)
		if len(b) == 0 {
			t.Fatalf("GET %s returned empty body", assetURL)
		}
		ct := rec.Header().Get("Content-Type")
		if strings.HasSuffix(assetURL, ".css") && !strings.Contains(ct, "text/css") {
			t.Fatalf("GET %s expected text/css Content-Type, got %q", assetURL, ct)
		}
		if strings.HasSuffix(assetURL, ".js") && !strings.Contains(ct, "javascript") {
			t.Fatalf("GET %s expected javascript Content-Type, got %q", assetURL, ct)
		}
	}
}
