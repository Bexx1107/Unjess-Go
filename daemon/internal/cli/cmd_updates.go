package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"unjess-daemon/internal/config"
)

// GetDaemonBaseURL resolves the local Unjess daemon base URL for endpoints that
// run inside unjessd (such as /api/harness/updates/releases and /rollback).
func GetDaemonBaseURL(s *config.Settings) string {
	if env := strings.TrimSpace(os.Getenv("UNJESS_DAEMON_URL")); env != "" {
		return strings.TrimRight(env, "/")
	}
	port := 9757
	if s != nil && s.NetworkPort > 0 && s.NetworkPort != 8080 {
		// Default NetworkPort in config is 8080 (legacy mobile default); unjessd listens on 9757.
		port = s.NetworkPort
	}
	return fmt.Sprintf("http://127.0.0.1:%d", port)
}

func daemonHTTPRequest(s *config.Settings, method, route string, body any, timeout time.Duration) (int, []byte, error) {
	baseURL := GetDaemonBaseURL(s)
	var bodyReader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		bodyReader = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, baseURL+route, bodyReader)
	if err != nil {
		return 0, nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if s != nil && s.MobilePin != "" {
		req.Header.Set("X-Pin", s.MobilePin)
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	client := &http.Client{Timeout: timeout}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	return resp.StatusCode, data, err
}

func handleUpdateReleases(sess *CommandSession) {
	var s *config.Settings
	if sess != nil {
		s = sess.Settings
	}
	PrintInfo(fmt.Sprintf("Fetching available releases from daemon (%s)...", GetDaemonBaseURL(s)))
	status, data, err := daemonHTTPRequest(s, http.MethodGet, "/api/harness/updates/releases", nil, 6*time.Second)
	if err != nil {
		PrintWarn(fmt.Sprintf("Could not reach Unjess daemon at %s (%v).", GetDaemonBaseURL(s), err))
		PrintInfo("Start Unjess Desktop/unjessd (or set UNJESS_DAEMON_URL) to list releases and rollback.")
		return
	}
	if status == http.StatusNotFound || status == http.StatusMethodNotAllowed {
		PrintWarn("Your running Unjess daemon does not support /api/harness/updates/releases yet (older daemon version).")
		PrintInfo("Run /update apply to update to the latest daemon first.")
		return
	}
	if status >= 400 {
		PrintError(fmt.Sprintf("Failed to fetch releases (HTTP %d): %s", status, extractAPIError(data)))
		return
	}

	var parsed struct {
		Releases []map[string]any `json:"releases"`
	}
	if err := json.Unmarshal(data, &parsed); err != nil {
		// Fallback if endpoint returned a raw JSON array.
		var rawList []map[string]any
		if err2 := json.Unmarshal(data, &rawList); err2 != nil {
			PrintError(fmt.Sprintf("Invalid releases response from daemon: %v", err))
			return
		}
		parsed.Releases = rawList
	}

	if len(parsed.Releases) == 0 {
		PrintInfo("No releases returned by daemon.")
		return
	}

	fmt.Println()
	fmt.Printf("%s%sAvailable Unjess Releases (%d):%s\n", ColorBold, ColorAccent, len(parsed.Releases), ColorReset)
	for _, r := range parsed.Releases {
		ver := fmt.Sprint(r["version"])
		if ver == "" || ver == "<nil>" {
			ver = fmt.Sprint(r["tag"])
		}
		pub := fmt.Sprint(r["published_at"])
		if pubRunes := []rune(pub); len(pubRunes) > 10 {
			pub = string(pubRunes[:10])
		}
		var badges []string
		if isCur, _ := r["is_current"].(bool); isCur {
			badges = append(badges, fmt.Sprintf("%s[CURRENT]%s", ColorGreenBright, ColorReset))
		}
		if hasBk, _ := r["has_local_backup"].(bool); hasBk {
			badges = append(badges, fmt.Sprintf("%s[CACHED]%s", ColorCyanBright, ColorReset))
		}
		if compat, ok := r["compatible"].(bool); ok && !compat {
			reason := fmt.Sprint(r["incompatible_reason"])
			if reason == "<nil>" || reason == "" {
				reason = "incompatible"
			}
			badges = append(badges, fmt.Sprintf("%s[UNAVAILABLE: %s]%s", ColorRedBright, reason, ColorReset))
		}
		fmt.Printf("  %s%-12s%s %s%-10s%s %s\n", ColorCyanBright, ver, ColorReset, ColorDim, pub, ColorReset, strings.Join(badges, " "))
	}
	fmt.Println()
	PrintInfo("Rollback with: /rollback <version>  or  /rollback --backup  (add --no-pin to keep update prompts enabled)")
}

func handleRollback(sess *CommandSession, args string) {
	fields := strings.Fields(args)
	if len(fields) == 0 || strings.EqualFold(fields[0], "list") {
		handleUpdateReleases(sess)
		return
	}

	source := "release"
	version := ""
	pin := true

	for _, f := range fields {
		switch strings.ToLower(f) {
		case "--backup", "backup":
			source = "backup"
		case "--no-pin":
			pin = false
		case "--pin":
			pin = true
		default:
			if version == "" && !strings.HasPrefix(f, "-") {
				version = strings.TrimPrefix(f, "v")
			}
		}
	}

	if source == "release" && version == "" {
		PrintWarn("Usage: /rollback <version> [--no-pin]  |  /rollback --backup [--no-pin]  |  /rollback list")
		return
	}

	var s *config.Settings
	if sess != nil {
		s = sess.Settings
	}
	payload := map[string]any{
		"source": source,
		"pin":    pin,
	}
	if version != "" {
		payload["version"] = version
	}

	targetDesc := "local backup"
	if version != "" {
		targetDesc = "v" + version
	}
	PrintInfo(fmt.Sprintf("Requesting rollback to %s (pin=%t) via daemon...", targetDesc, pin))

	status, data, err := daemonHTTPRequest(s, http.MethodPost, "/api/harness/updates/rollback", payload, 30*time.Second)
	if err != nil {
		PrintWarn(fmt.Sprintf("Could not reach Unjess daemon at %s (%v).", GetDaemonBaseURL(s), err))
		PrintInfo("Start Unjess Desktop/unjessd (or set UNJESS_DAEMON_URL) to perform rollback.")
		return
	}
	if status == http.StatusNotFound || status == http.StatusMethodNotAllowed {
		PrintWarn("Your running Unjess daemon does not support /api/harness/updates/rollback yet (older daemon version).")
		PrintInfo("Run /update apply to upgrade the daemon, then retry /rollback.")
		return
	}
	if status >= 400 {
		PrintError(fmt.Sprintf("Rollback failed (HTTP %d): %s", status, extractAPIError(data)))
		return
	}

	var res map[string]any
	_ = json.Unmarshal(data, &res)
	msg := fmt.Sprint(res["message"])
	if msg == "" || msg == "<nil>" {
		msg = fmt.Sprintf("Rollback to %s initiated successfully.", targetDesc)
	}
	PrintSuccess(msg)
}

func handleUpdateUnpin(sess *CommandSession) {
	if sess == nil || sess.Settings == nil {
		PrintWarn("Settings not initialized.")
		return
	}
	if err := config.ApplySettingsUpdate(sess.Settings, map[string]any{"pinned_version": ""}); err != nil {
		PrintWarn(fmt.Sprintf("This Unjess build does not yet support pinned_version in settings: %v", err))
		return
	}
	_ = config.SaveConfig(sess.Settings)
	if sess.HM != nil {
		sess.HM.UpdateSettings(sess.Settings)
	}
	PrintSuccess("Version pin cleared. Normal update checks resumed.")
}

func extractAPIError(data []byte) string {
	var m map[string]any
	if err := json.Unmarshal(data, &m); err == nil {
		if e, ok := m["error"].(string); ok && e != "" {
			return e
		}
		if e, ok := m["message"].(string); ok && e != "" {
			return e
		}
	}
	s := strings.TrimSpace(string(data))
	if s == "" {
		return "unknown error"
	}
	return TruncateRunes(s, 180)
}
