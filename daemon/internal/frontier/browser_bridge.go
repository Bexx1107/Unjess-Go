package frontier

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const nativeBridgeStaleThreshold = 60 * time.Second

// nativeBrowserBridgeState tracks the active Rust Desktop child WebView2 sidebar browser bridge.
type nativeBrowserBridgeState struct {
	mu           sync.RWMutex
	bridgeURL    string
	token        string
	pid          int
	currentURL   string
	currentTitle string
	lastSeen     time.Time
}

var nativeBridge nativeBrowserBridgeState

// RegisterNativeBrowserBridge registers or refreshes the heartbeat for the Desktop Native WebView2 Sidebar Browser.
func RegisterNativeBrowserBridge(bridgeURL, token string, pid int, currentURL, currentTitle string) error {
	bridgeURL = strings.TrimRight(strings.TrimSpace(bridgeURL), "/")
	if bridgeURL == "" {
		nativeBridge.mu.Lock()
		nativeBridge.bridgeURL = ""
		nativeBridge.token = ""
		nativeBridge.lastSeen = time.Time{}
		nativeBridge.mu.Unlock()
		return nil
	}
	u, err := url.Parse(bridgeURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("invalid bridge_url %q", bridgeURL)
	}
	host := strings.ToLower(u.Hostname())
	if host != "127.0.0.1" && host != "localhost" && host != "::1" {
		return errors.New("native browser bridge must bind to loopback (127.0.0.1/localhost)")
	}
	nativeBridge.mu.Lock()
	nativeBridge.bridgeURL = bridgeURL
	nativeBridge.token = strings.TrimSpace(token)
	nativeBridge.pid = pid
	if currentURL != "" {
		nativeBridge.currentURL = currentURL
	}
	if currentTitle != "" {
		nativeBridge.currentTitle = currentTitle
	}
	nativeBridge.lastSeen = time.Now()
	nativeBridge.mu.Unlock()
	return nil
}

// GetNativeBrowserBridgeStatus returns live status metadata for the Desktop Native WebView2 Sidebar Browser.
func GetNativeBrowserBridgeStatus() map[string]any {
	nativeBridge.mu.RLock()
	bURL := nativeBridge.bridgeURL
	tok := nativeBridge.token
	pid := nativeBridge.pid
	curURL := nativeBridge.currentURL
	curTitle := nativeBridge.currentTitle
	lastSeen := nativeBridge.lastSeen
	nativeBridge.mu.RUnlock()

	connected := bURL != "" && !lastSeen.IsZero() && time.Since(lastSeen) <= nativeBridgeStaleThreshold
	if connected {
		req, err := http.NewRequest(http.MethodGet, bURL+"/health", nil)
		if err == nil {
			if tok != "" {
				req.Header.Set("X-Bridge-Token", tok)
			}
			client := http.Client{Timeout: 500 * time.Millisecond}
			if resp, rErr := client.Do(req); rErr == nil {
				var h struct {
					OK    bool   `json:"ok"`
					URL   string `json:"url"`
					Title string `json:"title"`
				}
				_ = json.NewDecoder(resp.Body).Decode(&h)
				_ = resp.Body.Close()
				connected = resp.StatusCode == http.StatusOK && h.OK
				if h.URL != "" {
					curURL = h.URL
				}
				if h.Title != "" {
					curTitle = h.Title
				}
			} else {
				connected = false
			}
		}
	}
	return map[string]any{
		"connected": connected,
		"pid":       pid,
		"url":       curURL,
		"title":     curTitle,
	}
}

func isBridgeTimeoutOrCancel(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return true
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return true
	}
	return false
}

func getActiveNativeBridge() (string, string, bool, string) {
	nativeBridge.mu.RLock()
	bURL := nativeBridge.bridgeURL
	tok := nativeBridge.token
	lastSeen := nativeBridge.lastSeen
	nativeBridge.mu.RUnlock()
	if bURL == "" || lastSeen.IsZero() {
		return "", "", false, "desktop bridge not connected"
	}
	if time.Since(lastSeen) > nativeBridgeStaleThreshold {
		return "", "", false, fmt.Sprintf("heartbeat stale (>%ds)", int(nativeBridgeStaleThreshold/time.Second))
	}
	return bURL, tok, true, ""
}

func executeViaNativeBridge(ctx context.Context, wsPath string, opts BrowserUseOptions) (*BrowserUseResult, bool, string, error) {
	bURL, tok, ok, reason := getActiveNativeBridge()
	if !ok {
		return nil, false, reason, nil
	}

	payload, err := json.Marshal(opts)
	if err != nil {
		return nil, true, "", err
	}

	reqCtx, cancel := context.WithTimeout(ctx, 28*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, bURL+"/action", bytes.NewReader(payload))
	if err != nil {
		return nil, false, fmt.Sprintf("invalid bridge request: %v", err), nil
	}
	req.Header.Set("Content-Type", "application/json")
	if tok != "" {
		req.Header.Set("X-Bridge-Token", tok)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		// Never invalidate a live Desktop bridge on slow-page timeouts or caller cancellation.
		if isBridgeTimeoutOrCancel(err) || reqCtx.Err() != nil {
			return nil, true, "", fmt.Errorf("native sidebar browser request timed out: %w", err)
		}
		// Genuine transport failure (e.g., connection refused / EOF); Desktop window likely closed.
		nativeBridge.mu.Lock()
		if nativeBridge.bridgeURL == bURL {
			nativeBridge.lastSeen = time.Time{}
		}
		nativeBridge.mu.Unlock()
		return nil, false, "bridge unreachable", nil
	}
	defer resp.Body.Close()

	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 25*1024*1024))
	if err != nil {
		return nil, true, "", fmt.Errorf("failed reading native browser bridge response: %w", err)
	}

	var bridgeResp struct {
		OK                  bool                 `json:"ok"`
		Title               string               `json:"title"`
		URL                 string               `json:"url"`
		ActionSummary       string               `json:"action_summary"`
		Elements            []InteractiveElement `json:"elements"`
		PageText            string               `json:"page_text"`
		EvalOutput          string               `json:"eval_output"`
		ScreenshotPNGBase64 string               `json:"screenshot_png_base64"`
		Error               string               `json:"error"`
	}
	if err := json.Unmarshal(bodyBytes, &bridgeResp); err != nil {
		return nil, true, "", fmt.Errorf("invalid JSON from native browser bridge: %w", err)
	}
	if !bridgeResp.OK && bridgeResp.Error != "" {
		return nil, true, "", errors.New(bridgeResp.Error)
	}

	nativeBridge.mu.Lock()
	nativeBridge.lastSeen = time.Now()
	if bridgeResp.URL != "" {
		nativeBridge.currentURL = bridgeResp.URL
	}
	if bridgeResp.Title != "" {
		nativeBridge.currentTitle = bridgeResp.Title
	}
	nativeBridge.mu.Unlock()

	res := &BrowserUseResult{
		Engine:        "native-webview2",
		Title:         bridgeResp.Title,
		URL:           bridgeResp.URL,
		ActionSummary: bridgeResp.ActionSummary,
		Elements:      bridgeResp.Elements,
		PageText:      bridgeResp.PageText,
		EvalOutput:    bridgeResp.EvalOutput,
	}

	if bridgeResp.ScreenshotPNGBase64 != "" {
		if pngBytes, decErr := base64.StdEncoding.DecodeString(bridgeResp.ScreenshotPNGBase64); decErr == nil && len(pngBytes) > 0 {
			screenshotsDir := filepath.Join(wsPath, ".unjess", "screenshots")
			if wsPath == "" || strings.HasPrefix(wsPath, ".") {
				screenshotsDir = filepath.Join(os.TempDir(), "unjess_screenshots")
			}
			_ = os.MkdirAll(screenshotsDir, 0755)
			ssPath := filepath.Join(screenshotsDir, fmt.Sprintf("browser_use_%d.png", time.Now().UnixNano()))
			if writeErr := os.WriteFile(ssPath, pngBytes, 0600); writeErr == nil {
				res.ScreenshotPath = ssPath
				if dataURI, _, imgW, imgH, _, optSz, optErr := LoadAndOptimizeImageForVision(ssPath, 1568); optErr == nil && dataURI != "" {
					res.VisionDataURI = dataURI
					res.VisionReport = fmt.Sprintf("Native WebView2 Set-of-Mark screenshot (%dx%d, %d KB)", imgW, imgH, optSz/1024)
				}
			}
		}
	}

	buildFormattedState(res)
	return res, true, "", nil
}
