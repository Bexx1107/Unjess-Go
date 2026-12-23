package updater

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unicode/utf16"
)

func setupIsolatedUpdater(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	SetRollbackDir(filepath.Join(dir, "rollback"))
	ClearReleasesCache()
	t.Cleanup(func() {
		SetRollbackDir("")
		SetGitHubReleasesAPIURL("")
		ClearReleasesCache()
	})
	return dir
}

func TestApplyUpdateToTargetRejectsMissingSHA256(t *testing.T) {
	dir := setupIsolatedUpdater(t)
	targetExe := filepath.Join(dir, "Unjess.exe")
	orig := []byte("MZ_ORIG_SAFE_BINARY")
	if err := os.WriteFile(targetExe, orig, 0755); err != nil {
		t.Fatal(err)
	}

	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bin" {
			_, _ = w.Write([]byte("MZ_UNVERIFIED_PAYLOAD"))
			return
		}
		_ = json.NewEncoder(w).Encode(VersionManifest{
			Version:     "9.9.9",
			DownloadURL: ts.URL + "/bin",
		})
	}))
	defer ts.Close()

	if _, err := ApplyUpdateToTarget(ts.URL, targetExe); err == nil {
		t.Fatalf("expected error when SHA-256 digest is missing, got nil")
	}
	got, _ := os.ReadFile(targetExe)
	if string(got) != string(orig) {
		t.Fatalf("original binary was modified on missing SHA-256")
	}
}

func TestApplyUpdateToTargetRejectsMismatchSHA256(t *testing.T) {
	dir := setupIsolatedUpdater(t)
	targetExe := filepath.Join(dir, "Unjess.exe")
	orig := []byte("MZ_ORIG_SAFE_BINARY")
	if err := os.WriteFile(targetExe, orig, 0755); err != nil {
		t.Fatal(err)
	}

	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bin" {
			_, _ = w.Write([]byte("MZ_TAMPERED_PAYLOAD"))
			return
		}
		_ = json.NewEncoder(w).Encode(VersionManifest{
			Version:     "9.9.9",
			DownloadURL: ts.URL + "/bin",
			SHA256:      CalculateSHA256([]byte("MZ_EXPECTED_PAYLOAD")),
		})
	}))
	defer ts.Close()

	_, err := ApplyUpdateToTarget(ts.URL, targetExe)
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "mismatch") {
		t.Fatalf("expected SHA-256 mismatch error, got: %v", err)
	}
	got, _ := os.ReadFile(targetExe)
	if string(got) != string(orig) {
		t.Fatalf("original binary was modified on hash mismatch")
	}
	if fileExists(targetExe + ".part") || fileExists(targetExe + ".staged") {
		t.Fatalf("leftover temp files found after hash mismatch")
	}
}

func TestApplyUpdateToTargetRejectsBadMagicHeader(t *testing.T) {
	dir := setupIsolatedUpdater(t)
	targetExe := filepath.Join(dir, "Unjess.exe")
	orig := []byte("MZ_ORIG_SAFE_BINARY")
	if err := os.WriteFile(targetExe, orig, 0755); err != nil {
		t.Fatal(err)
	}

	notPE := []byte("<html>404 not an exe</html>")
	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bin" {
			_, _ = w.Write(notPE)
			return
		}
		_ = json.NewEncoder(w).Encode(VersionManifest{
			Version:     "9.9.9",
			DownloadURL: ts.URL + "/bin",
			SHA256:      CalculateSHA256(notPE),
		})
	}))
	defer ts.Close()

	_, err := ApplyUpdateToTarget(ts.URL, targetExe)
	if err == nil || !strings.Contains(err.Error(), "PE header") {
		t.Fatalf("expected invalid PE header error, got: %v", err)
	}
	got, _ := os.ReadFile(targetExe)
	if string(got) != string(orig) {
		t.Fatalf("original binary was modified on invalid header")
	}
}

func TestSnapshotSaveAndLocalRollback(t *testing.T) {
	dir := setupIsolatedUpdater(t)
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0755); err != nil {
		t.Fatal(err)
	}

	desktopPath := filepath.Join(binDir, "Unjess.exe")
	daemonPath := filepath.Join(binDir, "unjessd.exe")
	v12Desktop := []byte("MZ_DESKTOP_V3_3_12")
	v12Daemon := []byte("MZ_DAEMON_V3_3_12")
	v13Desktop := []byte("MZ_DESKTOP_V3_3_13")
	v13Daemon := []byte("MZ_DAEMON_V3_3_13")

	if err := os.WriteFile(desktopPath, v12Desktop, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(daemonPath, v12Daemon, 0755); err != nil {
		t.Fatal(err)
	}

	manifest, err := SnapshotCurrentVersion("3.3.12", []string{desktopPath, daemonPath}, 5)
	if err != nil {
		t.Fatalf("SnapshotCurrentVersion failed: %v", err)
	}
	if manifest.Version != "3.3.12" || len(manifest.Files) != 2 {
		t.Fatalf("unexpected manifest: %+v", manifest)
	}

	// Simulate current installation now running v3.3.13
	if err := os.WriteFile(desktopPath, v13Desktop, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(daemonPath, v13Daemon, 0755); err != nil {
		t.Fatal(err)
	}

	res, err := RollbackWithOptions(context.Background(), RollbackOptions{
		Source:  "backup",
		Version: "v3.3.12",
		Pin:     true,
		Targets: map[string]string{
			"Unjess.exe":  desktopPath,
			"unjessd.exe": daemonPath,
		},
	})
	if err != nil {
		t.Fatalf("RollbackWithOptions failed: %v", err)
	}
	if res["source"] != "backup" || res["updated_to"] != "3.3.12" || res["pinned_version"] != "3.3.12" {
		t.Fatalf("unexpected rollback response: %+v", res)
	}

	gotDesktop, _ := os.ReadFile(desktopPath)
	gotDaemon, _ := os.ReadFile(daemonPath)
	if string(gotDesktop) != string(v12Desktop) || string(gotDaemon) != string(v12Daemon) {
		t.Fatalf("rolled back binaries mismatch: desktop=%q daemon=%q", gotDesktop, gotDaemon)
	}

	// Verify the overwritten current version was automatically snapshotted too.
	backups, err := ListLocalBackups()
	if err != nil {
		t.Fatalf("ListLocalBackups failed: %v", err)
	}
	foundCurrent := false
	for _, b := range backups {
		if b.Version == CurrentVersion {
			foundCurrent = true
		}
	}
	if !foundCurrent {
		t.Fatalf("expected rollback to snapshot current version %s before overwriting", CurrentVersion)
	}
}

func TestSnapshotCorruptionRejected(t *testing.T) {
	dir := setupIsolatedUpdater(t)
	desktopPath := filepath.Join(dir, "Unjess.exe")
	orig := []byte("MZ_CURRENT_GOOD")
	if err := os.WriteFile(desktopPath, orig, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := SnapshotCurrentVersion("3.3.10", []string{desktopPath}, 5); err != nil {
		t.Fatal(err)
	}

	// Corrupt cached snapshot payload
	cachedFile := filepath.Join(RollbackDir(), "3.3.10", "files", "Unjess.exe")
	if err := os.WriteFile(cachedFile, []byte("MZ_CORRUPTED"), 0755); err != nil {
		t.Fatal(err)
	}

	_, err := RollbackWithOptions(context.Background(), RollbackOptions{
		Source:  "backup",
		Version: "3.3.10",
		Targets: map[string]string{"Unjess.exe": desktopPath},
	})
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "mismatch") {
		t.Fatalf("expected corruption mismatch error, got: %v", err)
	}
	got, _ := os.ReadFile(desktopPath)
	if string(got) != string(orig) {
		t.Fatalf("current binary modified despite corrupted snapshot")
	}
}

func TestSnapshotRetentionLimit(t *testing.T) {
	dir := setupIsolatedUpdater(t)
	bin := filepath.Join(dir, "Unjess.exe")
	if err := os.WriteFile(bin, []byte("MZ_DATA"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := SetPinnedVersion("3.3.0"); err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 7; i++ {
		ver := fmt.Sprintf("3.3.%d", i)
		if _, err := SnapshotCurrentVersion(ver, []string{bin}, 5); err != nil {
			t.Fatalf("snapshot %s failed: %v", ver, err)
		}
	}

	backups, err := ListLocalBackups()
	if err != nil {
		t.Fatal(err)
	}
	// 5 normal + 1 pinned ("3.3.0") kept = 6 max (wait: pinned 3.3.0 stays protected while 3.3.1 pruned).
	hasPinned := false
	hasLatest := false
	for _, b := range backups {
		if b.Version == "3.3.0" {
			hasPinned = true
		}
		if b.Version == "3.3.6" {
			hasLatest = true
		}
	}
	if !hasPinned {
		t.Fatalf("expected pinned snapshot 3.3.0 to be protected from pruning")
	}
	if !hasLatest {
		t.Fatalf("expected newest snapshot 3.3.6 to be retained")
	}
	if len(backups) > 6 {
		t.Fatalf("expected pruning to bound snapshots, got %d", len(backups))
	}

	// Unpin and add one more with maxKeep=5 -> strictly 5 kept
	if err := SetPinnedVersion(""); err != nil {
		t.Fatal(err)
	}
	if _, err := SnapshotCurrentVersion("3.3.7", []string{bin}, 5); err != nil {
		t.Fatal(err)
	}
	backups, _ = ListLocalBackups()
	if len(backups) != 5 {
		t.Fatalf("expected exactly 5 backups after pruning, got %d", len(backups))
	}
}

func TestListReleasesDigestParsingAndCompatibility(t *testing.T) {
	setupIsolatedUpdater(t)
	winExeHash := CalculateSHA256([]byte("MZ_WIN"))
	winDaemonHash := CalculateSHA256([]byte("MZ_DAEMON"))
	winCliHash := CalculateSHA256([]byte("MZ_CLI"))
	linCliHash := CalculateSHA256([]byte("\x7fELF_CLI"))
	linDaemonHash := CalculateSHA256([]byte("\x7fELF_DAEMON"))
	linDesktopHash := CalculateSHA256([]byte("\x7fELF_DESKTOP"))

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload := []map[string]any{
			{
				"tag_name":     "v3.3.1",
				"name":         "Unjess v3.3.1",
				"published_at": "2026-12-14T00:00:00Z",
				"draft":        false,
				"assets": []map[string]any{
					{"name": "Unjess.exe", "browser_download_url": "https://example/331/Unjess.exe", "size": 10, "digest": "sha256:" + winExeHash},
					{"name": "unjessd.exe", "browser_download_url": "https://example/331/unjessd.exe", "size": 20, "digest": "sha256:" + winDaemonHash},
					{"name": "unjess-cli.exe", "browser_download_url": "https://example/331/unjess-cli.exe", "size": 15, "digest": "sha256:" + winCliHash},
					{"name": "unjess-linux-amd64", "browser_download_url": "https://example/331/unjess-linux-amd64", "size": 12, "digest": "sha256:" + linCliHash},
					{"name": "unjessd-linux-amd64", "browser_download_url": "https://example/331/unjessd-linux-amd64", "size": 22, "digest": "sha256:" + linDaemonHash},
					// Missing unjess-linux-desktop-amd64 and Unjess-Portable-win64.zip!
				},
			},
			{
				"tag_name":     "v3.3.13",
				"name":         "Unjess v3.3.13",
				"published_at": "2026-12-18T00:00:00Z",
				"draft":        false,
				"assets": []map[string]any{
					{"name": "Unjess.exe", "browser_download_url": "https://example/3313/Unjess.exe", "size": 10, "digest": "sha256:" + strings.ToUpper(winExeHash)},
					{"name": "unjessd.exe", "browser_download_url": "https://example/3313/unjessd.exe", "size": 20, "digest": "sha256:" + winDaemonHash},
					{"name": "unjess-cli.exe", "browser_download_url": "https://example/3313/unjess-cli.exe", "size": 15, "digest": "invalid"},
					{"name": "Unjess-Portable-win64.zip", "browser_download_url": "https://example/3313/Unjess-Portable-win64.zip", "size": 30, "digest": "sha256:" + winExeHash},
					{"name": "unjess-linux-amd64", "browser_download_url": "https://example/3313/unjess-linux-amd64", "size": 12, "digest": "sha256:" + linCliHash},
					{"name": "unjessd-linux-amd64", "browser_download_url": "https://example/3313/unjessd-linux-amd64", "size": 22, "digest": "sha256:" + linDaemonHash},
					{"name": "unjess-linux-desktop-amd64", "browser_download_url": "https://example/3313/unjess-linux-desktop-amd64", "size": 18, "digest": "sha256:" + linDesktopHash},
				},
			},
			{
				"tag_name": "v9.9.9-draft",
				"draft":    true,
			},
		}
		_ = json.NewEncoder(w).Encode(payload)
	}))
	defer ts.Close()
	SetGitHubReleasesAPIURL(ts.URL)

	// Test Linux amd64 compatibility view
	linReleases, err := listReleasesForPlatform(context.Background(), "linux", "amd64")
	if err != nil {
		t.Fatalf("listReleasesForPlatform linux failed: %v", err)
	}
	if len(linReleases) != 2 {
		t.Fatalf("expected 2 non-draft releases, got %d", len(linReleases))
	}
	if linReleases[0].Version != "3.3.13" || !linReleases[0].Compatible || !linReleases[0].PortableZipAvailable {
		t.Fatalf("unexpected v3.3.13 linux entry: %+v", linReleases[0])
	}
	if linReleases[1].Version != "3.3.1" || linReleases[1].Compatible || !strings.Contains(linReleases[1].IncompatibleReason, "unjess-linux-desktop-amd64") {
		t.Fatalf("expected v3.3.1 linux to flag missing desktop binary, got: %+v", linReleases[1])
	}
	if linReleases[1].PortableZipAvailable {
		t.Fatalf("expected v3.3.1 PortableZipAvailable=false")
	}

	// Verify digest parsing stripped sha256: prefix and rejected malformed digest
	for _, a := range linReleases[0].Assets {
		if a.Name == "Unjess.exe" && a.SHA256 != winExeHash {
			t.Fatalf("expected normalized lowercase sha256 for Unjess.exe, got %q", a.SHA256)
		}
		if a.Name == "unjess-cli.exe" && a.SHA256 != "" {
			t.Fatalf("expected invalid digest to parse as empty, got %q", a.SHA256)
		}
	}
}

func TestRollbackFromGitHubReleaseAllowsDowngrade(t *testing.T) {
	dir := setupIsolatedUpdater(t)
	desktopPath := filepath.Join(dir, "Unjess.exe")
	daemonPath := filepath.Join(dir, "unjessd.exe")
	cliPath := filepath.Join(dir, "unjess-cli.exe")

	_ = os.WriteFile(desktopPath, []byte("MZ_CURR_3313"), 0755)
	_ = os.WriteFile(daemonPath, []byte("MZ_DAEMON_3313"), 0755)
	_ = os.WriteFile(cliPath, []byte("MZ_CLI_3313"), 0755)

	oldDesktop := []byte("MZ_OLD_3312_DESKTOP")
	oldDaemon := []byte("MZ_OLD_3312_DAEMON")
	oldCli := []byte("MZ_OLD_3312_CLI")
	oldLinuxDesktop := []byte("\x7fELF_OLD_3312_DESKTOP")
	oldLinuxDaemon := []byte("\x7fELF_OLD_3312_DAEMON")
	oldLinuxCli := []byte("\x7fELF_OLD_3312_CLI")

	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/dl/Unjess.exe":
			_, _ = w.Write(oldDesktop)
		case "/dl/unjessd.exe":
			_, _ = w.Write(oldDaemon)
		case "/dl/unjess-cli.exe":
			_, _ = w.Write(oldCli)
		case "/dl/unjess-linux-desktop-amd64":
			_, _ = w.Write(oldLinuxDesktop)
		case "/dl/unjessd-linux-amd64", "/dl/unjessd-linux-arm64":
			_, _ = w.Write(oldLinuxDaemon)
		case "/dl/unjess-linux-amd64", "/dl/unjess-linux-arm64":
			_, _ = w.Write(oldLinuxCli)
		default:
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"tag_name":     "v3.3.12",
					"name":         "Unjess v3.3.12",
					"published_at": "2026-12-16T00:00:00Z",
					"assets": []map[string]any{
						{"name": "Unjess.exe", "browser_download_url": ts.URL + "/dl/Unjess.exe", "digest": "sha256:" + CalculateSHA256(oldDesktop)},
						{"name": "unjessd.exe", "browser_download_url": ts.URL + "/dl/unjessd.exe", "digest": "sha256:" + CalculateSHA256(oldDaemon)},
						{"name": "unjess-cli.exe", "browser_download_url": ts.URL + "/dl/unjess-cli.exe", "digest": "sha256:" + CalculateSHA256(oldCli)},
						{"name": "unjess-linux-desktop-amd64", "browser_download_url": ts.URL + "/dl/unjess-linux-desktop-amd64", "digest": "sha256:" + CalculateSHA256(oldLinuxDesktop)},
						{"name": "unjessd-linux-amd64", "browser_download_url": ts.URL + "/dl/unjessd-linux-amd64", "digest": "sha256:" + CalculateSHA256(oldLinuxDaemon)},
						{"name": "unjess-linux-amd64", "browser_download_url": ts.URL + "/dl/unjess-linux-amd64", "digest": "sha256:" + CalculateSHA256(oldLinuxCli)},
						{"name": "unjessd-linux-arm64", "browser_download_url": ts.URL + "/dl/unjessd-linux-arm64", "digest": "sha256:" + CalculateSHA256(oldLinuxDaemon)},
						{"name": "unjess-linux-arm64", "browser_download_url": ts.URL + "/dl/unjess-linux-arm64", "digest": "sha256:" + CalculateSHA256(oldLinuxCli)},
					},
				},
			})
		}
	}))
	defer ts.Close()
	SetGitHubReleasesAPIURL(ts.URL + "/releases")

	targets := map[string]string{
		"Unjess.exe":     desktopPath,
		"unjessd.exe":    daemonPath,
		"unjess-cli.exe": cliPath,
	}
	wantDesktop := oldDesktop
	if runtime.GOOS != "windows" {
		arch := runtime.GOARCH
		if arch != "arm64" {
			arch = "amd64"
		}
		targets = map[string]string{
			"unjessd-linux-" + arch: daemonPath,
			"unjess-linux-" + arch:  cliPath,
		}
		if arch == "amd64" {
			targets["unjess-linux-desktop-amd64"] = desktopPath
			wantDesktop = oldLinuxDesktop
		} else {
			wantDesktop = []byte("MZ_CURR_3313")
		}
	}

	res, err := RollbackWithOptions(context.Background(), RollbackOptions{
		Source:  "auto",
		Version: "3.3.12",
		Pin:     true,
		Targets: targets,
	})
	if err != nil {
		t.Fatalf("expected downgrade rollback to succeed, got: %v", err)
	}
	if res["source"] != "release" || res["updated_to"] != "3.3.12" || res["pinned"] != true {
		t.Fatalf("unexpected result: %+v", res)
	}
	got, _ := os.ReadFile(desktopPath)
	if string(got) != string(wantDesktop) {
		t.Fatalf("desktop binary not downgraded: got %q, want %q", got, wantDesktop)
	}
	if GetPinnedVersion() != "3.3.12" {
		t.Fatalf("expected pinned version 3.3.12, got %q", GetPinnedVersion())
	}
}

func TestRollbackPathTraversalRejected(t *testing.T) {
	setupIsolatedUpdater(t)
	for _, bad := range []string{"", "../evil", `3.3.12\..\..\x`, "a/b", ".."} {
		if _, err := Rollback(context.Background(), bad); err == nil {
			t.Errorf("expected error for invalid version %q, got nil", bad)
		}
		if err := SetPinnedVersion(bad); bad != "" && err == nil {
			t.Errorf("expected SetPinnedVersion error for %q, got nil", bad)
		}
	}
}

func TestPinnedVersionPersistenceAndCheckForUpdates(t *testing.T) {
	setupIsolatedUpdater(t)

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(VersionManifest{Version: "9.9.9", Notes: "New release"})
	}))
	defer ts.Close()

	if err := SetPinnedVersion("v3.3.12"); err != nil {
		t.Fatalf("SetPinnedVersion failed: %v", err)
	}
	if got := GetPinnedVersion(); got != "3.3.12" {
		t.Fatalf("expected persisted pinned version '3.3.12', got %q", got)
	}

	pinnedRes := CheckForUpdates(ts.URL, true)
	if pinnedRes["pinned"] != true || pinnedRes["pinned_version"] != "3.3.12" {
		t.Fatalf("expected pinned metadata in CheckForUpdates, got: %+v", pinnedRes)
	}
	if pinnedRes["update_available"] != false {
		t.Fatalf("expected update_available=false while pinned, got %v", pinnedRes["update_available"])
	}
	if pinnedRes["available_version"] != "9.9.9" {
		t.Fatalf("expected available_version=9.9.9, got %v", pinnedRes["available_version"])
	}

	if err := SetPinnedVersion(""); err != nil {
		t.Fatalf("unpin failed: %v", err)
	}
	unpinnedRes := CheckForUpdates(ts.URL, true)
	if unpinnedRes["pinned"] != false || unpinnedRes["update_available"] != true {
		t.Fatalf("expected update_available=true after unpinning, got: %+v", unpinnedRes)
	}
}

func TestBuildPlatformAssetTargets(t *testing.T) {
	linAmd, err := buildPlatformAssetTargets("linux", "amd64", "/home/u/.unjess/bin/unjess-gui", "/home/u/.unjess/bin/unjessd")
	if err != nil {
		t.Fatalf("linux/amd64 targets failed: %v", err)
	}
	if len(linAmd) < 2 {
		t.Fatalf("expected desktop and daemon targets on linux/amd64, got %+v", linAmd)
	}
	for _, tgt := range linAmd {
		if strings.HasSuffix(tgt.assetName, ".exe") || strings.HasSuffix(tgt.assetName, ".dll") {
			t.Fatalf("Linux target must not use Windows asset name: %s", tgt.assetName)
		}
	}

	linArm, err := buildPlatformAssetTargets("linux", "arm64", "", "/opt/unjess/unjessd")
	if err != nil {
		t.Fatalf("linux/arm64 targets failed: %v", err)
	}
	if len(linArm) != 1 || linArm[0].assetName != "unjessd-linux-arm64" {
		t.Fatalf("unexpected linux/arm64 targets: %+v", linArm)
	}

	winAmd, err := buildPlatformAssetTargets("windows", "amd64", `C:\Users\O'Brien\AppData\Local\Programs\Unjess\Unjess.exe`, `C:\Users\O'Brien\AppData\Local\Programs\Unjess\unjessd.exe`)
	if err != nil {
		t.Fatalf("windows/amd64 targets failed: %v", err)
	}
	names := make(map[string]bool)
	for _, tgt := range winAmd {
		names[tgt.assetName] = true
	}
	for _, want := range []string{"Unjess.exe", "unjessd.exe", "unjess-cli.exe", "WebView2Loader.dll"} {
		if !names[want] {
			t.Fatalf("missing Windows asset %s in %+v", want, winAmd)
		}
	}
}

func TestWindowsRestartQuotingAndEncodedCommand(t *testing.T) {
	path := `C:\Users\O'Brien's $Lab\Program Files\Unjess — Dev\Unjess.exe`
	quoted := QuotePowerShellSingle(path)
	if quoted != `'C:\Users\O''Brien''s $Lab\Program Files\Unjess — Dev\Unjess.exe'` {
		t.Fatalf("unexpected QuotePowerShellSingle result: %s", quoted)
	}

	script := BuildWindowsRestartScript(4242, path)
	if !strings.Contains(script, quoted) {
		t.Fatalf("restart script did not contain properly escaped path: %s", script)
	}

	encoded := EncodePowerShellCommand(script)
	rawBytes, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatalf("invalid base64 from EncodePowerShellCommand: %v", err)
	}
	if len(rawBytes)%2 != 0 {
		t.Fatalf("UTF-16LE byte length must be even, got %d", len(rawBytes))
	}
	u16 := make([]uint16, len(rawBytes)/2)
	for i := range u16 {
		u16[i] = binary.LittleEndian.Uint16(rawBytes[i*2 : i*2+2])
	}
	decoded := string(utf16.Decode(u16))
	if decoded != script {
		t.Fatalf("decoded PowerShell script mismatch")
	}
}

func TestAtomicSwapRollbackOnFailure(t *testing.T) {
	dir := setupIsolatedUpdater(t)
	firstTarget := filepath.Join(dir, "Unjess.exe")
	firstStaged := filepath.Join(dir, "Unjess.exe.staged")
	secondTarget := filepath.Join(dir, "unjessd.exe")
	missingStaged := filepath.Join(dir, "does-not-exist.staged")

	if err := os.WriteFile(firstTarget, []byte("MZ_FIRST_OLD"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(firstStaged, []byte("MZ_FIRST_NEW"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secondTarget, []byte("MZ_SECOND_OLD"), 0755); err != nil {
		t.Fatal(err)
	}

	err := atomicSwapFiles([]swapPlan{
		{assetName: "Unjess.exe", targetPath: firstTarget, stagedPath: firstStaged},
		{assetName: "unjessd.exe", targetPath: secondTarget, stagedPath: missingStaged},
	})
	if err == nil {
		t.Fatalf("expected atomicSwapFiles error when second staged file is missing")
	}
	gotFirst, _ := os.ReadFile(firstTarget)
	gotSecond, _ := os.ReadFile(secondTarget)
	if string(gotFirst) != "MZ_FIRST_OLD" || string(gotSecond) != "MZ_SECOND_OLD" {
		t.Fatalf("atomic swap did not restore original files: first=%q second=%q", gotFirst, gotSecond)
	}
}
