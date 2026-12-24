package updater

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultMaxRollbackBackups is the default number of version snapshots retained locally.
	DefaultMaxRollbackBackups = 5
	rollbackStateFileName     = "state.json"
	rollbackManifestFileName  = "metadata.json"
)

var (
	rollbackMu          sync.RWMutex
	rollbackDirOverride string
	validVersionRe      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
)

// RollbackFileEntry describes a single binary snapshot stored inside ~/.unjess/rollback/<version>/.
type RollbackFileEntry struct {
	Name       string `json:"name"`
	TargetPath string `json:"target_path"`
	SHA256     string `json:"sha256"`
	Size       int64  `json:"size"`
}

// RollbackManifest records metadata and checksums for a local rollback snapshot.
type RollbackManifest struct {
	Version        string              `json:"version"`
	BackedUpAt     string              `json:"backed_up_at"`
	Platform       string              `json:"platform"`
	Arch           string              `json:"arch"`
	Files          []RollbackFileEntry `json:"files"`
	ConfigBackedUp bool                `json:"config_backed_up,omitempty"`
	StateBackedUp  bool                `json:"state_backed_up,omitempty"`
}

// RollbackState persists updater pinning and rollback metadata inside ~/.unjess/rollback/state.json.
type RollbackState struct {
	PinnedVersion    string `json:"pinned_version,omitempty"`
	LastRollbackFrom string `json:"last_rollback_from,omitempty"`
	LastRollbackTo   string `json:"last_rollback_to,omitempty"`
	UpdatedAt        string `json:"updated_at,omitempty"`
}

// RollbackOptions configures RollbackWithOptions for callers needing source/pin control.
type RollbackOptions struct {
	Source     string            // "auto" (default), "backup", or "release"
	Version    string            // target version (with or without leading "v")
	Pin        bool              // persist pinned_version so auto-update does not nag
	Targets    map[string]string // optional override: assetName -> destination path (used in tests/CLI)
	MaxBackups int               // defaults to DefaultMaxRollbackBackups
}

// SetRollbackDir overrides the rollback storage directory (primarily for isolated tests).
// Pass an empty string to restore the default ~/.unjess/rollback directory.
func SetRollbackDir(dir string) {
	rollbackMu.Lock()
	defer rollbackMu.Unlock()
	rollbackDirOverride = strings.TrimSpace(dir)
}

func unjessHomeDir() string {
	if h, err := os.UserHomeDir(); err == nil && h != "" {
		return filepath.Join(h, ".unjess")
	}
	return filepath.Join(os.TempDir(), ".unjess")
}

// RollbackDir returns the directory storing local rollback snapshots and state.json.
func RollbackDir() string {
	rollbackMu.RLock()
	override := rollbackDirOverride
	rollbackMu.RUnlock()
	if override != "" {
		return override
	}
	if env := strings.TrimSpace(os.Getenv("UNJESS_ROLLBACK_DIR")); env != "" {
		return env
	}
	return filepath.Join(unjessHomeDir(), "rollback")
}

func rollbackStatePath() string {
	return filepath.Join(RollbackDir(), rollbackStateFileName)
}

func validateVersionDirName(ver string) (string, error) {
	clean := cleanVersionTag(ver)
	if clean == "" || strings.Contains(clean, "..") || strings.ContainsAny(clean, `/\`) || !validVersionRe.MatchString(clean) {
		return "", fmt.Errorf("invalid version identifier: %q", ver)
	}
	return clean, nil
}

// GetRollbackState reads persisted rollback/pin state from ~/.unjess/rollback/state.json.
func GetRollbackState() RollbackState {
	data, err := os.ReadFile(rollbackStatePath())
	if err != nil {
		return RollbackState{}
	}
	var st RollbackState
	if err := json.Unmarshal(data, &st); err != nil {
		return RollbackState{}
	}
	st.PinnedVersion = cleanVersionTag(st.PinnedVersion)
	return st
}

// SaveRollbackState atomically writes RollbackState to ~/.unjess/rollback/state.json.
func SaveRollbackState(st RollbackState) error {
	dir := RollbackDir()
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("creating rollback dir: %w", err)
	}
	st.PinnedVersion = cleanVersionTag(st.PinnedVersion)
	st.UpdatedAt = time.Now().UTC().Format(time.RFC3339)

	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling rollback state: %w", err)
	}
	data = append(data, '\n')

	target := rollbackStatePath()
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, data, 0644); err != nil {
		return fmt.Errorf("writing temp rollback state: %w", err)
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("committing rollback state: %w", err)
	}
	return nil
}

// GetPinnedVersion returns the currently pinned version string, or empty if tracking latest.
func GetPinnedVersion() string {
	return GetRollbackState().PinnedVersion
}

// SetPinnedVersion persists pinned_version in rollback/state.json. Pass "" to unpin.
func SetPinnedVersion(version string) error {
	st := GetRollbackState()
	trimmed := strings.TrimSpace(version)
	if trimmed == "" {
		st.PinnedVersion = ""
	} else {
		clean, err := validateVersionDirName(trimmed)
		if err != nil {
			return err
		}
		st.PinnedVersion = clean
	}
	return SaveRollbackState(st)
}

func snapshotDirForVersion(version string) (string, error) {
	clean, err := validateVersionDirName(version)
	if err != nil {
		return "", err
	}
	return filepath.Join(RollbackDir(), clean), nil
}

func hasLocalBackup(version string) bool {
	dir, err := snapshotDirForVersion(version)
	if err != nil {
		return false
	}
	return fileExists(filepath.Join(dir, rollbackManifestFileName))
}

func loadLocalBackupManifest(version string) (*RollbackManifest, string, error) {
	dir, err := snapshotDirForVersion(version)
	if err != nil {
		return nil, "", err
	}
	data, err := os.ReadFile(filepath.Join(dir, rollbackManifestFileName))
	if err != nil {
		return nil, "", err
	}
	var m RollbackManifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, "", fmt.Errorf("parsing backup manifest for v%s: %w", version, err)
	}
	return &m, dir, nil
}

// ListLocalBackups returns all saved rollback snapshots ordered newest-first.
func ListLocalBackups() ([]RollbackManifest, error) {
	base := RollbackDir()
	entries, err := os.ReadDir(base)
	if err != nil {
		if os.IsNotExist(err) {
			return []RollbackManifest{}, nil
		}
		return nil, fmt.Errorf("reading rollback dir: %w", err)
	}

	var manifests []RollbackManifest
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		mPath := filepath.Join(base, entry.Name(), rollbackManifestFileName)
		data, err := os.ReadFile(mPath)
		if err != nil {
			continue
		}
		var m RollbackManifest
		if json.Unmarshal(data, &m) == nil && m.Version != "" {
			manifests = append(manifests, m)
		}
	}

	sort.SliceStable(manifests, func(i, j int) bool {
		if manifests[i].BackedUpAt != manifests[j].BackedUpAt {
			return manifests[i].BackedUpAt > manifests[j].BackedUpAt
		}
		return CompareVersions(manifests[i].Version, manifests[j].Version) > 0
	})
	return manifests, nil
}

// SnapshotCurrentVersion copies existing target binaries (plus config.yaml/state.json when using
// the default ~/.unjess layout) into ~/.unjess/rollback/<version>/ with SHA-256 metadata,
// retaining at most maxKeep snapshots (default DefaultMaxRollbackBackups).
func SnapshotCurrentVersion(version string, targets []string, maxKeep int) (*RollbackManifest, error) {
	cleanVer, err := validateVersionDirName(version)
	if err != nil {
		return nil, err
	}
	if maxKeep <= 0 {
		maxKeep = DefaultMaxRollbackBackups
	}

	base := RollbackDir()
	if err := os.MkdirAll(base, 0755); err != nil {
		return nil, fmt.Errorf("creating rollback base dir: %w", err)
	}

	finalDir := filepath.Join(base, cleanVer)
	stageDir := filepath.Join(base, "."+cleanVer+".staging")
	_ = os.RemoveAll(stageDir)
	filesDir := filepath.Join(stageDir, "files")
	if err := os.MkdirAll(filesDir, 0755); err != nil {
		return nil, fmt.Errorf("creating snapshot staging dir: %w", err)
	}
	defer func() {
		_ = os.RemoveAll(stageDir)
	}()

	seen := make(map[string]bool)
	var fileEntries []RollbackFileEntry
	for _, target := range targets {
		if strings.TrimSpace(target) == "" {
			continue
		}
		cleanTarget := filepath.Clean(target)
		if seen[strings.ToLower(cleanTarget)] || !fileExists(cleanTarget) {
			continue
		}
		seen[strings.ToLower(cleanTarget)] = true

		name := filepath.Base(cleanTarget)
		// Avoid filename collisions when two paths share a basename
		dstName := name
		for idx := 1; fileExists(filepath.Join(filesDir, dstName)); idx++ {
			dstName = fmt.Sprintf("%s.%d", name, idx)
		}
		dstPath := filepath.Join(filesDir, dstName)
		digest, size, err := copyFileWithSHA256(cleanTarget, dstPath, 0755)
		if err != nil {
			return nil, fmt.Errorf("backing up %s: %w", cleanTarget, err)
		}
		fileEntries = append(fileEntries, RollbackFileEntry{
			Name:       dstName,
			TargetPath: cleanTarget,
			SHA256:     digest,
			Size:       size,
		})
	}

	if len(fileEntries) == 0 {
		return nil, fmt.Errorf("no existing binaries found to snapshot for v%s", cleanVer)
	}

	manifest := &RollbackManifest{
		Version:    cleanVer,
		BackedUpAt: time.Now().UTC().Format(time.RFC3339),
		Platform:   runtime.GOOS,
		Arch:       runtime.GOARCH,
		Files:      fileEntries,
	}

	// Also snapshot ~/.unjess/config.yaml & state.json when running against the default rollback dir
	rollbackMu.RLock()
	isCustomDir := rollbackDirOverride != "" || strings.TrimSpace(os.Getenv("UNJESS_ROLLBACK_DIR")) != ""
	rollbackMu.RUnlock()
	if !isCustomDir {
		home := unjessHomeDir()
		cfgBackupDir := filepath.Join(stageDir, "config")
		for _, cfgName := range []string{"config.yaml", "state.json"} {
			src := filepath.Join(home, cfgName)
			if !fileExists(src) {
				continue
			}
			if err := os.MkdirAll(cfgBackupDir, 0755); err == nil {
				if _, _, err := copyFileWithSHA256(src, filepath.Join(cfgBackupDir, cfgName), 0644); err == nil {
					if cfgName == "config.yaml" {
						manifest.ConfigBackedUp = true
					} else {
						manifest.StateBackedUp = true
					}
				}
			}
		}
	}

	metaBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshaling snapshot manifest: %w", err)
	}
	metaBytes = append(metaBytes, '\n')
	if err := os.WriteFile(filepath.Join(stageDir, rollbackManifestFileName), metaBytes, 0644); err != nil {
		return nil, fmt.Errorf("writing snapshot manifest: %w", err)
	}

	// Atomic-ish swap of snapshot directory
	oldBackup := filepath.Join(base, "."+cleanVer+".prev")
	_ = os.RemoveAll(oldBackup)
	if _, err := os.Stat(finalDir); err == nil {
		if err := os.Rename(finalDir, oldBackup); err != nil {
			return nil, fmt.Errorf("rotating previous snapshot for v%s: %w", cleanVer, err)
		}
	}
	if err := os.Rename(stageDir, finalDir); err != nil {
		if _, statErr := os.Stat(oldBackup); statErr == nil {
			_ = os.Rename(oldBackup, finalDir)
		}
		return nil, fmt.Errorf("committing snapshot for v%s: %w", cleanVer, err)
	}
	_ = os.RemoveAll(oldBackup)

	pruneRollbackBackups(maxKeep, cleanVer, GetPinnedVersion())
	return manifest, nil
}

func pruneRollbackBackups(maxKeep int, protectedVersions ...string) {
	if maxKeep <= 0 {
		return
	}
	manifests, err := ListLocalBackups()
	if err != nil || len(manifests) <= maxKeep {
		return
	}
	protected := make(map[string]bool, len(protectedVersions))
	for _, v := range protectedVersions {
		if c := cleanVersionTag(v); c != "" {
			protected[c] = true
		}
	}

	kept := 0
	for _, m := range manifests {
		if kept < maxKeep || protected[m.Version] {
			kept++
			continue
		}
		if dir, err := snapshotDirForVersion(m.Version); err == nil {
			_ = os.RemoveAll(dir)
		}
	}
}

// Rollback switches Unjess to targetVersion (downgrades explicitly allowed), preferring a
// verified local snapshot in ~/.unjess/rollback/<version>/ and falling back to a verified
// download from GitHub Releases API (native sha256: digest required).
func Rollback(ctx context.Context, targetVersion string) (map[string]any, error) {
	return RollbackWithOptions(ctx, RollbackOptions{
		Source:  "auto",
		Version: targetVersion,
		Pin:     true,
	})
}

// RollbackWithOptions performs a SHA-256 verified rollback/version switch with explicit source
// ("auto", "backup", or "release") and pin behavior.
func RollbackWithOptions(ctx context.Context, opts RollbackOptions) (map[string]any, error) {
	cleanTargetVer, err := validateVersionDirName(opts.Version)
	if err != nil {
		return nil, err
	}
	sourceMode := strings.ToLower(strings.TrimSpace(opts.Source))
	if sourceMode == "" {
		sourceMode = "auto"
	}
	if sourceMode != "auto" && sourceMode != "backup" && sourceMode != "release" {
		return nil, fmt.Errorf("invalid rollback source %q (expected auto, backup, or release)", opts.Source)
	}
	maxBackups := opts.MaxBackups
	if maxBackups <= 0 {
		maxBackups = DefaultMaxRollbackBackups
	}
	if ctx == nil {
		ctx = context.Background()
	}

	useBackup := false
	var backupManifest *RollbackManifest
	var backupDir string

	if sourceMode == "backup" || sourceMode == "auto" {
		m, dir, loadErr := loadLocalBackupManifest(cleanTargetVer)
		if loadErr == nil {
			backupManifest = m
			backupDir = dir
			useBackup = true
		} else if sourceMode == "backup" {
			return nil, fmt.Errorf("local rollback snapshot for v%s not found: %w", cleanTargetVer, loadErr)
		}
	}

	var staged []swapPlan
	cleanupStaged := func() {
		for _, p := range staged {
			_ = os.Remove(p.stagedPath)
		}
	}
	defer func() {
		cleanupStaged()
	}()

	var resolvedSource string
	var snapshotTargets []string
	var restartExe string

	if useBackup {
		resolvedSource = "backup"
		for _, entry := range backupManifest.Files {
			destPath := entry.TargetPath
			if len(opts.Targets) > 0 {
				override, ok := opts.Targets[entry.Name]
				if !ok {
					continue
				}
				destPath = override
			}
			if strings.TrimSpace(destPath) == "" {
				continue
			}

			srcPath := filepath.Join(backupDir, "files", entry.Name)
			expectedHash, err := normalizeSHA256(entry.SHA256)
			if err != nil {
				return nil, fmt.Errorf("invalid snapshot SHA-256 for %s in v%s: %w", entry.Name, cleanTargetVer, err)
			}
			if _, err := verifyFileDigestAndHeader(srcPath, expectedHash, entry.Name); err != nil {
				return nil, fmt.Errorf("snapshot verification failed for %s in v%s: %w", entry.Name, cleanTargetVer, err)
			}

			if err := os.MkdirAll(filepath.Dir(destPath), 0755); err != nil {
				return nil, fmt.Errorf("creating destination directory for %s: %w", destPath, err)
			}
			stagedPath := destPath + ".staged"
			if _, _, err := copyFileWithSHA256(srcPath, stagedPath, 0755); err != nil {
				return nil, fmt.Errorf("staging %s from backup: %w", entry.Name, err)
			}
			if _, err := verifyFileDigestAndHeader(stagedPath, expectedHash, entry.Name); err != nil {
				_ = os.Remove(stagedPath)
				return nil, fmt.Errorf("post-stage verification failed for %s: %w", entry.Name, err)
			}

			staged = append(staged, swapPlan{
				assetName:  entry.Name,
				targetPath: filepath.Clean(destPath),
				stagedPath: stagedPath,
				sha256:     expectedHash,
			})
			snapshotTargets = append(snapshotTargets, filepath.Clean(destPath))
			if isDesktopBinaryName(entry.Name) {
				restartExe = filepath.Clean(destPath)
			}
		}
		if len(staged) == 0 {
			return nil, fmt.Errorf("local rollback snapshot for v%s contains no matching target binaries", cleanTargetVer)
		}
	} else {
		resolvedSource = "release"
		rel, err := findReleaseByVersion(ctx, cleanTargetVer, runtime.GOOS, runtime.GOARCH)
		if err != nil {
			return nil, err
		}
		if !rel.Compatible {
			return nil, fmt.Errorf("release v%s is not compatible with %s/%s: %s", cleanTargetVer, runtime.GOOS, runtime.GOARCH, rel.IncompatibleReason)
		}

		assetsByName := make(map[string]ReleaseAsset, len(rel.Assets))
		for _, a := range rel.Assets {
			assetsByName[a.Name] = a
		}

		var targets []assetTarget
		if len(opts.Targets) > 0 {
			for name, dest := range opts.Targets {
				if strings.TrimSpace(dest) == "" {
					continue
				}
				targets = append(targets, assetTarget{
					assetName:  name,
					targetPath: filepath.Clean(dest),
					isDesktop:  isDesktopBinaryName(name),
					required:   true,
				})
			}
			sort.Slice(targets, func(i, j int) bool { return targets[i].assetName < targets[j].assetName })
		} else {
			targets, err = resolvePlatformInstallTargets(runtime.GOOS, runtime.GOARCH)
			if err != nil {
				return nil, err
			}
		}

		tmpDir := filepath.Join(RollbackDir(), ".tmp-download-"+cleanTargetVer)
		if err := os.MkdirAll(tmpDir, 0755); err != nil {
			return nil, fmt.Errorf("creating temp download dir: %w", err)
		}
		defer os.RemoveAll(tmpDir)

		for _, t := range targets {
			asset, ok := assetsByName[t.assetName]
			if !ok || asset.URL == "" {
				if t.required {
					return nil, fmt.Errorf("release v%s is missing required asset %s", cleanTargetVer, t.assetName)
				}
				continue
			}
			expectedHash, err := normalizeSHA256(asset.SHA256)
			if err != nil {
				return nil, fmt.Errorf("release v%s asset %s missing valid SHA-256 digest: %w", cleanTargetVer, t.assetName, err)
			}

			partPath := filepath.Join(tmpDir, filepath.Base(t.targetPath)+"."+t.assetName+".part")
			if err := downloadAndVerify(ctx, asset.URL, partPath, expectedHash, t.assetName); err != nil {
				return nil, fmt.Errorf("download verification failed for %s: %w", t.assetName, err)
			}

			if err := os.MkdirAll(filepath.Dir(t.targetPath), 0755); err != nil {
				return nil, fmt.Errorf("creating destination directory for %s: %w", t.targetPath, err)
			}
			stagedPath := t.targetPath + ".staged"
			if _, _, err := copyFileWithSHA256(partPath, stagedPath, 0755); err != nil {
				return nil, fmt.Errorf("staging %s: %w", t.assetName, err)
			}
			if _, err := verifyFileDigestAndHeader(stagedPath, expectedHash, t.assetName); err != nil {
				_ = os.Remove(stagedPath)
				return nil, fmt.Errorf("post-stage verification failed for %s: %w", t.assetName, err)
			}

			staged = append(staged, swapPlan{
				assetName:  t.assetName,
				targetPath: t.targetPath,
				stagedPath: stagedPath,
				sha256:     expectedHash,
			})
			snapshotTargets = append(snapshotTargets, t.targetPath)
			if t.isDesktop {
				restartExe = t.targetPath
			}
		}

		if len(staged) == 0 {
			return nil, fmt.Errorf("no rollback targets resolved for v%s on %s/%s", cleanTargetVer, runtime.GOOS, runtime.GOARCH)
		}
	}

	// Snapshot the currently installed version BEFORE swapping so the rollback itself is reversible.
	// Skip overwriting if restoring the exact same version label from its own local backup.
	if CompareVersions(CurrentVersion, cleanTargetVer) != 0 || !useBackup {
		_, _ = SnapshotCurrentVersion(CurrentVersion, snapshotTargets, maxBackups)
	}

	// Atomic all-or-nothing binary swap (restores all .old backups if any rename fails)
	if err := atomicSwapFiles(staged); err != nil {
		return nil, fmt.Errorf("atomic rollback swap failed: %w", err)
	}
	// staged files have been moved into place; clear slice so defer doesn't delete anything unexpected
	staged = nil

	// Persist rollback history & optional pinned_version
	st := GetRollbackState()
	st.LastRollbackFrom = CurrentVersion
	st.LastRollbackTo = cleanTargetVer
	if opts.Pin {
		st.PinnedVersion = cleanTargetVer
	} else if st.PinnedVersion != "" && CompareVersions(cleanTargetVer, st.PinnedVersion) > 0 {
		// Upgrading past an old pin should stop pausing update checks.
		st.PinnedVersion = ""
	}
	if err := SaveRollbackState(st); err != nil {
		return nil, fmt.Errorf("binaries swapped to v%s, but failed saving rollback state: %w", cleanTargetVer, err)
	}

	if restartExe == "" {
		restartExe = FindDesktopExecutable()
	}
	if restartExe == "" {
		if exe, err := os.Executable(); err == nil {
			restartExe = exe
		}
	}

	return map[string]any{
		"status":          "ok",
		"source":          resolvedSource,
		"current_version": CurrentVersion,
		"updated_to":      cleanTargetVer,
		"pinned":          st.PinnedVersion != "",
		"pinned_version":  st.PinnedVersion,
		"sha256_verified": true,
		"restarting":      true,
		"target_exe":      restartExe,
		"message":         fmt.Sprintf("Rolled back to v%s (%s, SHA-256 verified). Restarting Unjess...", cleanTargetVer, resolvedSource),
	}, nil
}

func isDesktopBinaryName(name string) bool {
	lower := strings.ToLower(filepath.Base(name))
	return lower == "unjess.exe" || lower == "unjess-desktop.exe" || lower == "unjess-gui" || strings.HasPrefix(lower, "unjess-linux-desktop-")
}
