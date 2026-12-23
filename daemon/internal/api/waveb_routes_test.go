package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync/atomic"
	"testing"

	"unjess-daemon/internal/config"
	"unjess-daemon/internal/updater"
)

func setTempHome(t *testing.T) string {
	t.Helper()
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("USERPROFILE", fakeHome)
	return fakeHome
}

func doJSONReq(t *testing.T, handler http.Handler, method, target string, payload any) *httptest.ResponseRecorder {
	t.Helper()
	var body *bytes.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("failed marshaling payload for %s %s: %v", method, target, err)
		}
		body = bytes.NewReader(b)
	} else {
		body = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, target, body)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	return w
}

func decodeJSONMap(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.NewDecoder(w.Body).Decode(&m); err != nil {
		t.Fatalf("failed decoding JSON (status %d): %v; body=%s", w.Code, err, w.Body.String())
	}
	return m
}

func TestWaveBSkillsRoutes(t *testing.T) {
	setTempHome(t)
	srv, wsDir := setupTestServer(t)
	defer os.RemoveAll(wsDir)
	handler := srv.corsMiddleware(srv.authMiddleware(srv.Routes()))

	// 1. Create a workspace skill.
	wSave := doJSONReq(t, handler, http.MethodPost, "/api/harness/skills", map[string]any{
		"name":         "demo-skill",
		"description":  "Demo updatable skill",
		"instructions": "# Demo\nInitial content.\n",
		"scope":        "workspace",
		"workspace":    wsDir,
	})
	if wSave.Code != http.StatusOK {
		t.Fatalf("save skill failed: %d %s", wSave.Code, wSave.Body.String())
	}

	// 2. Link-repo validation errors return 400/404 cleanly.
	if w := doJSONReq(t, handler, http.MethodPost, "/api/harness/skills/link-repo", map[string]any{
		"repo_url":  "https://github.com/octocat/demo-skill",
		"workspace": wsDir,
	}); w.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for missing slug, got %d: %s", w.Code, w.Body.String())
	}
	if w := doJSONReq(t, handler, http.MethodPost, "/api/harness/skills/link-repo", map[string]any{
		"slug":      "demo-skill",
		"workspace": wsDir,
	}); w.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for missing repo_url, got %d: %s", w.Code, w.Body.String())
	}
	if w := doJSONReq(t, handler, http.MethodPost, "/api/harness/skills/link-repo", map[string]any{
		"slug":      "demo-skill",
		"repo_url":  "file:///etc/passwd",
		"workspace": wsDir,
	}); w.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for non-https repo_url, got %d: %s", w.Code, w.Body.String())
	}
	if w := doJSONReq(t, handler, http.MethodPost, "/api/harness/skills/link-repo", map[string]any{
		"slug":      "does-not-exist",
		"repo_url":  "https://github.com/octocat/demo-skill",
		"workspace": wsDir,
	}); w.Code != http.StatusNotFound {
		t.Errorf("expected 404 for unknown skill, got %d: %s", w.Code, w.Body.String())
	}

	// 3. Valid link-repo writes sidecar metadata.
	wLink := doJSONReq(t, handler, http.MethodPost, "/api/harness/skills/link-repo", map[string]any{
		"slug":      "demo-skill",
		"repo_url":  "https://github.com/octocat/demo-skill",
		"subpath":   "skills/demo",
		"ref":       "main",
		"workspace": wsDir,
	})
	if wLink.Code != http.StatusOK {
		t.Fatalf("expected 200 from link-repo, got %d: %s", wLink.Code, wLink.Body.String())
	}
	linkResp := decodeJSONMap(t, wLink)
	if linkResp["status"] != "ok" {
		t.Errorf("expected status ok, got %v", linkResp["status"])
	}
	sc, ok := linkResp["sidecar"].(map[string]any)
	if !ok {
		t.Fatalf("expected sidecar object, got %T", linkResp["sidecar"])
	}
	if sc["source_type"] != "github" || sc["subpath"] != "skills/demo" || sc["ref"] != "main" {
		t.Errorf("unexpected sidecar fields: %+v", sc)
	}

	// 4. Create an untracked local skill and check-updates on it (offline-safe).
	wLocal := doJSONReq(t, handler, http.MethodPost, "/api/harness/skills", map[string]any{
		"name":         "local-only",
		"description":  "Untracked local skill",
		"instructions": "# Local\nPure local.\n",
		"scope":        "workspace",
		"workspace":    wsDir,
	})
	if wLocal.Code != http.StatusOK {
		t.Fatalf("save local-only failed: %d %s", wLocal.Code, wLocal.Body.String())
	}
	wCheck := doJSONReq(t, handler, http.MethodPost, "/api/harness/skills/check-updates", map[string]any{
		"slug":      "local-only",
		"workspace": wsDir,
	})
	if wCheck.Code != http.StatusOK {
		t.Fatalf("check-updates failed: %d %s", wCheck.Code, wCheck.Body.String())
	}
	checkResp := decodeJSONMap(t, wCheck)
	if checkResp["status"] != "ok" {
		t.Errorf("expected status ok, got %v", checkResp["status"])
	}
	updates, ok := checkResp["updates"].([]any)
	if !ok || len(updates) != 1 {
		t.Fatalf("expected 1 update status entry, got %#v", checkResp["updates"])
	}
	firstUpd := updates[0].(map[string]any)
	if firstUpd["slug"] != "local-only" || firstUpd["untracked"] != true || firstUpd["updatable"] != false {
		t.Errorf("unexpected untracked status: %+v", firstUpd)
	}

	// 5. Modify linked skill locally -> POST /api/harness/skills/update returns 409 Conflict with exact shape.
	skillMDPath := filepath.Join(wsDir, ".agents", "skills", "demo-skill", "SKILL.md")
	if err := os.WriteFile(skillMDPath, []byte("---\nname: \"demo-skill\"\n---\n\n# Demo\nLocally edited!\n"), 0644); err != nil {
		t.Fatalf("failed editing SKILL.md: %v", err)
	}
	wConflict := doJSONReq(t, handler, http.MethodPost, "/api/harness/skills/update", map[string]any{
		"slug":      "demo-skill",
		"workspace": wsDir,
	})
	if wConflict.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict for locally modified skill, got %d: %s", wConflict.Code, wConflict.Body.String())
	}
	conflictResp := decodeJSONMap(t, wConflict)
	if conflictResp["status"] != "conflict" {
		t.Errorf("expected status=conflict, got %v", conflictResp["status"])
	}
	if conflictResp["slug"] != "demo-skill" {
		t.Errorf("expected slug=demo-skill, got %v", conflictResp["slug"])
	}
	modFiles, ok := conflictResp["modified_files"].([]any)
	if !ok || !slices.ContainsFunc(modFiles, func(v any) bool { return v == "SKILL.md" }) {
		t.Errorf("expected modified_files to contain SKILL.md, got %#v", conflictResp["modified_files"])
	}
	if _, ok := conflictResp["added_files"].([]any); !ok {
		t.Errorf("expected added_files array, got %#v", conflictResp["added_files"])
	}
	if _, ok := conflictResp["removed_files"].([]any); !ok {
		t.Errorf("expected removed_files array, got %#v", conflictResp["removed_files"])
	}
	if s, _ := conflictResp["summary"].(string); s == "" {
		t.Errorf("expected non-empty summary")
	}
	if e, _ := conflictResp["error"].(string); e == "" {
		t.Errorf("expected non-empty error")
	}

	// 6. Update validation errors.
	if w := doJSONReq(t, handler, http.MethodPost, "/api/harness/skills/update", map[string]any{"workspace": wsDir}); w.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for missing slug on update, got %d", w.Code)
	}
	if w := doJSONReq(t, handler, http.MethodPost, "/api/harness/skills/update", map[string]any{"slug": "../escape", "workspace": wsDir}); w.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for traversal slug on update, got %d", w.Code)
	}
	if w := doJSONReq(t, handler, http.MethodPost, "/api/harness/skills/update", map[string]any{"slug": "missing-skill", "workspace": wsDir}); w.Code != http.StatusNotFound {
		t.Errorf("expected 404 for unknown slug on update, got %d", w.Code)
	}

	// 7. Update-all skips untracked and reports conflict for locally edited demo-skill (offline-safe).
	wAll := doJSONReq(t, handler, http.MethodPost, "/api/harness/skills/update-all", map[string]any{
		"workspace": wsDir,
	})
	if wAll.Code != http.StatusOK {
		t.Fatalf("expected 200 from update-all, got %d: %s", wAll.Code, wAll.Body.String())
	}
	allResp := decodeJSONMap(t, wAll)
	if allResp["status"] != "ok" {
		t.Errorf("expected status ok, got %v", allResp["status"])
	}
	results, ok := allResp["results"].([]any)
	if !ok || len(results) != 2 {
		t.Fatalf("expected 2 update-all results, got %#v", allResp["results"])
	}
	statusBySlug := map[string]string{}
	for _, item := range results {
		rm := item.(map[string]any)
		statusBySlug[rm["slug"].(string)] = rm["status"].(string)
	}
	if statusBySlug["local-only"] != "skipped" {
		t.Errorf("expected local-only skipped, got %q", statusBySlug["local-only"])
	}
	if statusBySlug["demo-skill"] != "conflict" {
		t.Errorf("expected demo-skill conflict, got %q", statusBySlug["demo-skill"])
	}

	// 8. DeleteSkill validation errors return 400 instead of 500.
	outsidePath := filepath.Join(t.TempDir(), "not-a-skill")
	reqDelOutside := httptest.NewRequest(http.MethodDelete, "/api/harness/skills?path="+outsidePath, nil)
	wDelOutside := httptest.NewRecorder()
	handler.ServeHTTP(wDelOutside, reqDelOutside)
	if wDelOutside.Code != http.StatusBadRequest {
		t.Errorf("expected 400 deleting path outside skills root, got %d: %s", wDelOutside.Code, wDelOutside.Body.String())
	}
	reqDelTrav := httptest.NewRequest(http.MethodDelete, "/api/harness/skills?name=..%2Fevil", nil)
	wDelTrav := httptest.NewRecorder()
	handler.ServeHTTP(wDelTrav, reqDelTrav)
	if wDelTrav.Code != http.StatusBadRequest {
		t.Errorf("expected 400 deleting traversal skill name, got %d: %s", wDelTrav.Code, wDelTrav.Body.String())
	}
}

func TestWaveBUpdatesReleasesBackupsRollbackUnpin(t *testing.T) {
	srv, wsDir := setupTestServer(t)
	defer os.RemoveAll(wsDir)
	handler := srv.corsMiddleware(srv.authMiddleware(srv.Routes()))

	rbDir := t.TempDir()
	updater.SetRollbackDir(rbDir)
	t.Cleanup(func() {
		updater.SetRollbackDir("")
		updater.SetGitHubReleasesAPIURL("")
		updater.ClearReleasesCache()
	})

	var ghHits atomic.Int32
	mockGH := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ghHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		digest := "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{
				"tag_name":     "v3.3.13",
				"name":         "Unjess v3.3.13",
				"published_at": "2026-12-18T00:00:00Z",
				"body":         "Latest release",
				"assets": []map[string]any{
					{"name": "Unjess.exe", "browser_download_url": "https://example.com/Unjess.exe", "size": 100, "digest": digest},
					{"name": "unjessd.exe", "browser_download_url": "https://example.com/unjessd.exe", "size": 100, "digest": digest},
					{"name": "unjess-cli.exe", "browser_download_url": "https://example.com/unjess-cli.exe", "size": 100, "digest": digest},
					{"name": "unjess-linux-desktop-amd64", "browser_download_url": "https://example.com/unjess-linux-desktop-amd64", "size": 100, "digest": digest},
					{"name": "unjessd-linux-amd64", "browser_download_url": "https://example.com/unjessd-linux-amd64", "size": 100, "digest": digest},
					{"name": "unjess-linux-amd64", "browser_download_url": "https://example.com/unjess-linux-amd64", "size": 100, "digest": digest},
				},
			},
			{
				"tag_name":     "v3.3.12",
				"name":         "Unjess v3.3.12",
				"published_at": "2026-12-16T00:00:00Z",
				"body":         "Previous release",
				"assets": []map[string]any{
					{"name": "Unjess.exe", "browser_download_url": "https://example.com/Unjess.exe", "size": 90, "digest": digest},
					{"name": "unjessd.exe", "browser_download_url": "https://example.com/unjessd.exe", "size": 90, "digest": digest},
					{"name": "unjess-cli.exe", "browser_download_url": "https://example.com/unjess-cli.exe", "size": 90, "digest": digest},
				},
			},
		})
	}))
	defer mockGH.Close()
	updater.SetGitHubReleasesAPIURL(mockGH.URL)

	// 1. GET /api/harness/updates/releases (caches result).
	wRel1 := doJSONReq(t, handler, http.MethodGet, "/api/harness/updates/releases", nil)
	if wRel1.Code != http.StatusOK {
		t.Fatalf("expected 200 from releases, got %d: %s", wRel1.Code, wRel1.Body.String())
	}
	relResp := decodeJSONMap(t, wRel1)
	if relResp["status"] != "ok" || relResp["current_version"] != updater.CurrentVersion {
		t.Errorf("unexpected releases header: %+v", relResp)
	}
	releases, ok := relResp["releases"].([]any)
	if !ok || len(releases) != 2 {
		t.Fatalf("expected 2 releases, got %#v", relResp["releases"])
	}
	if _, ok := relResp["backups"].([]any); !ok {
		t.Errorf("expected backups array, got %#v", relResp["backups"])
	}
	if ghHits.Load() != 1 {
		t.Errorf("expected 1 GitHub API hit, got %d", ghHits.Load())
	}

	// Second call hits cache; ?refresh=1 clears cache and hits mock server again.
	_ = doJSONReq(t, handler, http.MethodGet, "/api/harness/updates/releases", nil)
	if ghHits.Load() != 1 {
		t.Errorf("expected cached call to stay at 1 hit, got %d", ghHits.Load())
	}
	_ = doJSONReq(t, handler, http.MethodGet, "/api/harness/updates/releases?refresh=1", nil)
	if ghHits.Load() != 2 {
		t.Errorf("expected refresh=1 to trigger 2nd hit, got %d", ghHits.Load())
	}

	// 2. Snapshot a valid local fake binary for version 3.3.12 and rollback via HTTP API.
	binDir := t.TempDir()
	binName := "unjess-cli"
	header := []byte("\x7fELF-old-v3.3.12-binary-payload")
	newHeader := []byte("\x7fELF-new-v3.3.13-binary-payload")
	if runtime.GOOS == "windows" {
		binName = "unjess-cli.exe"
		header = []byte("MZ-old-v3.3.12-binary-payload")
		newHeader = []byte("MZ-new-v3.3.13-binary-payload")
	}
	fakeBin := filepath.Join(binDir, binName)
	if err := os.WriteFile(fakeBin, header, 0755); err != nil {
		t.Fatalf("write fake binary: %v", err)
	}
	if _, err := updater.SnapshotCurrentVersion("3.3.12", []string{fakeBin}, 5); err != nil {
		t.Fatalf("snapshot 3.3.12: %v", err)
	}
	if err := os.WriteFile(fakeBin, newHeader, 0755); err != nil {
		t.Fatalf("overwrite fake binary: %v", err)
	}

	// 3. GET /api/harness/updates/backups lists 3.3.12 and rollback_dir.
	wBak := doJSONReq(t, handler, http.MethodGet, "/api/harness/updates/backups", nil)
	if wBak.Code != http.StatusOK {
		t.Fatalf("expected 200 from backups, got %d: %s", wBak.Code, wBak.Body.String())
	}
	bakResp := decodeJSONMap(t, wBak)
	if bakResp["rollback_dir"] != rbDir {
		t.Errorf("expected rollback_dir=%q, got %v", rbDir, bakResp["rollback_dir"])
	}
	backups, ok := bakResp["backups"].([]any)
	if !ok || len(backups) != 1 {
		t.Fatalf("expected 1 backup, got %#v", bakResp["backups"])
	}

	// 4. Rollback validation errors.
	if w := doJSONReq(t, handler, http.MethodPost, "/api/harness/updates/rollback", map[string]any{}); w.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for missing version, got %d", w.Code)
	}
	if w := doJSONReq(t, handler, http.MethodPost, "/api/harness/updates/rollback", map[string]any{"version": "3.3.12", "source": "invalid"}); w.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for invalid source, got %d", w.Code)
	}
	if w := doJSONReq(t, handler, http.MethodPost, "/api/harness/updates/rollback", map[string]any{"version": "0.0.1", "source": "backup"}); w.Code != http.StatusNotFound {
		t.Errorf("expected 404 for missing backup, got %d: %s", w.Code, w.Body.String())
	}

	// 5. Execute verified local backup rollback (pin defaults to true, restart defaults to false).
	wRoll := doJSONReq(t, handler, http.MethodPost, "/api/harness/updates/rollback", map[string]any{
		"version": "3.3.12",
		"source":  "backup",
	})
	if wRoll.Code != http.StatusOK {
		t.Fatalf("expected 200 from rollback, got %d: %s", wRoll.Code, wRoll.Body.String())
	}
	rollResp := decodeJSONMap(t, wRoll)
	if rollResp["status"] != "ok" || rollResp["source"] != "backup" || rollResp["updated_to"] != "3.3.12" {
		t.Errorf("unexpected rollback response: %+v", rollResp)
	}
	if rollResp["pinned"] != true || rollResp["pinned_version"] != "3.3.12" {
		t.Errorf("expected pin default true to pin 3.3.12, got %+v", rollResp)
	}
	if rollResp["sha256_verified"] != true || rollResp["restarting"] != false {
		t.Errorf("expected sha256_verified=true and restarting=false, got %+v", rollResp)
	}
	restored, err := os.ReadFile(fakeBin)
	if err != nil {
		t.Fatalf("read restored binary: %v", err)
	}
	if !bytes.Equal(restored, header) {
		t.Errorf("restored binary mismatch: got %q, want %q", restored, header)
	}

	// 6. POST /api/harness/updates/unpin clears pinned version.
	wUnpin := doJSONReq(t, handler, http.MethodPost, "/api/harness/updates/unpin", nil)
	if wUnpin.Code != http.StatusOK {
		t.Fatalf("expected 200 from unpin, got %d: %s", wUnpin.Code, wUnpin.Body.String())
	}
	unpinResp := decodeJSONMap(t, wUnpin)
	if unpinResp["status"] != "ok" || unpinResp["pinned"] != false || unpinResp["pinned_version"] != "" {
		t.Errorf("unexpected unpin response: %+v", unpinResp)
	}
	if got := updater.GetPinnedVersion(); got != "" {
		t.Errorf("expected pinned version cleared, got %q", got)
	}

	// 7. Releases endpoint returns 502 with local backups preserved when GitHub API fails.
	failGH := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "upstream failure", http.StatusInternalServerError)
	}))
	defer failGH.Close()
	updater.SetGitHubReleasesAPIURL(failGH.URL)
	wFailRel := doJSONReq(t, handler, http.MethodGet, "/api/harness/updates/releases?refresh=1", nil)
	if wFailRel.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 when GitHub releases API fails, got %d: %s", wFailRel.Code, wFailRel.Body.String())
	}
	failResp := decodeJSONMap(t, wFailRel)
	if failResp["status"] != "error" || failResp["current_version"] != updater.CurrentVersion {
		t.Errorf("unexpected 502 releases payload: %+v", failResp)
	}
	if _, ok := failResp["backups"].([]any); !ok {
		t.Errorf("expected backups array even on 502, got %#v", failResp["backups"])
	}
}

func TestWaveBNetworkInfoPinRedaction(t *testing.T) {
	srv, wsDir := setupTestServer(t)
	defer os.RemoveAll(wsDir)
	srv.Settings.MobilePin = "9876"
	srv.Settings.EnablePinAuth = false
	handler := srv.corsMiddleware(srv.authMiddleware(srv.Routes()))

	// 1. Loopback caller receives pin.
	reqLoop := httptest.NewRequest(http.MethodGet, "/api/harness/network-info", nil)
	reqLoop.RemoteAddr = "127.0.0.1:50001"
	wLoop := httptest.NewRecorder()
	handler.ServeHTTP(wLoop, reqLoop)
	if wLoop.Code != http.StatusOK {
		t.Fatalf("loopback network-info failed: %d", wLoop.Code)
	}
	loopResp := decodeJSONMap(t, wLoop)
	if loopResp["pin"] != "9876" {
		t.Errorf("expected loopback to see pin '9876', got %#v", loopResp["pin"])
	}
	if loopResp["pin_required"] != false {
		t.Errorf("expected pin_required=false when EnablePinAuth is false, got %#v", loopResp["pin_required"])
	}

	// 2. Unauthenticated non-loopback caller NEVER sees plaintext pin (even if EnablePinAuth is false).
	for _, ep := range []string{"/api/harness/network-info", "/api/studio/network-info"} {
		reqLAN := httptest.NewRequest(http.MethodGet, ep, nil)
		reqLAN.RemoteAddr = "192.168.1.44:50002"
		wLAN := httptest.NewRecorder()
		handler.ServeHTTP(wLAN, reqLAN)
		if wLAN.Code != http.StatusOK {
			t.Fatalf("LAN %s failed: %d", ep, wLAN.Code)
		}
		lanResp := decodeJSONMap(t, wLAN)
		if _, leaked := lanResp["pin"]; leaked {
			t.Errorf("security violation: %s leaked pin to unauthenticated LAN caller: %+v", ep, lanResp)
		}
		if lanResp["pin_required"] != true {
			t.Errorf("expected pin_required=true for unauthenticated LAN caller on %s, got %#v", ep, lanResp["pin_required"])
		}
	}

	// 3. Reverse-proxied loopback caller does NOT see pin.
	reqProxy := httptest.NewRequest(http.MethodGet, "/api/harness/network-info", nil)
	reqProxy.RemoteAddr = "127.0.0.1:50003"
	reqProxy.Header.Set("X-Forwarded-For", "10.0.0.9")
	wProxy := httptest.NewRecorder()
	handler.ServeHTTP(wProxy, reqProxy)
	proxyResp := decodeJSONMap(t, wProxy)
	if _, leaked := proxyResp["pin"]; leaked {
		t.Errorf("security violation: proxied request leaked pin: %+v", proxyResp)
	}
	if proxyResp["pin_required"] != true {
		t.Errorf("expected pin_required=true for proxied caller, got %#v", proxyResp["pin_required"])
	}

	// 4. Authenticated non-loopback caller (valid X-Pin when EnablePinAuth=true) receives pin.
	srv.Settings.EnablePinAuth = true
	reqAuth := httptest.NewRequest(http.MethodGet, "/api/harness/network-info", nil)
	reqAuth.RemoteAddr = "192.168.1.44:50004"
	reqAuth.Header.Set("X-Pin", "9876")
	wAuth := httptest.NewRecorder()
	handler.ServeHTTP(wAuth, reqAuth)
	if wAuth.Code != http.StatusOK {
		t.Fatalf("authenticated LAN network-info failed: %d %s", wAuth.Code, wAuth.Body.String())
	}
	authResp := decodeJSONMap(t, wAuth)
	if authResp["pin"] != "9876" || authResp["pin_required"] != true {
		t.Errorf("expected pin='9876' and pin_required=true for authorized caller, got %+v", authResp)
	}
}

func TestWaveBSettingsAndModelsPassThrough(t *testing.T) {
	srv, wsDir := setupTestServer(t)
	defer os.RemoveAll(wsDir)
	handler := srv.corsMiddleware(srv.authMiddleware(srv.Routes()))

	// 1. Save secret keys + unsafe mobile configuration.
	wSave := doJSONReq(t, handler, http.MethodPost, "/api/studio/settings", map[string]any{
		"openai_api_key":    "sk-waveb-secret-value-9876",
		"anthropic_api_key": "sk-ant-waveb-keep-4321",
		"mobile_enabled":    true,
		"enable_pin_auth":   false,
	})
	if wSave.Code != http.StatusOK {
		t.Fatalf("save settings failed: %d %s", wSave.Code, wSave.Body.String())
	}

	// 2. GET redacts secret, exposes has_openai_key, api_key_hints, and network_auth_warning.
	wGet := doJSONReq(t, handler, http.MethodGet, "/api/studio/settings", nil)
	if wGet.Code != http.StatusOK {
		t.Fatalf("get settings failed: %d %s", wGet.Code, wGet.Body.String())
	}
	getResp := decodeJSONMap(t, wGet)
	if getResp["openai_api_key"] != config.RedactedKeyPlaceholder {
		t.Errorf("expected redacted openai_api_key, got %#v", getResp["openai_api_key"])
	}
	if getResp["has_openai_key"] != true {
		t.Errorf("expected has_openai_key=true, got %#v", getResp["has_openai_key"])
	}
	if warn, _ := getResp["network_auth_warning"].(string); warn == "" {
		t.Errorf("expected non-empty network_auth_warning when mobile_enabled=true and PIN disabled")
	}

	// 3. Echoing redacted placeholder preserves stored secret.
	wPreserve := doJSONReq(t, handler, http.MethodPost, "/api/studio/settings", map[string]any{
		"openai_api_key": config.RedactedKeyPlaceholder,
		"verbosity":      "minimal",
	})
	if wPreserve.Code != http.StatusOK {
		t.Fatalf("preserve settings failed: %d", wPreserve.Code)
	}
	if got := srv.Settings.APIKeys["openai"]; got != "sk-waveb-secret-value-9876" {
		t.Errorf("expected redacted placeholder to preserve real key, got %q", got)
	}

	// 4. Models endpoint passes through modelreg metadata before clearing key.
	wModels := doJSONReq(t, handler, http.MethodGet, "/api/studio/models", nil)
	if wModels.Code != http.StatusOK {
		t.Fatalf("get models failed: %d %s", wModels.Code, wModels.Body.String())
	}
	modelsResp := decodeJSONMap(t, wModels)
	for _, field := range []string{"defaults", "effort_tiers", "providers", "models"} {
		if _, ok := modelsResp[field]; !ok {
			t.Errorf("expected modelreg field %q in /api/studio/models response", field)
		}
	}
	if modelsList, ok := modelsResp["models"].([]any); ok && len(modelsList) > 0 {
		first := modelsList[0].(map[string]any)
		for _, mf := range []string{"context_window", "auto_compact_tokens", "wire_mode", "pricing"} {
			if _, ok := first[mf]; !ok {
				t.Errorf("expected model entry field %q in %+v", mf, first)
			}
		}
	}

	// 5. ClearKeySentinel deletes stored secret (with another key retained; note config/storage.go:303-315
	// resurrects keys from keys.yaml if the very last key is cleared before SaveKeys runs).
	wClear := doJSONReq(t, handler, http.MethodPost, "/api/studio/settings", map[string]any{
		"openai_api_key": config.ClearKeySentinel,
	})
	if wClear.Code != http.StatusOK {
		t.Fatalf("clear settings failed: %d", wClear.Code)
	}
	clearResp := decodeJSONMap(t, wClear)
	if clearResp["has_openai_key"] != false || clearResp["openai_api_key"] != "" {
		t.Errorf("expected openai key cleared, got has=%v val=%v", clearResp["has_openai_key"], clearResp["openai_api_key"])
	}
	if clearResp["has_anthropic_key"] != true {
		t.Errorf("expected unrelated anthropic key retained, got %#v", clearResp["has_anthropic_key"])
	}
}

func TestWaveBMCPEagerAndSummaries(t *testing.T) {
	setTempHome(t)
	srv, wsDir := setupTestServer(t)
	defer os.RemoveAll(wsDir)
	handler := srv.corsMiddleware(srv.authMiddleware(srv.Routes()))

	// 1. Save MCP server with eager=true and eager_tools.
	wSave := doJSONReq(t, handler, http.MethodPost, "/api/harness/mcp", map[string]any{
		"name":        "docs",
		"command":     "npx",
		"args":        []string{"-y", "docs-server"},
		"enabled":     true,
		"eager":       true,
		"eager_tools": []string{" read_doc ", "read_doc", ""},
		"description": "Documentation lookup server",
	})
	if wSave.Code != http.StatusOK {
		t.Fatalf("save mcp failed: %d %s", wSave.Code, wSave.Body.String())
	}
	saveResp := decodeJSONMap(t, wSave)
	savedSrv := saveResp["server"].(map[string]any)
	if savedSrv["eager"] != true {
		t.Errorf("expected eager=true, got %#v", savedSrv["eager"])
	}
	if et, ok := savedSrv["eager_tools"].([]any); !ok || len(et) != 1 || et[0] != "read_doc" {
		t.Errorf("expected deduped eager_tools=[read_doc], got %#v", savedSrv["eager_tools"])
	}

	// 2. GET /api/harness/mcp and /summaries expose eager=true.
	wList := doJSONReq(t, handler, http.MethodGet, "/api/harness/mcp", nil)
	if wList.Code != http.StatusOK {
		t.Fatalf("list mcp failed: %d", wList.Code)
	}
	listResp := decodeJSONMap(t, wList)
	servers := listResp["servers"].([]any)
	if len(servers) != 1 || servers[0].(map[string]any)["eager"] != true {
		t.Fatalf("expected docs server with eager=true, got %#v", servers)
	}

	wSum := doJSONReq(t, handler, http.MethodGet, "/api/harness/mcp/summaries", nil)
	if wSum.Code != http.StatusOK {
		t.Fatalf("mcp summaries failed: %d %s", wSum.Code, wSum.Body.String())
	}
	sumResp := decodeJSONMap(t, wSum)
	sumServers := sumResp["servers"].([]any)
	if len(sumServers) != 1 || sumServers[0].(map[string]any)["eager"] != true {
		t.Fatalf("expected docs summary with eager=true, got %#v", sumServers)
	}

	// 3. Toggle eager=false via POST /api/harness/mcp/eager (explicitly serialized, not omitted).
	wTog := doJSONReq(t, handler, http.MethodPost, "/api/harness/mcp/eager", map[string]any{
		"name":  "docs",
		"eager": false,
	})
	if wTog.Code != http.StatusOK {
		t.Fatalf("toggle eager failed: %d %s", wTog.Code, wTog.Body.String())
	}
	togSrv := decodeJSONMap(t, wTog)["server"].(map[string]any)
	eagerVal, present := togSrv["eager"]
	if !present || eagerVal != false {
		t.Errorf("expected explicit eager=false, got present=%v val=%#v", present, eagerVal)
	}

	// Confirm persisted in GET /mcp and /summaries.
	wSum2 := doJSONReq(t, handler, http.MethodGet, "/api/harness/mcp/summaries", nil)
	sum2 := decodeJSONMap(t, wSum2)["servers"].([]any)
	if sum2[0].(map[string]any)["eager"] != false {
		t.Errorf("expected summary eager=false after toggle, got %#v", sum2[0])
	}

	// 4. Validation errors.
	if w := doJSONReq(t, handler, http.MethodPost, "/api/harness/mcp/eager", map[string]any{"eager": true}); w.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for missing name, got %d", w.Code)
	}
	if w := doJSONReq(t, handler, http.MethodPost, "/api/harness/mcp/eager", map[string]any{"name": "docs"}); w.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for missing eager flag, got %d", w.Code)
	}
	if w := doJSONReq(t, handler, http.MethodPost, "/api/harness/mcp/eager", map[string]any{"name": "ghost", "eager": true}); w.Code != http.StatusNotFound {
		t.Errorf("expected 404 for unknown server, got %d", w.Code)
	}
}

func TestWaveBCompactRoute(t *testing.T) {
	srv, wsDir := setupTestServer(t)
	defer os.RemoveAll(wsDir)
	handler := srv.corsMiddleware(srv.authMiddleware(srv.Routes()))

	wConv := doJSONReq(t, handler, http.MethodPost, "/api/harness/conversations", map[string]any{
		"title":     "Compact Route Test",
		"workspace": wsDir,
	})
	if wConv.Code != http.StatusOK {
		t.Fatalf("create conversation failed: %d %s", wConv.Code, wConv.Body.String())
	}
	convID := decodeJSONMap(t, wConv)["conversation"].(map[string]any)["id"].(string)

	for _, ep := range []struct {
		path string
		body map[string]any
	}{
		{path: "/api/harness/compact", body: map[string]any{"conv_id": convID}},
		{path: "/api/harness/conversations/" + convID + "/compact", body: map[string]any{}},
	} {
		w := doJSONReq(t, handler, http.MethodPost, ep.path, ep.body)
		if w.Code != http.StatusOK {
			t.Fatalf("compact %s failed: %d %s", ep.path, w.Code, w.Body.String())
		}
		resp := decodeJSONMap(t, w)
		for _, field := range []string{"status", "conv_id", "compacted", "before_tokens", "after_tokens", "saved_tokens", "compacted_up_to", "conversation"} {
			if _, ok := resp[field]; !ok {
				t.Errorf("expected field %q in %s response, got %+v", field, ep.path, resp)
			}
		}
		if resp["status"] != "ok" || resp["conv_id"] != convID {
			t.Errorf("unexpected compact response on %s: %+v", ep.path, resp)
		}
	}

	wBad := doJSONReq(t, handler, http.MethodPost, "/api/harness/compact", map[string]any{"conv_id": "conv_missing"})
	if wBad.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for missing conversation, got %d: %s", wBad.Code, wBad.Body.String())
	}
}
