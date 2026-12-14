package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unjess-daemon/internal/frontier"
)

// handleWebProxy proxies external websites for iframe rendering, stripping X-Frame-Options
// and CSP frame-ancestors, rewriting base href, and injecting a navigation bridge.
func (s *Server) handleWebProxy(w http.ResponseWriter, r *http.Request) {
	targetURL := strings.TrimSpace(r.URL.Query().Get("url"))
	if targetURL == "" {
		http.Error(w, "Missing 'url' query parameter", http.StatusBadRequest)
		return
	}
	if !strings.HasPrefix(targetURL, "http://") && !strings.HasPrefix(targetURL, "https://") {
		targetURL = "https://" + targetURL
	}

	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, targetURL, nil)
	if err != nil {
		http.Error(w, fmt.Sprintf("Invalid target URL: %v", err), http.StatusBadRequest)
		return
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,*/*;q=0.8")

	client := &http.Client{
		Timeout: 20 * time.Second,
	}

	resp, err := client.Do(req)
	if err != nil {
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
	}

	for k, vv := range resp.Header {
		if omittedHeaders[strings.ToLower(k)] {
			continue
		}
		for _, v := range vv {
			w.Header().Add(k, v)
		}
	}
	w.Header().Set("Access-Control-Allow-Origin", "*")

	contentType := resp.Header.Get("Content-Type")
	if strings.Contains(strings.ToLower(contentType), "text/html") {
		bodyBytes, err := io.ReadAll(resp.Body)
		if err != nil {
			http.Error(w, fmt.Sprintf("Failed to read response: %v", err), http.StatusBadGateway)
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
	_, _ = io.Copy(w, resp.Body)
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
