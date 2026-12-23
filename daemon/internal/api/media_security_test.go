package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRawFileRangeStreaming(t *testing.T) {
	srv, ws := setupTestServer(t)
	defer os.RemoveAll(ws)

	// Write a binary sample with deterministic byte pattern.
	payload := make([]byte, 4096)
	for i := range payload {
		payload[i] = byte(i % 251)
	}
	videoPath := filepath.Join(ws, "sample.mp4")
	if err := os.WriteFile(videoPath, payload, 0644); err != nil {
		t.Fatalf("write sample.mp4: %v", err)
	}

	handler := srv.corsMiddleware(srv.authMiddleware(srv.Routes()))

	// Full request advertises byte ranges and explicit video/mp4 MIME.
	reqFull := httptest.NewRequest(http.MethodGet, "/api/harness/raw?workspace="+url.QueryEscape(ws)+"&path=sample.mp4", nil)
	reqFull.RemoteAddr = "127.0.0.1:50001"
	recFull := httptest.NewRecorder()
	handler.ServeHTTP(recFull, reqFull)

	if recFull.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", recFull.Code)
	}
	if recFull.Header().Get("Accept-Ranges") != "bytes" {
		t.Errorf("expected Accept-Ranges: bytes, got %q", recFull.Header().Get("Accept-Ranges"))
	}
	if ct := recFull.Header().Get("Content-Type"); ct != "video/mp4" {
		t.Errorf("expected video/mp4, got %q", ct)
	}
	if recFull.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("expected X-Content-Type-Options: nosniff")
	}

	// Partial Range request returns 206 Partial Content with exact slice.
	reqRange := httptest.NewRequest(http.MethodGet, "/api/harness/raw?workspace="+url.QueryEscape(ws)+"&path=sample.mp4", nil)
	reqRange.RemoteAddr = "127.0.0.1:50001"
	reqRange.Header.Set("Range", "bytes=100-199")
	recRange := httptest.NewRecorder()
	handler.ServeHTTP(recRange, reqRange)

	if recRange.Code != http.StatusPartialContent {
		t.Fatalf("expected 206 Partial Content, got %d", recRange.Code)
	}
	if cr := recRange.Header().Get("Content-Range"); cr != "bytes 100-199/4096" {
		t.Errorf("expected Content-Range bytes 100-199/4096, got %q", cr)
	}
	if !bytes.Equal(recRange.Body.Bytes(), payload[100:200]) {
		t.Errorf("partial range body mismatch")
	}
}

func TestMediaMimeTypes(t *testing.T) {
	cases := map[string]string{
		"clip.mp4":   "video/mp4",
		"clip.webm":  "video/webm",
		"master.mov": "video/quicktime",
		"movie.mkv":  "video/x-matroska",
		"old.avi":    "video/x-msvideo",
		"alt.m4v":    "video/x-m4v",
		"song.mp3":   "audio/mpeg",
		"sfx.wav":    "audio/wav",
		"loss.flac":  "audio/flac",
		"voice.ogg":  "audio/ogg",
		"note.m4a":   "audio/mp4",
		"doc.pdf":    "application/pdf",
		"icon.svg":   "image/svg+xml",
		"pic.webp":   "image/webp",
		"pic.avif":   "image/avif",
	}
	for name, want := range cases {
		if got := getMimeType(name, nil); got != want {
			t.Errorf("getMimeType(%q) = %q, want %q", name, got, want)
		}
	}
	// Unknown extension containing HTML must NOT sniff as text/html.
	if got := getMimeType("blob.bin", []byte("<html><script>alert(1)</script></html>")); strings.Contains(strings.ToLower(got), "html") {
		t.Errorf("expected unknown extension not to sniff as HTML, got %q", got)
	}
}

func TestRawActiveTypesNoSniffAndSandbox(t *testing.T) {
	srv, ws := setupTestServer(t)
	defer os.RemoveAll(ws)

	_ = os.WriteFile(filepath.Join(ws, "evil.html"), []byte("<script>fetch('/api/harness/exec')</script>"), 0644)
	_ = os.WriteFile(filepath.Join(ws, "pic.svg"), []byte("<svg onload='alert(1)'></svg>"), 0644)
	_ = os.WriteFile(filepath.Join(ws, "script.js"), []byte("alert(1)"), 0644)

	handler := srv.corsMiddleware(srv.authMiddleware(srv.Routes()))

	// .html gets nosniff + opaque sandbox CSP without allow-same-origin
	reqHTML := httptest.NewRequest(http.MethodGet, "/api/harness/raw?workspace="+url.QueryEscape(ws)+"&path=evil.html", nil)
	reqHTML.RemoteAddr = "127.0.0.1:50001"
	recHTML := httptest.NewRecorder()
	handler.ServeHTTP(recHTML, reqHTML)
	if recHTML.Code != http.StatusOK {
		t.Fatalf("html status %d", recHTML.Code)
	}
	if recHTML.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("expected nosniff on .html")
	}
	cspHTML := recHTML.Header().Get("Content-Security-Policy")
	if !strings.Contains(cspHTML, "sandbox") || strings.Contains(cspHTML, "allow-same-origin") {
		t.Errorf("unexpected .html CSP: %q", cspHTML)
	}

	// .svg gets nosniff + strict sandbox CSP without allow-scripts or allow-same-origin
	reqSVG := httptest.NewRequest(http.MethodGet, "/api/harness/raw?workspace="+url.QueryEscape(ws)+"&path=pic.svg", nil)
	reqSVG.RemoteAddr = "127.0.0.1:50001"
	recSVG := httptest.NewRecorder()
	handler.ServeHTTP(recSVG, reqSVG)
	if recSVG.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("expected nosniff on .svg")
	}
	cspSVG := recSVG.Header().Get("Content-Security-Policy")
	if cspSVG != "sandbox" {
		t.Errorf("expected strict sandbox CSP on .svg, got %q", cspSVG)
	}

	// .js gets nosniff + Content-Disposition: attachment
	reqJS := httptest.NewRequest(http.MethodGet, "/api/harness/raw?workspace="+url.QueryEscape(ws)+"&path=script.js", nil)
	reqJS.RemoteAddr = "127.0.0.1:50001"
	recJS := httptest.NewRecorder()
	handler.ServeHTTP(recJS, reqJS)
	if recJS.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("expected nosniff on .js")
	}
	if cd := recJS.Header().Get("Content-Disposition"); !strings.HasPrefix(cd, "attachment") {
		t.Errorf("expected attachment Content-Disposition on .js, got %q", cd)
	}

	// Missing file returns plain text, never reflected HTML
	reqMissing := httptest.NewRequest(http.MethodGet, "/api/harness/raw?workspace="+url.QueryEscape(ws)+"&path="+url.QueryEscape("<script>alert(1)</script>"), nil)
	reqMissing.RemoteAddr = "127.0.0.1:50001"
	recMissing := httptest.NewRecorder()
	handler.ServeHTTP(recMissing, reqMissing)
	if !strings.HasPrefix(recMissing.Header().Get("Content-Type"), "text/plain") {
		t.Errorf("expected text/plain error response, got %q", recMissing.Header().Get("Content-Type"))
	}
	if strings.Contains(recMissing.Body.String(), "<script>") {
		t.Errorf("reflected XSS detected in missing file error body")
	}
}

func TestFileInfoEndpointAndMetaQuery(t *testing.T) {
	srv, ws := setupTestServer(t)
	defer os.RemoveAll(ws)

	movPath := filepath.Join(ws, "intro_prores.mov")
	_ = os.WriteFile(movPath, []byte("fake-prores-bytes"), 0644)
	mp4Path := filepath.Join(ws, "preview.mp4")
	_ = os.WriteFile(mp4Path, []byte("fake-mp4"), 0644)

	outsideDir := t.TempDir()
	outsideMov := filepath.Join(outsideDir, "render.mov")
	_ = os.WriteFile(outsideMov, []byte("external-mov"), 0644)

	handler := srv.corsMiddleware(srv.authMiddleware(srv.Routes()))

	// 1. ProRes .mov in workspace via /api/harness/file-info
	reqMov := httptest.NewRequest(http.MethodGet, "/api/harness/file-info?workspace="+url.QueryEscape(ws)+"&path=intro_prores.mov", nil)
	reqMov.RemoteAddr = "127.0.0.1:50001"
	recMov := httptest.NewRecorder()
	handler.ServeHTTP(recMov, reqMov)
	if recMov.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", recMov.Code, recMov.Body.String())
	}
	var info map[string]any
	_ = json.NewDecoder(recMov.Body).Decode(&info)
	if info["exists"] != true || info["is_video"] != true || info["browser_playable"] != false || info["mime"] != "video/quicktime" || info["in_workspace"] != true {
		t.Fatalf("unexpected .mov metadata: %+v", info)
	}

	// 2. .mp4 via /api/harness/raw?meta=1
	reqMP4 := httptest.NewRequest(http.MethodGet, "/api/harness/raw?workspace="+url.QueryEscape(ws)+"&path=preview.mp4&meta=1", nil)
	reqMP4.RemoteAddr = "127.0.0.1:50001"
	recMP4 := httptest.NewRecorder()
	handler.ServeHTTP(recMP4, reqMP4)
	if recMP4.Code != http.StatusOK {
		t.Fatalf("expected 200 from raw?meta=1, got %d", recMP4.Code)
	}
	var mp4Info map[string]any
	_ = json.NewDecoder(recMP4.Body).Decode(&mp4Info)
	if mp4Info["is_video"] != true || mp4Info["browser_playable"] != true || mp4Info["mime"] != "video/mp4" {
		t.Fatalf("unexpected .mp4 metadata: %+v", mp4Info)
	}

	// 3. Outside-workspace absolute path allowed for loopback metadata only (non-strict)
	reqExtLocal := httptest.NewRequest(http.MethodGet, "/api/harness/file-info?workspace="+url.QueryEscape(ws)+"&path="+url.QueryEscape(outsideMov), nil)
	reqExtLocal.RemoteAddr = "127.0.0.1:50001"
	recExtLocal := httptest.NewRecorder()
	handler.ServeHTTP(recExtLocal, reqExtLocal)
	if recExtLocal.Code != http.StatusOK {
		t.Fatalf("expected 200 for loopback external metadata, got %d: %s", recExtLocal.Code, recExtLocal.Body.String())
	}
	var extInfo map[string]any
	_ = json.NewDecoder(recExtLocal.Body).Decode(&extInfo)
	if extInfo["in_workspace"] != false || extInfo["browser_playable"] != false {
		t.Fatalf("unexpected external metadata: %+v", extInfo)
	}

	// 4. Outside-workspace absolute path rejected for remote clients
	reqExtRemote := httptest.NewRequest(http.MethodGet, "/api/harness/file-info?workspace="+url.QueryEscape(ws)+"&path="+url.QueryEscape(outsideMov), nil)
	reqExtRemote.RemoteAddr = "192.168.1.44:50001"
	recExtRemote := httptest.NewRecorder()
	handler.ServeHTTP(recExtRemote, reqExtRemote)
	if recExtRemote.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for remote external file-info, got %d", recExtRemote.Code)
	}

	// 5. Missing file returns exists:false
	reqMiss := httptest.NewRequest(http.MethodGet, "/api/harness/file-info?workspace="+url.QueryEscape(ws)+"&path=nope.mp4", nil)
	reqMiss.RemoteAddr = "127.0.0.1:50001"
	recMiss := httptest.NewRecorder()
	handler.ServeHTTP(recMiss, reqMiss)
	if recMiss.Code != http.StatusOK {
		t.Fatalf("expected 200 for missing file-info, got %d", recMiss.Code)
	}
	var missInfo map[string]any
	_ = json.NewDecoder(recMiss.Body).Decode(&missInfo)
	if missInfo["exists"] != false {
		t.Fatalf("expected exists:false, got %+v", missInfo)
	}
}

func TestDeleteWorkspaceRootRejected(t *testing.T) {
	srv, ws := setupTestServer(t)
	defer os.RemoveAll(ws)

	keepFile := filepath.Join(ws, "keep.txt")
	_ = os.WriteFile(keepFile, []byte("safe"), 0644)

	handler := srv.corsMiddleware(srv.authMiddleware(srv.Routes()))

	for _, bad := range []string{".", "./", "", "/", ws} {
		req := httptest.NewRequest(http.MethodDelete, "/api/harness/file?workspace="+url.QueryEscape(ws)+"&path="+url.QueryEscape(bad), nil)
		req.RemoteAddr = "127.0.0.1:50001"
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("DELETE path=%q expected 400, got %d (%s)", bad, rec.Code, rec.Body.String())
		}
	}
	// JSON body variant with path="."
	body, _ := json.Marshal(map[string]any{"workspace": ws, "path": "."})
	reqBody := httptest.NewRequest(http.MethodDelete, "/api/harness/file", bytes.NewReader(body))
	reqBody.RemoteAddr = "127.0.0.1:50001"
	recBody := httptest.NewRecorder()
	handler.ServeHTTP(recBody, reqBody)
	if recBody.Code != http.StatusBadRequest {
		t.Errorf("DELETE body path='.' expected 400, got %d", recBody.Code)
	}

	if _, err := os.Stat(keepFile); err != nil {
		t.Fatalf("workspace file must remain intact: %v", err)
	}
}

func TestSymlinkEscapeRejected(t *testing.T) {
	srv, ws := setupTestServer(t)
	defer os.RemoveAll(ws)

	outsideDir := t.TempDir()
	secretFile := filepath.Join(outsideDir, "secret.txt")
	_ = os.WriteFile(secretFile, []byte("TOP_SECRET"), 0644)

	linkPath := filepath.Join(ws, "escape.txt")
	if err := os.Symlink(secretFile, linkPath); err != nil {
		t.Skipf("symlink creation unavailable on this OS/privilege level: %v", err)
	}

	handler := srv.corsMiddleware(srv.authMiddleware(srv.Routes()))

	// Read
	reqRead := httptest.NewRequest(http.MethodGet, "/api/harness/file?workspace="+url.QueryEscape(ws)+"&path=escape.txt", nil)
	reqRead.RemoteAddr = "127.0.0.1:50001"
	recRead := httptest.NewRecorder()
	handler.ServeHTTP(recRead, reqRead)
	if recRead.Code != http.StatusForbidden {
		t.Errorf("expected 403 reading symlink escape, got %d", recRead.Code)
	}

	// Raw
	reqRaw := httptest.NewRequest(http.MethodGet, "/api/harness/raw?workspace="+url.QueryEscape(ws)+"&path=escape.txt", nil)
	reqRaw.RemoteAddr = "127.0.0.1:50001"
	recRaw := httptest.NewRecorder()
	handler.ServeHTTP(recRaw, reqRaw)
	if recRaw.Code != http.StatusForbidden {
		t.Errorf("expected 403 raw symlink escape, got %d", recRaw.Code)
	}

	// Write
	wb, _ := json.Marshal(map[string]any{"workspace": ws, "path": "escape.txt", "content": "pwned"})
	reqWrite := httptest.NewRequest(http.MethodPost, "/api/harness/file", bytes.NewReader(wb))
	reqWrite.RemoteAddr = "127.0.0.1:50001"
	recWrite := httptest.NewRecorder()
	handler.ServeHTTP(recWrite, reqWrite)
	if recWrite.Code != http.StatusForbidden {
		t.Errorf("expected 403 writing symlink escape, got %d", recWrite.Code)
	}

	// Delete
	reqDel := httptest.NewRequest(http.MethodDelete, "/api/harness/file?workspace="+url.QueryEscape(ws)+"&path=escape.txt", nil)
	reqDel.RemoteAddr = "127.0.0.1:50001"
	recDel := httptest.NewRecorder()
	handler.ServeHTTP(recDel, reqDel)
	if recDel.Code != http.StatusForbidden {
		t.Errorf("expected 403 deleting symlink escape, got %d", recDel.Code)
	}

	// Ensure outside target untouched
	data, _ := os.ReadFile(secretFile)
	if string(data) != "TOP_SECRET" {
		t.Fatalf("outside secret file was modified: %q", string(data))
	}
}

func TestAuthEnforcementOnRawProxyAndExec(t *testing.T) {
	srv, ws := setupTestServer(t)
	defer os.RemoveAll(ws)

	_ = os.WriteFile(filepath.Join(ws, "note.txt"), []byte("private"), 0644)

	handler := srv.corsMiddleware(srv.authMiddleware(srv.Routes()))

	// 1. With PIN auth disabled, remote /api/harness/exec MUST be rejected (403).
	execBody, _ := json.Marshal(map[string]any{"workspace": ws, "command": "echo hi"})
	reqExecNoPinCfg := httptest.NewRequest(http.MethodPost, "/api/harness/exec", bytes.NewReader(execBody))
	reqExecNoPinCfg.RemoteAddr = "192.168.1.50:5555"
	recExecNoPinCfg := httptest.NewRecorder()
	handler.ServeHTTP(recExecNoPinCfg, reqExecNoPinCfg)
	if recExecNoPinCfg.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for remote /exec with PIN disabled, got %d: %s", recExecNoPinCfg.Code, recExecNoPinCfg.Body.String())
	}

	// 2. Enable PIN auth -> /raw, /web-proxy, /file-info, /exec require auth from remote.
	srv.Settings.EnablePinAuth = true
	srv.Settings.MobilePin = "9182"

	for _, ep := range []struct {
		method string
		path   string
		body   io.Reader
	}{
		{http.MethodGet, "/api/harness/raw?workspace=" + url.QueryEscape(ws) + "&path=note.txt", nil},
		{http.MethodGet, "/api/harness/file-info?workspace=" + url.QueryEscape(ws) + "&path=note.txt", nil},
		{http.MethodGet, "/api/harness/web-proxy?url=https://example.com", nil},
		{http.MethodPost, "/api/harness/exec", bytes.NewReader(execBody)},
	} {
		req := httptest.NewRequest(ep.method, ep.path, ep.body)
		req.RemoteAddr = "192.168.1.50:5555"
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("expected 401 unauthenticated remote %s %s, got %d", ep.method, ep.path, rec.Code)
		}
	}

	// 3. Valid X-Pin issues HttpOnly session cookie that unlocks /raw for <img>/<video>.
	reqAuth := httptest.NewRequest(http.MethodGet, "/api/harness/state", nil)
	reqAuth.RemoteAddr = "192.168.1.50:5555"
	reqAuth.Header.Set("X-Pin", "9182")
	recAuth := httptest.NewRecorder()
	handler.ServeHTTP(recAuth, reqAuth)
	if recAuth.Code != http.StatusOK {
		t.Fatalf("expected 200 with X-Pin, got %d", recAuth.Code)
	}
	var sessionCookie *http.Cookie
	for _, c := range recAuth.Result().Cookies() {
		if c.Name == sessionCookieName {
			sessionCookie = c
		}
	}
	if sessionCookie == nil || !sessionCookie.HttpOnly {
		t.Fatalf("expected HttpOnly %s cookie after valid X-Pin", sessionCookieName)
	}

	reqRawCookie := httptest.NewRequest(http.MethodGet, "/api/harness/raw?workspace="+url.QueryEscape(ws)+"&path=note.txt", nil)
	reqRawCookie.RemoteAddr = "192.168.1.50:5555"
	reqRawCookie.AddCookie(sessionCookie)
	recRawCookie := httptest.NewRecorder()
	handler.ServeHTTP(recRawCookie, reqRawCookie)
	if recRawCookie.Code != http.StatusOK || recRawCookie.Body.String() != "private" {
		t.Fatalf("expected 200 with session cookie on /raw, got %d (%q)", recRawCookie.Code, recRawCookie.Body.String())
	}

	// 4. Loopback bypasses PIN on /raw.
	reqLoop := httptest.NewRequest(http.MethodGet, "/api/harness/raw?workspace="+url.QueryEscape(ws)+"&path=note.txt", nil)
	reqLoop.RemoteAddr = "127.0.0.1:5555"
	recLoop := httptest.NewRecorder()
	handler.ServeHTTP(recLoop, reqLoop)
	if recLoop.Code != http.StatusOK {
		t.Fatalf("expected 200 for loopback /raw without PIN, got %d", recLoop.Code)
	}
}

func TestCORSHardenedOnAllInterfaces(t *testing.T) {
	srv, ws := setupTestServer(t)
	defer os.RemoveAll(ws)
	srv.Host = "0.0.0.0"

	handler := srv.corsMiddleware(srv.Routes())

	// 1. Evil internet origin MUST be rejected even when bound to 0.0.0.0
	reqEvil := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	reqEvil.Host = "127.0.0.1:9757"
	reqEvil.Header.Set("Origin", "https://evil.example")
	recEvil := httptest.NewRecorder()
	handler.ServeHTTP(recEvil, reqEvil)
	if recEvil.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for https://evil.example on 0.0.0.0 bind, got %d", recEvil.Code)
	}

	// 2. Opaque sandbox origin 'null' MUST be rejected
	reqNull := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	reqNull.Host = "127.0.0.1:9757"
	reqNull.Header.Set("Origin", "null")
	recNull := httptest.NewRecorder()
	handler.ServeHTTP(recNull, reqNull)
	if recNull.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for Origin: null, got %d", recNull.Code)
	}

	// 3. Same-host private LAN / Tailscale Mobile Companion origin MUST be allowed
	for _, tc := range []struct {
		host   string
		origin string
	}{
		{"192.168.1.50:9757", "http://192.168.1.50:9757"},
		{"100.64.0.5:9757", "http://100.64.0.5:9757"},
		{"my-pc.tail1234.ts.net", "https://my-pc.tail1234.ts.net"},
		{"127.0.0.1:9757", "http://localhost:9757"},
	} {
		req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
		req.Host = tc.host
		req.Header.Set("Origin", tc.origin)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("expected 200 for host=%s origin=%s, got %d", tc.host, tc.origin, rec.Code)
		}
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != tc.origin {
			t.Errorf("expected ACAO=%s, got %q", tc.origin, got)
		}
	}

	// 4. DNS rebinding style public domain same-host MUST be rejected
	reqRebind := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	reqRebind.Host = "evil.example:9757"
	reqRebind.Header.Set("Origin", "http://evil.example:9757")
	recRebind := httptest.NewRecorder()
	handler.ServeHTTP(recRebind, reqRebind)
	if recRebind.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for DNS rebinding origin, got %d", recRebind.Code)
	}
}

func TestWebProxySSRFBlocked(t *testing.T) {
	srv, ws := setupTestServer(t)
	defer os.RemoveAll(ws)

	handler := srv.corsMiddleware(srv.authMiddleware(srv.Routes()))

	blocked := []string{
		"http://169.254.169.254/latest/meta-data/",
		"http://10.0.0.1/admin",
		"http://192.168.1.1/",
		"http://172.16.0.1/",
		"http://127.0.0.1:9757/api/studio/settings",
		"http://localhost:9757/api/studio/settings",
		"http://[::1]:9757/",
		"http://[::ffff:127.0.0.1]:9757/",
		"http://100.64.0.1/",
		"http://metadata.google.internal/computeMetadata/v1/",
		"file:///etc/passwd",
	}
	for _, target := range blocked {
		req := httptest.NewRequest(http.MethodGet, "/api/harness/web-proxy?url="+url.QueryEscape(target), nil)
		req.RemoteAddr = "127.0.0.1:50001"
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("expected 403 SSRF block for %q, got %d (%s)", target, rec.Code, rec.Body.String())
		}
	}

	// Redirect to metadata IP must also be blocked.
	srvRedirect := newSSRFProtectedProxyClient()
	err := srvRedirect.CheckRedirect(
		httptest.NewRequest(http.MethodGet, "http://169.254.169.254/latest/meta-data/", nil),
		[]*http.Request{httptest.NewRequest(http.MethodGet, "https://example.com", nil)},
	)
	if err == nil {
		t.Fatalf("expected redirect to 169.254.169.254 to be blocked")
	}

	// Oversized HTML body must fail closed with 502.
	srv.webProxyClient = &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/html"}},
				Body:       io.NopCloser(bytes.NewReader(bytes.Repeat([]byte("A"), maxWebProxyHTMLBytes+10))),
				Request:    req,
			}, nil
		}),
	}
	reqBig := httptest.NewRequest(http.MethodGet, "/api/harness/web-proxy?url=https://big.example/", nil)
	reqBig.RemoteAddr = "127.0.0.1:50001"
	recBig := httptest.NewRecorder()
	handler.ServeHTTP(recBig, reqBig)
	if recBig.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 for oversized HTML body, got %d", recBig.Code)
	}
}
