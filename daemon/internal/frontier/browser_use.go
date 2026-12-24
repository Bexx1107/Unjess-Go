package frontier

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

// BrowserUseOptions defines the input options for executing browser automation actions.
type BrowserUseOptions struct {
	Action     string `json:"action"`           // "navigate", "click", "type", "scroll", "press_key", "evaluate", "extract", "screenshot", "back", "forward", "reload", "clear_data", "close", "cli"
	URL        string `json:"url"`              // for "navigate"
	Index      int    `json:"index"`            // 1-based [index] of interactive element from browser-use DOM map
	Selector   string `json:"selector"`         // optional CSS selector fallback for click/type
	Text       string `json:"text"`             // text to type (for "type") or CLI command args
	PressEnter bool   `json:"press_enter"`      // whether to press Enter after typing
	Direction  string `json:"direction"`        // "down" or "up" (for "scroll")
	Amount     int    `json:"amount"`           // scroll pixels (default 550)
	Key        string `json:"key"`              // key name for "press_key" (e.g. "Enter", "Escape", "Tab", "ArrowDown")
	Script     string `json:"script"`           // JS expression for "evaluate"
	Headless   *bool  `json:"headless"`         // nil = auto (uses Native Sidebar WebView2 if Desktop is open, else headless CDP)
	Engine     string `json:"engine,omitempty"` // "auto" (default), "native" (Desktop Sidebar WebView2), or "cdp" (standalone Chromium)
}

// BrowserUseArgs is an alias for BrowserUseOptions.
type BrowserUseArgs = BrowserUseOptions

// InteractiveElement represents an indexed, clickable/typeable DOM node detected by the Set-of-Mark indexer.
type InteractiveElement struct {
	Index int    `json:"index"`
	Tag   string `json:"tag"`
	Type  string `json:"type,omitempty"`
	Role  string `json:"role,omitempty"`
	Text  string `json:"text,omitempty"`
	Href  string `json:"href,omitempty"`
	X     int    `json:"x"`
	Y     int    `json:"y"`
	W     int    `json:"w"`
	H     int    `json:"h"`
}

// BrowserUseResult encapsulates the output, indexed DOM map, and annotated vision screenshot of a browser step.
type BrowserUseResult struct {
	Engine         string               `json:"engine,omitempty"`
	Title          string               `json:"title"`
	URL            string               `json:"url"`
	ActionSummary  string               `json:"action_summary"`
	Elements       []InteractiveElement `json:"elements"`
	PageText       string               `json:"page_text"`
	EvalOutput     string               `json:"eval_output,omitempty"`
	ScreenshotPath string               `json:"screenshot_path,omitempty"`
	VisionDataURI  string               `json:"vision_data_uri,omitempty"`
	VisionReport   string               `json:"vision_report,omitempty"`
	FormattedState string               `json:"formatted_state"`
}

// isMetadataOrLinkLocalIP returns true for dangerous cloud metadata or link-local IP addresses.
// Loopback (127.0.0.1 / ::1) is intentionally allowed so browser_use can inspect local dev servers.
func isMetadataOrLinkLocalIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	return ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified()
}

// validateBrowserTargetURL blocks cloud metadata / link-local hosts while preserving
// legitimate localhost/127.0.0.1 dev server previews and local file:// HTML inspections.
func validateBrowserTargetURL(ctx context.Context, rawURL string) error {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return fmt.Errorf("invalid browser URL %q: %w", rawURL, err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" {
		return errors.New("browser URL host cannot be empty")
	}
	// Explicit known cloud metadata hostnames
	switch host {
	case "metadata.google.internal", "metadata.goog", "metadata.azure.internal", "instance-data", "instance-data.ec2.internal":
		return fmt.Errorf("blocked browser navigation to metadata host %q", host)
	}
	if ip := net.ParseIP(host); ip != nil {
		if isMetadataOrLinkLocalIP(ip) {
			return fmt.Errorf("blocked browser navigation to restricted link-local/metadata IP %q", host)
		}
		return nil
	}
	// Best-effort DNS check for link-local/metadata IPs with short timeout
	if host != "localhost" {
		lookupCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		defer cancel()
		if addrs, lErr := net.DefaultResolver.LookupIPAddr(lookupCtx, host); lErr == nil {
			for _, addr := range addrs {
				if isMetadataOrLinkLocalIP(addr.IP) {
					return fmt.Errorf("blocked browser navigation: host %q resolves to restricted link-local/metadata IP %s", host, addr.IP.String())
				}
			}
		}
	}
	return nil
}

// truncateStr shortens a string to maxLen runes with trailing ellipsis.
func truncateStr(s string, maxLen int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= maxLen {
		return s
	}
	r := []rune(s)
	if maxLen <= 3 {
		if maxLen <= 0 {
			return ""
		}
		return string(r[:maxLen])
	}
	return string(r[:maxLen-3]) + "..."
}

// buildFormattedState creates a human-readable and model-friendly markdown report of the browser state.
func buildFormattedState(res *BrowserUseResult) {
	var sb strings.Builder
	if res.Engine == "native-webview2" {
		sb.WriteString("### [BROWSER] Sidebar Browser State (Native WebView2 — Persistent Session)\n")
	} else {
		sb.WriteString("### [BROWSER] Browser-Use State\n")
	}
	sb.WriteString(fmt.Sprintf("- **Action**: %s\n", res.ActionSummary))
	sb.WriteString(fmt.Sprintf("- **Page Title**: %s\n", res.Title))
	sb.WriteString(fmt.Sprintf("- **URL**: %s\n", res.URL))
	if res.ScreenshotPath != "" {
		badgeMsg := fmt.Sprintf("numbered [1..%d] Set-of-Mark badges", len(res.Elements))
		if len(res.Elements) == 0 {
			badgeMsg = "no interactive badges found"
		}
		sb.WriteString(fmt.Sprintf("- **Screenshot**: Attached to Vision (`%s` with %s)\n", filepath.Base(res.ScreenshotPath), badgeMsg))
	}
	if res.EvalOutput != "" {
		sb.WriteString(fmt.Sprintf("\n#### Evaluation Output:\n```\n%s\n```\n", res.EvalOutput))
	}

	sb.WriteString("\n#### Interactive Elements (`[index]` -> use with `action: \"click\"` or `action: \"type\"`):\n")
	if len(res.Elements) == 0 {
		sb.WriteString("(No interactive elements found in current viewport)\n")
	} else {
		for _, el := range res.Elements {
			extra := ""
			if el.Type != "" {
				extra += fmt.Sprintf(" type=%s", el.Type)
			}
			if el.Role != "" {
				extra += fmt.Sprintf(" role=%s", el.Role)
			}
			if el.Href != "" {
				extra += fmt.Sprintf(" href=%s", el.Href)
			}
			sb.WriteString(fmt.Sprintf("[%d] <%s%s> %q @(%d,%d)\n", el.Index, el.Tag, extra, el.Text, el.X, el.Y))
		}
	}

	sb.WriteString("\n#### Visible Page Text:\n")
	if strings.TrimSpace(res.PageText) == "" {
		sb.WriteString("(Empty page text)\n")
	} else {
		sb.WriteString(res.PageText + "\n")
	}
	res.FormattedState = sb.String()
}

func formatBridgeFallbackNotice(reason string, headless bool) string {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "desktop bridge not connected"
	}
	mode := "standalone headless Chrome"
	if !headless {
		mode = "standalone Chrome"
	}
	return fmt.Sprintf("[Fallback: Native Sidebar Browser unavailable (%s); using %s — auto-closes when idle or on action=\"close\"]", reason, mode)
}

func applyFallbackNotice(res *BrowserUseResult, notice string) {
	if res == nil || notice == "" {
		return
	}
	if !strings.HasPrefix(res.ActionSummary, notice) {
		res.ActionSummary = notice + " " + res.ActionSummary
	}
	if !strings.HasPrefix(res.FormattedState, notice) {
		res.FormattedState = notice + "\n\n" + res.FormattedState
	}
}

// ExecuteBrowserUse executes an interactive browser-use command against a headless or visible Chrome/Edge browser.
func ExecuteBrowserUse(ctx context.Context, wsPath string, opts BrowserUseOptions) (*BrowserUseResult, error) {
	action := strings.ToLower(strings.TrimSpace(opts.Action))
	if action == "" {
		action = "screenshot"
	}

	// 1. CLI fallback
	if action == "cli" {
		if cliPath, err := exec.LookPath("browser-use"); err == nil && cliPath != "" {
			cmdArgs := strings.Fields(opts.Text)
			cmd := exec.CommandContext(ctx, cliPath, cmdArgs...)
			setupProcessTreeKill(cmd)
			out, runErr := cmd.CombinedOutput()
			outStr := string(out)
			if runErr != nil {
				outStr += fmt.Sprintf("\n(exit error: %v)", runErr)
			}
			return &BrowserUseResult{
				ActionSummary:  fmt.Sprintf("Executed browser-use CLI (%s)", opts.Text),
				EvalOutput:     outStr,
				FormattedState: fmt.Sprintf("### [BROWSER] Browser-Use CLI Output\n```\n%s\n```\n", outStr),
			}, nil
		}
		return &BrowserUseResult{
			ActionSummary:  "browser-use CLI not found",
			FormattedState: "browser-use CLI is not installed in PATH. Use native actions (\"navigate\", \"click\", \"type\", \"scroll\", \"press_key\", \"evaluate\", \"screenshot\") with Unjess's native Go CDP browser automation engine.",
		}, nil
	}

	// 2. Close session
	if action == "close" {
		_ = CloseBrowserSession()
		return &BrowserUseResult{
			ActionSummary:  "Browser session closed and cleaned up successfully",
			FormattedState: "### [BROWSER] Browser-Use State\n- **Status**: Browser session closed and temporary files cleaned up.\n",
		}, nil
	}

	// Normalize URL upfront so both Native Sidebar WebView2 and standalone CDP receive resolved URLs.
	if action == "navigate" || action == "goto" || action == "open" {
		targetURL := strings.TrimSpace(opts.URL)
		if targetURL == "" {
			return nil, errors.New("url is required for navigate action")
		}
		if !strings.HasPrefix(targetURL, "http://") && !strings.HasPrefix(targetURL, "https://") && !strings.HasPrefix(targetURL, "file://") && !strings.HasPrefix(targetURL, "about:") {
			var candidate string
			if filepath.IsAbs(targetURL) {
				candidate = targetURL
			} else if wsPath != "" {
				candidate = filepath.Join(wsPath, targetURL)
			}
			if candidate != "" {
				if _, statErr := os.Stat(candidate); statErr == nil {
					absPath, _ := filepath.Abs(candidate)
					targetURL = "file:///" + filepath.ToSlash(absPath)
				}
			}
			if !strings.HasPrefix(targetURL, "file:///") {
				if strings.HasPrefix(targetURL, "localhost:") || strings.HasPrefix(targetURL, "127.0.0.1:") {
					targetURL = "http://" + targetURL
				} else if strings.Contains(targetURL, ".") && !strings.Contains(targetURL, " ") {
					targetURL = "https://" + targetURL
				}
			}
		}
		opts.URL = targetURL
		if err := validateBrowserTargetURL(ctx, opts.URL); err != nil {
			return nil, err
		}
	}

	// 3. Always prefer Desktop Native Sidebar WebView2 Browser whenever active (unless engine=="cdp" is explicitly requested).
	// Ignore opts.Headless when the native sidebar browser is connected so LLM calls passing headless:true/false
	// don't accidentally spawn separate standalone Chrome processes eating CPU in Task Manager.
	enginePref := strings.ToLower(strings.TrimSpace(opts.Engine))
	var fallbackReason string
	if enginePref != "cdp" {
		nativeRes, handled, reason, nativeErr := executeViaNativeBridge(ctx, wsPath, opts)
		if handled {
			return nativeRes, nativeErr
		}
		if reason == "" {
			reason = "desktop bridge not connected"
		}
		if enginePref == "native" {
			return nil, fmt.Errorf("Desktop Native Sidebar Browser is not connected (%s); launch Unjess Desktop or switch engine to Web Proxy / CDP", reason)
		}
		fallbackReason = reason
	}

	headless := true
	if opts.Headless != nil {
		headless = *opts.Headless
	}

	var fallbackNotice string
	if fallbackReason != "" {
		fallbackNotice = formatBridgeFallbackNotice(fallbackReason, headless)
	}

	session, err := getOrCreateBrowserSession(headless)
	if err != nil {
		return nil, fmt.Errorf("failed to get or launch browser session: %w", err)
	}

	session.mu.Lock()
	defer session.mu.Unlock()

	var actionSummary string

	switch action {
	case "navigate", "goto", "open":
		targetURL := opts.URL
		if err := session.navigate(targetURL); err != nil {
			return nil, err
		}
		actionSummary = fmt.Sprintf("Navigated to %s", targetURL)

	case "back":
		_, _ = session.evaluate("window.history.back()")
		time.Sleep(500 * time.Millisecond)
		actionSummary = "Navigated back in history"

	case "forward":
		_, _ = session.evaluate("window.history.forward()")
		time.Sleep(500 * time.Millisecond)
		actionSummary = "Navigated forward in history"

	case "reload":
		_, _ = session.evaluate("window.location.reload()")
		time.Sleep(600 * time.Millisecond)
		actionSummary = "Reloaded current page"

	case "click":
		if opts.Index <= 0 && strings.TrimSpace(opts.Selector) == "" {
			return nil, errors.New("index or selector is required for click action")
		}
		tag, text, err := session.clickElement(opts.Index, opts.Selector)
		if err != nil {
			return nil, err
		}
		time.Sleep(800 * time.Millisecond)
		if opts.Index > 0 {
			actionSummary = fmt.Sprintf("Clicked element [%d] <%s>%s</%s>", opts.Index, tag, text, tag)
		} else {
			actionSummary = fmt.Sprintf("Clicked element matching selector %q", opts.Selector)
		}

	case "type", "input", "fill":
		if opts.Index <= 0 && strings.TrimSpace(opts.Selector) == "" {
			return nil, errors.New("index or selector is required for type action")
		}
		tag, err := session.typeElement(opts.Index, opts.Selector, opts.Text, opts.PressEnter)
		if err != nil {
			return nil, err
		}
		time.Sleep(800 * time.Millisecond)
		enterMsg := ""
		if opts.PressEnter {
			enterMsg = " (pressed Enter)"
		}
		if opts.Index > 0 {
			actionSummary = fmt.Sprintf("Typed %q into element [%d] <%s>%s", opts.Text, opts.Index, tag, enterMsg)
		} else {
			actionSummary = fmt.Sprintf("Typed %q into element %q%s", opts.Text, opts.Selector, enterMsg)
		}

	case "scroll":
		dir := strings.ToLower(strings.TrimSpace(opts.Direction))
		if dir != "up" {
			dir = "down"
		}
		amt := opts.Amount
		if amt <= 0 {
			amt = 550
		}
		if err := session.scroll(dir, amt); err != nil {
			return nil, fmt.Errorf("scroll failed: %w", err)
		}
		time.Sleep(400 * time.Millisecond)
		actionSummary = fmt.Sprintf("Scrolled %s by %dpx", dir, amt)

	case "press_key":
		key := strings.TrimSpace(opts.Key)
		if key == "" {
			key = "Enter"
		}
		if err := session.dispatchKey(key); err != nil {
			return nil, fmt.Errorf("key press failed: %w", err)
		}
		time.Sleep(400 * time.Millisecond)
		actionSummary = fmt.Sprintf("Pressed key %q", key)

	case "evaluate":
		if strings.TrimSpace(opts.Script) == "" {
			return nil, errors.New("script is required for evaluate action")
		}
		evalVal, evalErr := session.evaluate(opts.Script)
		actionSummary = fmt.Sprintf("Evaluated JavaScript: %s", truncateStr(opts.Script, 50))
		result := &BrowserUseResult{
			ActionSummary: actionSummary,
		}
		if evalErr != nil {
			result.EvalOutput = fmt.Sprintf("Error: %v", evalErr)
		} else {
			b, _ := json.MarshalIndent(evalVal, "", "  ")
			result.EvalOutput = string(b)
		}
		_ = session.captureAndAnnotate(wsPath, result)
		buildFormattedState(result)
		applyFallbackNotice(result, fallbackNotice)
		return result, nil

	case "extract", "screenshot", "state":
		actionSummary = "Captured live DOM state and Set-of-Mark annotated screenshot"

	default:
		return nil, fmt.Errorf("unsupported browser_use action %q", opts.Action)
	}

	result := &BrowserUseResult{
		ActionSummary: actionSummary,
	}

	if err := session.captureAndAnnotate(wsPath, result); err != nil {
		return nil, fmt.Errorf("failed to capture DOM state/screenshot: %w", err)
	}

	buildFormattedState(result)
	applyFallbackNotice(result, fallbackNotice)
	return result, nil
}
