package frontier

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	defaultBrowserIdleTimeout = 3 * time.Minute
	minBrowserReaperInterval  = 25 * time.Millisecond
	maxBrowserReaperInterval  = 15 * time.Second
)

// BrowserUseSession holds an active browser process and CDP WebSocket connection.
type BrowserUseSession struct {
	cmd        *exec.Cmd
	waitDone   chan error
	port       int
	profileDir string
	wsURL      string
	conn       *cdpConn
	headless   bool
	closed     bool
	lastUsed   time.Time
	mu         sync.Mutex // operation lock held by multi-step callers (browser_use, visual_qa, Close)
	stateMu    sync.Mutex // leaf lock protecting closed, lastUsed, conn, cmd, port (strict order: browserMu -> mu -> stateMu)
}

var (
	activeBrowserSession *BrowserUseSession
	browserMu            sync.Mutex

	browserIdleTimeout = defaultBrowserIdleTimeout
	browserIdleMu      sync.RWMutex

	browserReaperRunning bool
	browserReaperStop    chan struct{}
	browserReaperReset   = make(chan struct{}, 1)
)

// SetBrowserIdleTimeout configures how long an idle browser session stays alive before being reaped.
// Non-positive values reset the timeout to the default (3 minutes).
func SetBrowserIdleTimeout(d time.Duration) {
	if d <= 0 {
		d = defaultBrowserIdleTimeout
	}
	browserIdleMu.Lock()
	browserIdleTimeout = d
	browserIdleMu.Unlock()
	select {
	case browserReaperReset <- struct{}{}:
	default:
	}
}

// GetBrowserIdleTimeout returns the configured idle timeout for the singleton browser session.
func GetBrowserIdleTimeout() time.Duration {
	browserIdleMu.RLock()
	d := browserIdleTimeout
	browserIdleMu.RUnlock()
	if d <= 0 {
		return defaultBrowserIdleTimeout
	}
	return d
}

func browserReaperInterval(timeout time.Duration) time.Duration {
	interval := timeout / 4
	if interval < minBrowserReaperInterval {
		return minBrowserReaperInterval
	}
	if interval > maxBrowserReaperInterval {
		return maxBrowserReaperInterval
	}
	return interval
}

func browserSessionIsActive() bool {
	browserMu.Lock()
	defer browserMu.Unlock()
	return activeBrowserSession != nil && !activeBrowserSession.isClosed()
}

func stopBrowserReaperLocked() {
	if browserReaperStop != nil {
		close(browserReaperStop)
		browserReaperStop = nil
	}
	browserReaperRunning = false
}

func startBrowserReaperLocked() {
	if browserReaperRunning {
		return
	}
	// Drain any stale timeout-reset notification from before this reaper started.
	select {
	case <-browserReaperReset:
	default:
	}
	stopCh := make(chan struct{})
	browserReaperStop = stopCh
	browserReaperRunning = true

	go func(stop <-chan struct{}) {
		for {
			interval := browserReaperInterval(GetBrowserIdleTimeout())
			timer := time.NewTimer(interval)
			select {
			case <-stop:
				timer.Stop()
				return
			case <-browserReaperReset:
				timer.Stop()
				continue
			case <-timer.C:
			}

			browserMu.Lock()
			select {
			case <-stop:
				browserMu.Unlock()
				return
			default:
			}
			if activeBrowserSession == nil || activeBrowserSession.isClosed() {
				activeBrowserSession = nil
				browserReaperRunning = false
				browserReaperStop = nil
				browserMu.Unlock()
				return
			}
			idleTimeout := GetBrowserIdleTimeout()
			if idleTimeout > 0 && time.Since(activeBrowserSession.lastUsedTime()) >= idleTimeout {
				session := activeBrowserSession
				activeBrowserSession = nil
				browserReaperRunning = false
				browserReaperStop = nil
				_ = session.Close()
				browserMu.Unlock()
				return
			}
			browserMu.Unlock()
		}
	}(stopCh)
}

func shouldDisableHeadlessGPU() bool {
	return shouldDisableHeadlessGPUFor(runtime.GOOS, os.Getenv("UNJESS_HEADLESS_DISABLE_GPU"))
}

func shouldDisableHeadlessGPUFor(goos, envVal string) bool {
	switch strings.ToLower(strings.TrimSpace(envVal)) {
	case "1", "true", "yes":
		return true
	}
	return goos == "linux"
}

func buildBrowserArgs(port int, profileDir string, headless bool, disableGPU bool) []string {
	args := []string{
		fmt.Sprintf("--remote-debugging-port=%d", port),
		fmt.Sprintf("--user-data-dir=%s", profileDir),
		"--window-size=1280,850",
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-blink-features=AutomationControlled",
		"--hide-scrollbars",
	}
	if headless {
		if disableGPU {
			args = append(args, "--disable-gpu")
		}
		args = append(args,
			"--headless=new",
			"--disable-extensions",
			"--disable-background-networking",
			"--disable-default-apps",
			"--disable-sync",
		)
		if runtime.GOOS == "linux" {
			// Ubuntu 24.04+ AppArmor restricts unprivileged user namespaces, causing
			// headless Chrome to fail launching without --no-sandbox on Linux CI.
			args = append(args, "--no-sandbox", "--disable-setuid-sandbox", "--disable-dev-shm-usage")
		}
	}
	return args
}

func removeProfileDirWithRetry(profileDir string) {
	if profileDir == "" {
		return
	}
	const maxAttempts = 5
	for i := 0; i < maxAttempts; i++ {
		err := os.RemoveAll(profileDir)
		if err == nil || errors.Is(err, os.ErrNotExist) {
			return
		}
		time.Sleep(time.Duration(i+1) * 80 * time.Millisecond)
	}
}

func cleanupBrowserProcess(cmd *exec.Cmd, waitDone <-chan error, waited bool, profileDir string) {
	if !waited && waitDone != nil {
		select {
		case <-waitDone:
			waited = true
		default:
		}
	}
	if !waited && cmd != nil && cmd.Process != nil {
		_ = killProcessTree(cmd)
		if waitDone != nil {
			select {
			case <-waitDone:
			case <-time.After(processTreeKillTimeout):
			}
		} else {
			_ = cmd.Wait()
		}
	}
	removeProfileDirWithRetry(profileDir)
}

// Touch updates the session's last-used timestamp to defer idle reaping.
func (s *BrowserUseSession) Touch() {
	if s == nil {
		return
	}
	s.stateMu.Lock()
	s.lastUsed = time.Now()
	s.stateMu.Unlock()
}

func (s *BrowserUseSession) lastUsedTime() time.Time {
	if s == nil {
		return time.Time{}
	}
	s.stateMu.Lock()
	t := s.lastUsed
	s.stateMu.Unlock()
	return t
}

func (s *BrowserUseSession) isClosed() bool {
	if s == nil {
		return true
	}
	s.stateMu.Lock()
	c := s.closed
	s.stateMu.Unlock()
	return c
}

// Close terminates the CDP connection, kills the browser process tree, and cleans up temp files.
func (s *BrowserUseSession) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stateMu.Lock()
	if s.closed {
		s.stateMu.Unlock()
		return nil
	}
	s.closed = true
	conn := s.conn
	cmd := s.cmd
	waitDone := s.waitDone
	profileDir := s.profileDir
	s.stateMu.Unlock()

	if conn != nil && conn.conn != nil {
		_ = conn.conn.Close()
	}
	cleanupBrowserProcess(cmd, waitDone, false, profileDir)
	return nil
}

// isAlive performs a quick HTTP healthcheck on the CDP version endpoint.
func (s *BrowserUseSession) isAlive() bool {
	if s == nil {
		return false
	}
	s.stateMu.Lock()
	closed := s.closed
	hasProc := s.cmd != nil && s.cmd.Process != nil
	port := s.port
	s.stateMu.Unlock()
	if closed || !hasProc {
		return false
	}
	client := http.Client{Timeout: 600 * time.Millisecond}
	resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/json/version", port))
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// call forwards a CDP command through the session's active connection.
// Uses leaf lock stateMu so callers already holding s.mu never deadlock.
func (s *BrowserUseSession) call(method string, params map[string]any, timeout time.Duration) (map[string]any, error) {
	if s == nil {
		return nil, errors.New("cdp connection is closed")
	}
	s.stateMu.Lock()
	if s.closed || s.conn == nil {
		s.stateMu.Unlock()
		return nil, errors.New("cdp connection is closed")
	}
	s.lastUsed = time.Now()
	conn := s.conn
	s.stateMu.Unlock()
	return conn.call(method, params, timeout)
}

// evaluate runs a JavaScript expression via Runtime.evaluate and returns the resulting value.
func (s *BrowserUseSession) evaluate(expression string) (any, error) {
	res, err := s.call("Runtime.evaluate", map[string]any{
		"expression":    expression,
		"returnByValue": true,
		"awaitPromise":  true,
	}, 15*time.Second)
	if err != nil {
		return nil, err
	}
	if ex, ok := res["exceptionDetails"]; ok && ex != nil {
		return nil, fmt.Errorf("js exception: %v", ex)
	}
	if rObj, ok := res["result"].(map[string]any); ok {
		return rObj["value"], nil
	}
	return nil, nil
}

// CloseBrowserSession explicitly terminates the singleton browser session and resets state.
func CloseBrowserSession() error {
	browserMu.Lock()
	defer browserMu.Unlock()
	stopBrowserReaperLocked()
	if activeBrowserSession != nil {
		err := activeBrowserSession.Close()
		activeBrowserSession = nil
		return err
	}
	return nil
}

// getOrCreateBrowserSession returns the running browser session or initializes a new one.
func getOrCreateBrowserSession(headless bool) (*BrowserUseSession, error) {
	browserMu.Lock()
	defer browserMu.Unlock()

	if activeBrowserSession != nil && !activeBrowserSession.isClosed() {
		if activeBrowserSession.headless == headless && activeBrowserSession.isAlive() {
			activeBrowserSession.Touch()
			startBrowserReaperLocked()
			return activeBrowserSession, nil
		}
		stopBrowserReaperLocked()
		_ = activeBrowserSession.Close()
		activeBrowserSession = nil
	} else if activeBrowserSession != nil {
		stopBrowserReaperLocked()
		activeBrowserSession = nil
	}

	session, err := startBrowserSession(headless)
	if err != nil {
		return nil, err
	}
	session.Touch()
	activeBrowserSession = session
	startBrowserReaperLocked()
	return session, nil
}

// startBrowserSession launches Chrome or Edge with remote debugging enabled.
func startBrowserSession(headless bool) (*BrowserUseSession, error) {
	exePath := findHeadlessBrowser()
	if exePath == "" {
		return nil, errors.New("headless browser (chrome or msedge) not found on system; please install Google Chrome or Microsoft Edge")
	}

	disableGPU := shouldDisableHeadlessGPU()
	session, retryable, err := startBrowserSessionAttempt(exePath, headless, disableGPU)
	if err != nil && headless && !disableGPU && retryable {
		session, _, err = startBrowserSessionAttempt(exePath, headless, true)
	}
	return session, err
}

func startBrowserSessionAttempt(exePath string, headless bool, disableGPU bool) (*BrowserUseSession, bool, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, false, fmt.Errorf("failed to allocate free port: %w", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	profileDir := filepath.Join(os.TempDir(), fmt.Sprintf("unjess_browser_use_%d", port))
	removeProfileDirWithRetry(profileDir)
	if err := os.MkdirAll(profileDir, 0755); err != nil {
		return nil, false, fmt.Errorf("failed to create temp profile dir: %w", err)
	}

	args := buildBrowserArgs(port, profileDir, headless, disableGPU)

	cmd := exec.Command(exePath, args...)
	prepareProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		removeProfileDirWithRetry(profileDir)
		return nil, false, fmt.Errorf("failed to start browser process: %w", err)
	}

	waitDone := make(chan error, 1)
	go func() {
		waitDone <- cmd.Wait()
	}()
	waited := false
	exitedEarly := false

	const cdpStartupTimeout = 25 * time.Second
	deadline := time.Now().Add(cdpStartupTimeout)
	var wsURL string
	httpClient := http.Client{Timeout: 600 * time.Millisecond}

	for time.Now().Before(deadline) {
		timer := time.NewTimer(150 * time.Millisecond)
		select {
		case <-waitDone:
			timer.Stop()
			waited = true
			exitedEarly = true
		case <-timer.C:
		}
		if exitedEarly {
			break
		}

		resp, err := httpClient.Get(fmt.Sprintf("http://127.0.0.1:%d/json/list", port))
		if err != nil {
			continue
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()

		var targets []struct {
			Type                 string `json:"type"`
			WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
		}
		if json.Unmarshal(body, &targets) == nil {
			for _, t := range targets {
				if t.Type == "page" && t.WebSocketDebuggerURL != "" {
					wsURL = t.WebSocketDebuggerURL
					break
				}
			}
			if wsURL != "" {
				break
			}
		}

		if wsURL == "" {
			req, rErr := http.NewRequest(http.MethodPut, fmt.Sprintf("http://127.0.0.1:%d/json/new?about:blank", port), nil)
			if rErr == nil {
				if putResp, putErr := httpClient.Do(req); putErr == nil {
					putBody, _ := io.ReadAll(putResp.Body)
					_ = putResp.Body.Close()
					var newTarget struct {
						WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
					}
					if json.Unmarshal(putBody, &newTarget) == nil && newTarget.WebSocketDebuggerURL != "" {
						wsURL = newTarget.WebSocketDebuggerURL
						break
					}
				}
			}
		}
	}

	if wsURL == "" {
		cleanupBrowserProcess(cmd, waitDone, waited, profileDir)
		if exitedEarly {
			return nil, true, fmt.Errorf("browser launched on port %d but exited before returning webSocketDebuggerUrl", port)
		}
		return nil, true, fmt.Errorf("browser launched on port %d but failed to return webSocketDebuggerUrl within %s", port, cdpStartupTimeout)
	}

	conn, err := dialCDP(wsURL, 5*time.Second)
	if err != nil {
		cleanupBrowserProcess(cmd, waitDone, waited, profileDir)
		return nil, false, fmt.Errorf("failed to connect to cdp websocket (%s): %w", wsURL, err)
	}

	session := &BrowserUseSession{
		cmd:        cmd,
		waitDone:   waitDone,
		port:       port,
		profileDir: profileDir,
		wsURL:      wsURL,
		conn:       conn,
		headless:   headless,
		lastUsed:   time.Now(),
	}

	_, _ = session.call("Page.enable", nil, 5*time.Second)
	_, _ = session.call("Runtime.enable", nil, 5*time.Second)

	return session, false, nil
}

const somIndexerScript = `(() => {
	try {
		const old = document.getElementById('__bu_som_container');
		if (old) old.remove();

		const selectors = [
			'a[href]',
			'button',
			'input',
			'textarea',
			'select',
			'summary',
			'[role="button"]',
			'[role="link"]',
			'[role="checkbox"]',
			'[role="radio"]',
			'[role="tab"]',
			'[role="menuitem"]',
			'[onclick]',
			'[tabindex]:not([tabindex="-1"])'
		].join(',');

		const candidates = Array.from(document.querySelectorAll(selectors));
		const vw = window.innerWidth || document.documentElement.clientWidth || 1280;
		const vh = window.innerHeight || document.documentElement.clientHeight || 850;

		const visibleItems = [];
		for (let i = 0; i < candidates.length; i++) {
			const el = candidates[i];
			if (el.id === '__bu_som_container' || (el.closest && el.closest('#__bu_som_container'))) continue;
			if (el.disabled || el.getAttribute('aria-hidden') === 'true') continue;

			const rect = el.getBoundingClientRect();
			if (rect.width < 5 || rect.height < 5) continue;
			if (rect.bottom <= 0 || rect.top >= vh * 1.5 || rect.right <= 0 || rect.left >= vw * 1.5) continue;

			const style = window.getComputedStyle(el);
			if (!style || style.visibility === 'hidden' || style.display === 'none' || style.opacity === '0') continue;

			visibleItems.push({ el: el, rect: rect });
		}

		visibleItems.sort((a, b) => {
			if (Math.abs(a.rect.top - b.rect.top) > 12) {
				return a.rect.top - b.rect.top;
			}
			return a.rect.left - b.rect.left;
		});

		const limited = visibleItems.slice(0, 75);

		const container = document.createElement('div');
		container.id = '__bu_som_container';
		container.setAttribute('style', 'position:fixed;inset:0;pointer-events:none;z-index:2147483647;overflow:hidden;');

		const elementsData = [];

		for (let j = 0; j < limited.length; j++) {
			const idx = j + 1;
			const item = limited[j];
			const el = item.el;
			const rect = item.rect;

			el.setAttribute('data-bu-idx', String(idx));

			const box = document.createElement('div');
			box.setAttribute('style', 'position:absolute;box-sizing:border-box;pointer-events:none;' +
				'left:' + Math.max(0, rect.left) + 'px;' +
				'top:' + Math.max(0, rect.top) + 'px;' +
				'width:' + Math.max(0, rect.width) + 'px;' +
				'height:' + Math.max(0, rect.height) + 'px;' +
				'border:2px dashed #e11d48;');

			const badge = document.createElement('span');
			badge.innerText = '[' + idx + ']';
			const bTop = Math.max(0, rect.top - 14);
			badge.setAttribute('style', 'position:absolute;pointer-events:none;z-index:2147483647;' +
				'left:' + Math.max(0, rect.left) + 'px;' +
				'top:' + bTop + 'px;' +
				'background:#e11d48;color:#ffffff;font-size:10px;font-family:monospace;font-weight:bold;' +
				'padding:0px 3px;border-radius:2px;line-height:14px;box-shadow:0 1px 2px rgba(0,0,0,0.6);');

			container.appendChild(box);
			container.appendChild(badge);

			const tag = el.tagName.toLowerCase();
			let text = '';
			if (tag === 'input' || tag === 'textarea') {
				text = el.value || el.placeholder || el.getAttribute('aria-label') || '';
			} else if (tag === 'select') {
				const opt = el.options && el.selectedIndex >= 0 ? el.options[el.selectedIndex] : null;
				text = opt ? opt.text : (el.getAttribute('aria-label') || '');
			} else {
				text = el.innerText || el.getAttribute('aria-label') || el.getAttribute('title') || el.value || '';
			}
			text = text.trim().replace(/[\r\n\t]+/g, ' ').replace(/\s{2,}/g, ' ');
			if (text.length > 80) {
				text = text.substring(0, 77) + '...';
			}

			elementsData.push({
				index: idx,
				tag: tag,
				type: el.getAttribute('type') || '',
				role: el.getAttribute('role') || '',
				text: text,
				href: el.getAttribute('href') || '',
				x: Math.round(rect.left + rect.width / 2),
				y: Math.round(rect.top + rect.height / 2),
				w: Math.round(rect.width),
				h: Math.round(rect.height)
			});
		}

		(document.body || document.documentElement).appendChild(container);

		let pageText = '';
		if (document.body) {
			pageText = document.body.innerText || '';
			pageText = pageText.trim().replace(/\r\n/g, '\n').replace(/\n{3,}/g, '\n\n');
			if (pageText.length > 4000) {
				pageText = pageText.substring(0, 4000) + '... [truncated]';
			}
		}

		return {
			title: document.title || '',
			url: window.location.href || '',
			page_text: pageText,
			elements: elementsData
		};
	} catch (e) {
		return {
			title: document.title || '',
			url: window.location.href || '',
			page_text: document.body ? document.body.innerText : '',
			elements: [],
			error: String(e)
		};
	}
})()`

// navigate loads the target URL and waits for readyState complete.
func (s *BrowserUseSession) navigate(targetURL string) error {
	targetURL = strings.TrimSpace(targetURL)
	if targetURL == "" {
		return errors.New("url cannot be empty")
	}

	_, _ = s.call("Page.enable", nil, 5*time.Second)

	_, err := s.call("Page.navigate", map[string]any{"url": targetURL}, 15*time.Second)
	if err != nil {
		return fmt.Errorf("cdp navigation failed: %w", err)
	}

	time.Sleep(600 * time.Millisecond)

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		val, err := s.evaluate("document.readyState")
		if err == nil {
			if str, ok := val.(string); ok && str == "complete" {
				break
			}
		}
		time.Sleep(150 * time.Millisecond)
	}

	time.Sleep(300 * time.Millisecond)
	return nil
}

// clickElement dispatches coordinate mouse clicks and JS click fallback on an indexed element or selector.
func (s *BrowserUseSession) clickElement(index int, selector string) (tag string, text string, err error) {
	var jsQuery string
	if index > 0 {
		jsQuery = fmt.Sprintf(`(() => {
			const el = document.querySelector('[data-bu-idx="%d"]');
			if (!el) return { found: false };
			el.scrollIntoView({ block: 'center', inline: 'center' });
			const rect = el.getBoundingClientRect();
			const tag = el.tagName.toLowerCase();
			let text = el.innerText || el.value || el.placeholder || el.getAttribute('aria-label') || '';
			text = text.trim().replace(/[\r\n\t]+/g, ' ').replace(/\s{2,}/g, ' ');
			if (text.length > 50) text = text.substring(0, 47) + '...';
			return {
				found: true,
				tag: tag,
				text: text,
				x: Math.round(rect.left + rect.width / 2),
				y: Math.round(rect.top + rect.height / 2)
			};
		})()`, index)
	} else {
		jsQuery = fmt.Sprintf(`(() => {
			const el = document.querySelector(%q);
			if (!el) return { found: false };
			el.scrollIntoView({ block: 'center', inline: 'center' });
			const rect = el.getBoundingClientRect();
			const tag = el.tagName.toLowerCase();
			let text = el.innerText || el.value || el.placeholder || el.getAttribute('aria-label') || '';
			text = text.trim().replace(/[\r\n\t]+/g, ' ').replace(/\s{2,}/g, ' ');
			if (text.length > 50) text = text.substring(0, 47) + '...';
			return {
				found: true,
				tag: tag,
				text: text,
				x: Math.round(rect.left + rect.width / 2),
				y: Math.round(rect.top + rect.height / 2)
			};
		})()`, selector)
	}

	val, err := s.evaluate(jsQuery)
	if err != nil {
		return "", "", fmt.Errorf("eval query failed: %w", err)
	}

	var pos struct {
		Found bool   `json:"found"`
		Tag   string `json:"tag"`
		Text  string `json:"text"`
		X     int    `json:"x"`
		Y     int    `json:"y"`
	}
	b, _ := json.Marshal(val)
	_ = json.Unmarshal(b, &pos)

	if !pos.Found {
		if index > 0 {
			return "", "", fmt.Errorf("element [%d] not found on page", index)
		}
		return "", "", fmt.Errorf("selector %q not found on page", selector)
	}

	_, _ = s.call("Input.dispatchMouseEvent", map[string]any{
		"type":       "mousePressed",
		"x":          pos.X,
		"y":          pos.Y,
		"button":     "left",
		"clickCount": 1,
	}, 5*time.Second)

	_, _ = s.call("Input.dispatchMouseEvent", map[string]any{
		"type":       "mouseReleased",
		"x":          pos.X,
		"y":          pos.Y,
		"button":     "left",
		"clickCount": 1,
	}, 5*time.Second)

	if index > 0 {
		_, _ = s.evaluate(fmt.Sprintf(`document.querySelector('[data-bu-idx="%d"]')?.click()`, index))
	} else {
		_, _ = s.evaluate(fmt.Sprintf(`document.querySelector(%q)?.click()`, selector))
	}

	return pos.Tag, pos.Text, nil
}

// typeElement focuses, sets value, triggers input/change events, and optionally submits form on Enter.
func (s *BrowserUseSession) typeElement(index int, selector string, text string, pressEnter bool) (tag string, err error) {
	textJSON, _ := json.Marshal(text)
	var jsQuery string
	if index > 0 {
		jsQuery = fmt.Sprintf(`(() => {
			const el = document.querySelector('[data-bu-idx="%d"]');
			if (!el) return { found: false };
			el.scrollIntoView({ block: 'center', inline: 'center' });
			el.focus();
			const tag = el.tagName.toLowerCase();
			if (tag === 'input' || tag === 'textarea') {
				el.value = %s;
			} else {
				el.innerText = %s;
			}
			el.dispatchEvent(new Event('input', { bubbles: true }));
			el.dispatchEvent(new Event('change', { bubbles: true }));
			if (%t) {
				const enterDown = new KeyboardEvent('keydown', { key: 'Enter', code: 'Enter', keyCode: 13, which: 13, bubbles: true });
				el.dispatchEvent(enterDown);
				const enterUp = new KeyboardEvent('keyup', { key: 'Enter', code: 'Enter', keyCode: 13, which: 13, bubbles: true });
				el.dispatchEvent(enterUp);
				if (el.form) {
					if (typeof el.form.requestSubmit === 'function') {
						el.form.requestSubmit();
					} else {
						el.form.submit();
					}
				}
			}
			return { found: true, tag: tag };
		})()`, index, string(textJSON), string(textJSON), pressEnter)
	} else {
		jsQuery = fmt.Sprintf(`(() => {
			const el = document.querySelector(%q);
			if (!el) return { found: false };
			el.scrollIntoView({ block: 'center', inline: 'center' });
			el.focus();
			const tag = el.tagName.toLowerCase();
			if (tag === 'input' || tag === 'textarea') {
				el.value = %s;
			} else {
				el.innerText = %s;
			}
			el.dispatchEvent(new Event('input', { bubbles: true }));
			el.dispatchEvent(new Event('change', { bubbles: true }));
			if (%t) {
				const enterDown = new KeyboardEvent('keydown', { key: 'Enter', code: 'Enter', keyCode: 13, which: 13, bubbles: true });
				el.dispatchEvent(enterDown);
				const enterUp = new KeyboardEvent('keyup', { key: 'Enter', code: 'Enter', keyCode: 13, which: 13, bubbles: true });
				el.dispatchEvent(enterUp);
				if (el.form) {
					if (typeof el.form.requestSubmit === 'function') {
						el.form.requestSubmit();
					} else {
						el.form.submit();
					}
				}
			}
			return { found: true, tag: tag };
		})()`, selector, string(textJSON), string(textJSON), pressEnter)
	}

	val, err := s.evaluate(jsQuery)
	if err != nil {
		return "", fmt.Errorf("eval type failed: %w", err)
	}

	var res struct {
		Found bool   `json:"found"`
		Tag   string `json:"tag"`
	}
	b, _ := json.Marshal(val)
	_ = json.Unmarshal(b, &res)

	if !res.Found {
		if index > 0 {
			return "", fmt.Errorf("element [%d] not found on page", index)
		}
		return "", fmt.Errorf("selector %q not found on page", selector)
	}

	if pressEnter {
		_ = s.dispatchKey("Enter")
	}

	return res.Tag, nil
}

// scroll scrolls the window by the given pixel amount.
func (s *BrowserUseSession) scroll(direction string, amount int) error {
	if amount <= 0 {
		amount = 550
	}
	dy := amount
	if strings.ToLower(strings.TrimSpace(direction)) == "up" {
		dy = -amount
	}
	js := fmt.Sprintf("window.scrollBy({ top: %d, behavior: 'instant' });", dy)
	_, err := s.evaluate(js)
	return err
}

// dispatchKey emits keyboard events via CDP and active element dispatch.
func (s *BrowserUseSession) dispatchKey(key string) error {
	key = strings.TrimSpace(key)
	if key == "" {
		key = "Enter"
	}

	var vKey int
	var code string
	var text string

	switch strings.ToLower(key) {
	case "enter", "return":
		key = "Enter"
		code = "Enter"
		vKey = 13
		text = "\r"
	case "escape", "esc":
		key = "Escape"
		code = "Escape"
		vKey = 27
	case "tab":
		key = "Tab"
		code = "Tab"
		vKey = 9
	case "backspace":
		key = "Backspace"
		code = "Backspace"
		vKey = 8
	case "arrowdown", "down":
		key = "ArrowDown"
		code = "ArrowDown"
		vKey = 40
	case "arrowup", "up":
		key = "ArrowUp"
		code = "ArrowUp"
		vKey = 38
	case "arrowleft", "left":
		key = "ArrowLeft"
		code = "ArrowLeft"
		vKey = 37
	case "arrowright", "right":
		key = "ArrowRight"
		code = "ArrowRight"
		vKey = 39
	case "space":
		key = " "
		code = "Space"
		vKey = 32
		text = " "
	default:
		code = key
		vKey = 0
		if len(key) == 1 {
			text = key
		}
	}

	downParams := map[string]any{
		"type":                  "rawKeyDown",
		"key":                   key,
		"code":                  code,
		"windowsVirtualKeyCode": vKey,
	}
	if text != "" {
		downParams["text"] = text
		downParams["unmodifiedText"] = text
	}
	_, _ = s.call("Input.dispatchKeyEvent", downParams, 5*time.Second)

	upParams := map[string]any{
		"type":                  "keyUp",
		"key":                   key,
		"code":                  code,
		"windowsVirtualKeyCode": vKey,
	}
	if text != "" {
		upParams["text"] = text
		upParams["unmodifiedText"] = text
	}
	_, _ = s.call("Input.dispatchKeyEvent", upParams, 5*time.Second)

	jsDispatch := fmt.Sprintf(`(() => {
		const target = document.activeElement || document.body;
		const down = new KeyboardEvent('keydown', { key: %q, code: %q, keyCode: %d, which: %d, bubbles: true });
		target.dispatchEvent(down);
		const up = new KeyboardEvent('keyup', { key: %q, code: %q, keyCode: %d, which: %d, bubbles: true });
		target.dispatchEvent(up);
	})()`, key, code, vKey, vKey, key, code, vKey, vKey)
	_, _ = s.evaluate(jsDispatch)
	return nil
}

// captureAndAnnotate indexes the DOM, draws numbered Set-of-Mark badges, captures a screenshot,
// optimizes the screenshot for Vision, and removes the badges.
func (s *BrowserUseSession) captureAndAnnotate(wsPath string, result *BrowserUseResult) error {
	val, err := s.evaluate(somIndexerScript)
	if err != nil {
		return fmt.Errorf("failed to evaluate DOM indexing script: %w", err)
	}

	var somData struct {
		Title    string               `json:"title"`
		URL      string               `json:"url"`
		PageText string               `json:"page_text"`
		Elements []InteractiveElement `json:"elements"`
		Error    string               `json:"error"`
	}
	dataBytes, err := json.Marshal(val)
	if err == nil {
		_ = json.Unmarshal(dataBytes, &somData)
	}

	result.Title = somData.Title
	result.URL = somData.URL
	result.PageText = somData.PageText
	result.Elements = somData.Elements

	ssRes, ssErr := s.call("Page.captureScreenshot", map[string]any{"format": "png"}, 15*time.Second)
	if ssErr == nil && ssRes != nil {
		if b64Str, ok := ssRes["data"].(string); ok && b64Str != "" {
			pngBytes, decErr := base64.StdEncoding.DecodeString(b64Str)
			if decErr == nil && len(pngBytes) > 0 {
				screenshotsDir := filepath.Join(wsPath, ".unjess", "screenshots")
				if wsPath == "" || strings.HasPrefix(wsPath, ".") {
					screenshotsDir = filepath.Join(os.TempDir(), "unjess_screenshots")
				}
				_ = os.MkdirAll(screenshotsDir, 0755)
				ts := time.Now().UnixNano()
				ssPath := filepath.Join(screenshotsDir, fmt.Sprintf("browser_use_%d.png", ts))
				if writeErr := os.WriteFile(ssPath, pngBytes, 0600); writeErr == nil {
					result.ScreenshotPath = ssPath
					dataURI, _, imgW, imgH, _, optSz, optErr := LoadAndOptimizeImageForVision(ssPath, 1568)
					if optErr == nil && dataURI != "" {
						result.VisionDataURI = dataURI
						result.VisionReport = fmt.Sprintf("Set-of-Mark screenshot (%dx%d, %d KB)", imgW, imgH, optSz/1024)
					}
				}
			}
		}
	}

	_, _ = s.evaluate("document.getElementById('__bu_som_container')?.remove();")
	return nil
}
