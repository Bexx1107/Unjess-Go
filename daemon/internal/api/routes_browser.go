package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"
	"unjess-daemon/internal/frontier"
)

const (
	maxWebProxyHTMLBytes  = 10 * 1024 * 1024
	maxWebProxyAssetBytes = 25 * 1024 * 1024
	maxWebProxyRedirects  = 5
)

var errSSRFBlocked = errors.New("blocked by SSRF protection")

func isBlockedProxyIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if ip4 := ip.To4(); ip4 != nil {
		ip = ip4
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() ||
		ip.IsInterfaceLocalMulticast() {
		return true
	}
	if ip4 := ip.To4(); ip4 != nil {
		if ip4[0] == 0 {
			return true
		}
		// CGNAT / Tailscale 100.64.0.0/10
		if ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127 {
			return true
		}
		// Benchmarking 198.18.0.0/15
		if ip4[0] == 198 && (ip4[1] == 18 || ip4[1] == 19) {
			return true
		}
		return false
	}
	// IPv6 ULA fc00::/7
	if ip6 := ip.To16(); ip6 != nil && (ip6[0]&0xfe) == 0xfc {
		return true
	}
	return false
}

func validateProxyURL(u *url.URL) error {
	if u == nil {
		return fmt.Errorf("%w: empty URL", errSSRFBlocked)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("%w: unsupported scheme %q", errSSRFBlocked, u.Scheme)
	}
	host := strings.ToLower(strings.Trim(u.Hostname(), "[]"))
	if host == "" {
		return fmt.Errorf("%w: missing hostname", errSSRFBlocked)
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") ||
		host == "metadata.google.internal" || host == "metadata.goog" {
		return fmt.Errorf("%w: forbidden host %q", errSSRFBlocked, host)
	}
	if ip := net.ParseIP(host); ip != nil && isBlockedProxyIP(ip) {
		return fmt.Errorf("%w: forbidden IP %s", errSSRFBlocked, ip.String())
	}
	return nil
}

func newSSRFProtectedProxyClient() *http.Client {
	dialer := &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
		Control: func(network, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return fmt.Errorf("%w: invalid dial address", errSSRFBlocked)
			}
			ip := net.ParseIP(strings.Trim(host, "[]"))
			if isBlockedProxyIP(ip) {
				return fmt.Errorf("%w: forbidden destination IP %s", errSSRFBlocked, host)
			}
			return nil
		},
	}
	transport := &http.Transport{
		Proxy:               nil,
		DialContext:         dialer.DialContext,
		TLSHandshakeTimeout: 10 * time.Second,
		MaxIdleConns:        16,
		IdleConnTimeout:     30 * time.Second,
	}
	return &http.Client{
		Timeout:   20 * time.Second,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxWebProxyRedirects {
				return fmt.Errorf("too many redirects (max %d)", maxWebProxyRedirects)
			}
			return validateProxyURL(req.URL)
		},
	}
}

// handleWebProxy proxies external websites for iframe rendering, stripping X-Frame-Options
// and CSP frame-ancestors, enforcing SSRF protection, bounding body reads, sandboxing the
// proxied document into an opaque origin, and injecting a navigation bridge.
func (s *Server) handleWebProxy(w http.ResponseWriter, r *http.Request) {
	targetURL := strings.TrimSpace(r.URL.Query().Get("url"))
	if targetURL == "" {
		http.Error(w, "Missing 'url' query parameter", http.StatusBadRequest)
		return
	}
	if !strings.Contains(targetURL, "://") {
		targetURL = "https://" + targetURL
	}
	parsedURL, err := url.Parse(targetURL)
	if err != nil {
		http.Error(w, fmt.Sprintf("Invalid target URL: %v", err), http.StatusBadRequest)
		return
	}
	if err := validateProxyURL(parsedURL); err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}

	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, parsedURL.String(), nil)
	if err != nil {
		http.Error(w, fmt.Sprintf("Invalid target URL: %v", err), http.StatusBadRequest)
		return
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,*/*;q=0.8")

	client := s.webProxyClient
	if client == nil {
		client = newSSRFProtectedProxyClient()
	}

	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, errSSRFBlocked) {
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
		http.Error(w, fmt.Sprintf("Failed to fetch target URL: %v", err), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	omittedHeaders := map[string]bool{
		"x-frame-options":                     true,
		"content-security-policy":             true,
		"content-security-policy-report-only": true,
		"cross-origin-opener-policy":          true,
		"cross-origin-embedder-policy":        true,
		"cross-origin-resource-policy":        true,
		"content-length":                      true,
		"content-encoding":                    true,
		"set-cookie":                          true,
		"set-cookie2":                         true,
		"access-control-allow-origin":         true,
	}

	for k, vv := range resp.Header {
		if omittedHeaders[strings.ToLower(k)] {
			continue
		}
		for _, v := range vv {
			w.Header().Add(k, v)
		}
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// Isolate proxied content in an opaque origin so third-party scripts cannot hit Unjess APIs.
	w.Header().Set("Content-Security-Policy", "sandbox allow-scripts allow-forms allow-popups")

	contentType := resp.Header.Get("Content-Type")
	if strings.Contains(strings.ToLower(contentType), "text/html") {
		bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxWebProxyHTMLBytes+1))
		if err != nil {
			http.Error(w, fmt.Sprintf("Failed to read response: %v", err), http.StatusBadGateway)
			return
		}
		if len(bodyBytes) > maxWebProxyHTMLBytes {
			http.Error(w, "Proxied HTML response exceeds maximum allowed size", http.StatusBadGateway)
			return
		}

		finalURL := resp.Request.URL
		baseHref := finalURL.Scheme + "://" + finalURL.Host + "/"

		bridgeScript := fmt.Sprintf(`<script>
(function() {
	function notifyParent() {
		try {
			window.parent.postMessage({
				type: "unjess-browser-nav",
				url: %q,
				title: document.title || ""
			}, "*");
		} catch(e) {}
	}
	if (document.readyState === "loading") {
		document.addEventListener("DOMContentLoaded", notifyParent);
	} else {
		notifyParent();
	}

	document.addEventListener("click", function(e) {
		var anchor = e.target.closest("a");
		if (!anchor) return;
		var href = anchor.getAttribute("href");
		if (!href || href.startsWith("#") || href.startsWith("javascript:")) return;
		try {
			var resolved = new URL(href, document.baseURI).href;
			if (resolved.startsWith("http://") || resolved.startsWith("https://")) {
				e.preventDefault();
				window.location.href = "/api/harness/web-proxy?url=" + encodeURIComponent(resolved);
			}
		} catch(err) {}
	}, true);

	document.addEventListener("submit", function(e) {
		var form = e.target;
		var method = (form.getAttribute("method") || "GET").toUpperCase();
		if (method === "GET") {
			try {
				var action = form.getAttribute("action") || "";
				var resolved = new URL(action, document.baseURI);
				var formData = new FormData(form);
				formData.forEach(function(val, key) {
					resolved.searchParams.set(key, val);
				});
				e.preventDefault();
				window.location.href = "/api/harness/web-proxy?url=" + encodeURIComponent(resolved.href);
			} catch(err) {}
		}
	}, true);
})();
</script>`, finalURL.String())

		htmlStr := string(bodyBytes)
		injection := fmt.Sprintf("<base href=%q>\n%s\n", baseHref, bridgeScript)

		lower := strings.ToLower(htmlStr)
		if headIdx := strings.Index(lower, "<head"); headIdx != -1 {
			if closeIdx := strings.Index(htmlStr[headIdx:], ">"); closeIdx != -1 {
				pos := headIdx + closeIdx + 1
				htmlStr = htmlStr[:pos] + "\n" + injection + htmlStr[pos:]
			} else {
				htmlStr = injection + htmlStr
			}
		} else {
			htmlStr = injection + htmlStr
		}

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write([]byte(htmlStr))
		return
	}

	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, io.LimitReader(resp.Body, maxWebProxyAssetBytes))
}

// handleBrowserAction executes interactive CDP browser automation actions.
func (s *Server) handleBrowserAction(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Workspace string `json:"workspace"`
		frontier.BrowserUseArgs
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil && err != io.EOF {
			writeError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
			return
		}
	}

	wsPath := strings.TrimSpace(body.Workspace)
	if wsPath == "" && s.Harness != nil {
		wsPath = s.Harness.ActiveWorkspace()
	}

	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()

	res, err := frontier.ExecuteBrowserUse(ctx, wsPath, body.BrowserUseArgs)
	errStr := ""
	if err != nil {
		errStr = err.Error()
	}

	visionDataURI := ""
	if res != nil {
		visionDataURI = res.VisionDataURI
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":          "ok",
		"result":          res,
		"vision_data_uri": visionDataURI,
		"error":           errStr,
	})
}

// handleRegisterNativeBrowserBridge registers the active Rust Desktop child WebView2 browser bridge.
func (s *Server) handleRegisterNativeBrowserBridge(w http.ResponseWriter, r *http.Request) {
	if !isLoopbackRemote(r) {
		writeError(w, http.StatusForbidden, "Native bridge registration is restricted to loopback")
		return
	}
	var body struct {
		BridgeURL string `json:"bridge_url"`
		Token     string `json:"token"`
		PID       int    `json:"pid"`
		URL       string `json:"url"`
		Title     string `json:"title"`
	}
	if r.Body != nil {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil && err != io.EOF {
			writeError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
			return
		}
	}
	if err := frontier.RegisterNativeBrowserBridge(body.BridgeURL, body.Token, body.PID, body.URL, body.Title); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

// handleGetNativeBrowserBridge returns the current status of the Desktop Native WebView2 Sidebar Browser.
func (s *Server) handleGetNativeBrowserBridge(w http.ResponseWriter, r *http.Request) {
	st := frontier.GetNativeBrowserBridgeStatus()
	st["status"] = "ok"
	writeJSON(w, http.StatusOK, st)
}
