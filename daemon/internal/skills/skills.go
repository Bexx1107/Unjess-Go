// Package skills implements the Unjess Skills engine, discovery, frontmatter parsing,
// sidecar update metadata, and GitHub skill installer/updater.
package skills

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// SidecarFilename stores origin and integrity metadata inside each skill directory
// so upstream SKILL.md bytes remain unmodified.
const SidecarFilename = ".unjess-skill.json"

const (
	sidecarSchemaVersion = 1
	maxSkillFiles        = 500
	maxSkillTotalBytes   = 25 * 1024 * 1024 // 25 MiB
	maxSingleFileBytes   = 5 * 1024 * 1024  // 5 MiB
	maxSkillReadBytes    = 2 * 1024 * 1024  // 2 MiB
	maxBackupsPerSkill   = 5
)

// ErrLocalModifications indicates an update was aborted because the local skill
// directory differs from its recorded sidecar hash/manifest and force was false.
var ErrLocalModifications = errors.New("skill has local modifications")

// LocalModificationError wraps ErrLocalModifications with per-file details so
// callers (such as the HTTP API) can return a structured 409 Conflict response.
type LocalModificationError struct {
	Slug          string   `json:"slug"`
	ModifiedFiles []string `json:"modified_files,omitempty"`
	AddedFiles    []string `json:"added_files,omitempty"`
	RemovedFiles  []string `json:"removed_files,omitempty"`
	Summary       string   `json:"summary"`
}

func (e *LocalModificationError) Error() string {
	if e.Summary != "" {
		return fmt.Sprintf("%s (%s): %s", ErrLocalModifications.Error(), e.Slug, e.Summary)
	}
	return fmt.Sprintf("%s (%s)", ErrLocalModifications.Error(), e.Slug)
}

func (e *LocalModificationError) Unwrap() error {
	return ErrLocalModifications
}

// ---------------------------------------------------------------------------
// Skill Types
// ---------------------------------------------------------------------------

// SkillInfo contains the metadata and instructions of an available skill.
type SkillInfo struct {
	Name          string         `json:"name"`
	Slug          string         `json:"slug,omitempty"`
	Description   string         `json:"description"`
	Triggers      []string       `json:"triggers"`
	Path          string         `json:"path"`
	Scope         string         `json:"scope"` // "global", "workspace"
	Instructions  string         `json:"instructions"`
	RepoURL       string         `json:"repo_url"`
	Folder        string         `json:"folder,omitempty"`
	Metadata      map[string]any `json:"metadata,omitempty"`
	SourceType    string         `json:"source_type,omitempty"` // "github", "local", "unknown"
	Ref           string         `json:"ref,omitempty"`
	Branch        string         `json:"branch,omitempty"`
	SubPath       string         `json:"subpath,omitempty"`
	Commit        string         `json:"commit,omitempty"`
	InstalledAt   string         `json:"installed_at,omitempty"`
	UpdatedAt     string         `json:"updated_at,omitempty"`
	ContentHash   string         `json:"content_hash,omitempty"`
	LocalModified bool           `json:"local_modified,omitempty"`
	Updatable     bool           `json:"updatable"`
	HasSidecar    bool           `json:"has_sidecar,omitempty"`
}

// SkillSaveRequest holds the input parameters for creating or updating a skill.
type SkillSaveRequest struct {
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	Triggers     []string `json:"triggers"`
	Instructions string   `json:"instructions"`
	Scope        string   `json:"scope"` // "global" or "workspace"
	RepoURL      string   `json:"repo_url"`
	Folder       string   `json:"folder,omitempty"`
	Workspace    string   `json:"workspace,omitempty"`
}

// SkillSidecar represents .unjess-skill.json inside an installed skill directory.
type SkillSidecar struct {
	SchemaVersion int               `json:"schema_version"`
	SourceType    string            `json:"source_type"` // "github", "local", "unknown"
	RepoURL       string            `json:"repo_url,omitempty"`
	Owner         string            `json:"owner,omitempty"`
	Repo          string            `json:"repo,omitempty"`
	SubPath       string            `json:"subpath,omitempty"`
	Ref           string            `json:"ref,omitempty"`
	Branch        string            `json:"branch,omitempty"`
	InstallMode   string            `json:"install_mode,omitempty"` // "git", "api", "raw", "gh", "linked"
	Commit        string            `json:"commit,omitempty"`
	InstalledAt   string            `json:"installed_at,omitempty"`
	UpdatedAt     string            `json:"updated_at,omitempty"`
	LastCheckedAt string            `json:"last_checked_at,omitempty"`
	ContentHash   string            `json:"content_hash,omitempty"`
	FilesManifest map[string]string `json:"files_manifest,omitempty"`
}

// SkillDiffSummary summarizes file-level changes between two skill snapshots.
type SkillDiffSummary struct {
	AddedFiles     []string `json:"added_files,omitempty"`
	RemovedFiles   []string `json:"removed_files,omitempty"`
	ModifiedFiles  []string `json:"modified_files,omitempty"`
	ScriptsChanged []string `json:"scripts_changed,omitempty"`
}

// SkillUpdateStatus reports update availability and local-edit status for a single skill.
type SkillUpdateStatus struct {
	Name          string `json:"name"`
	Slug          string `json:"slug"`
	Scope         string `json:"scope"`
	Path          string `json:"path"`
	RepoURL       string `json:"repo_url,omitempty"`
	Ref           string `json:"ref,omitempty"`
	SubPath       string `json:"subpath,omitempty"`
	CurrentCommit string `json:"current_commit,omitempty"`
	RemoteCommit  string `json:"remote_commit,omitempty"`
	CurrentHash   string `json:"current_hash,omitempty"`
	HasUpdate     bool   `json:"has_update"`
	LocalModified bool   `json:"local_modified"`
	Untracked     bool   `json:"untracked"`
	Updatable     bool   `json:"updatable"`
	Error         string `json:"error,omitempty"`
}

// SkillUpdateResult captures the outcome of updating one skill.
type SkillUpdateResult struct {
	Name           string            `json:"name"`
	Slug           string            `json:"slug"`
	Scope          string            `json:"scope"`
	Path           string            `json:"path"`
	Status         string            `json:"status"` // "updated", "up_to_date", "skipped", "conflict", "error"
	PreviousCommit string            `json:"previous_commit,omitempty"`
	NewCommit      string            `json:"new_commit,omitempty"`
	BackupPath     string            `json:"backup_path,omitempty"`
	LocalModified  bool              `json:"local_modified,omitempty"`
	Diff           *SkillDiffSummary `json:"diff,omitempty"`
	Skill          *SkillInfo        `json:"skill,omitempty"`
	Error          string            `json:"error,omitempty"`
}

// ---------------------------------------------------------------------------
// Slug & Path Containment Helpers
// ---------------------------------------------------------------------------

var (
	nonAlphaRegex    = regexp.MustCompile(`[^a-zA-Z0-9_\-]+`)
	reservedWinNames = map[string]bool{
		"con": true, "prn": true, "aux": true, "nul": true,
		"com1": true, "com2": true, "com3": true, "com4": true, "com5": true,
		"com6": true, "com7": true, "com8": true, "com9": true,
		"lpt1": true, "lpt2": true, "lpt3": true, "lpt4": true, "lpt5": true,
		"lpt6": true, "lpt7": true, "lpt8": true, "lpt9": true,
	}
)

func toSlug(name string) string {
	slug := nonAlphaRegex.ReplaceAllString(strings.ToLower(strings.TrimSpace(name)), "-")
	slug = strings.Trim(slug, "-_")
	if slug == "" || slug == "." || slug == ".." {
		return "skill"
	}
	base := slug
	if idx := strings.IndexByte(base, '.'); idx >= 0 {
		base = base[:idx]
	}
	if reservedWinNames[base] {
		slug += "-skill"
	}
	return slug
}

// ValidateSkillName checks that name is a single safe path segment without
// traversal, separators, drive prefixes, control characters, or Windows reserved names.
func ValidateSkillName(name string) error {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return fmt.Errorf("skill name is required")
	}
	if trimmed == "." || trimmed == ".." {
		return fmt.Errorf("invalid skill name %q", name)
	}
	if strings.ContainsAny(trimmed, "/\\:\x00") {
		return fmt.Errorf("invalid skill name %q: must not contain path separators or colons", name)
	}
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("invalid skill name %q: contains control character", name)
		}
	}
	if filepath.IsAbs(trimmed) || filepath.VolumeName(trimmed) != "" {
		return fmt.Errorf("invalid skill name %q: absolute path not allowed", name)
	}
	base := strings.ToLower(strings.TrimSuffix(trimmed, filepath.Ext(trimmed)))
	if reservedWinNames[base] {
		return fmt.Errorf("invalid skill name %q: reserved device name", name)
	}
	return nil
}

func globalSkillsDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		if err == nil {
			err = fmt.Errorf("unable to resolve home directory")
		}
		return "", err
	}
	return filepath.Join(home, ".unjess", "skills"), nil
}

func workspaceSkillsDir(workspace string) string {
	ws := strings.TrimSpace(workspace)
	if ws == "" {
		return ""
	}
	return filepath.Join(ws, ".agents", "skills")
}

func skillBackupsDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		if err == nil {
			err = fmt.Errorf("unable to resolve home directory")
		}
		return "", err
	}
	return filepath.Join(home, ".unjess", "backups", "skills"), nil
}

func isSymlink(path string) (bool, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return false, err
	}
	return info.Mode()&os.ModeSymlink != 0, nil
}

// evalSymlinksOrMissing resolves symlinks on path, or on its deepest existing ancestor
// if path does not yet exist.
func evalSymlinksOrMissing(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved, nil
	} else if !os.IsNotExist(err) {
		return "", err
	}

	var tail []string
	cur := abs
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", fmt.Errorf("cannot canonicalize path %q", path)
		}
		tail = append([]string{filepath.Base(cur)}, tail...)
		cur = parent
		resolved, err := filepath.EvalSymlinks(cur)
		if err == nil {
			return filepath.Join(append([]string{resolved}, tail...)...), nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
	}
}

// canonicalPathWithinRoot verifies that targetPath resolves strictly inside rootDir
// (never equal to rootDir itself, never traversing out via .., and never escaping via symlinks).
func canonicalPathWithinRoot(rootDir, targetPath string) (string, error) {
	if strings.TrimSpace(rootDir) == "" {
		return "", fmt.Errorf("skills root directory is empty")
	}
	if strings.TrimSpace(targetPath) == "" {
		return "", fmt.Errorf("target path is empty")
	}
	if strings.ContainsRune(targetPath, '\x00') {
		return "", fmt.Errorf("target path contains NUL byte")
	}

	rootReal, err := evalSymlinksOrMissing(rootDir)
	if err != nil {
		return "", fmt.Errorf("failed to resolve skills root: %w", err)
	}
	targetAbs, err := filepath.Abs(targetPath)
	if err != nil {
		return "", fmt.Errorf("failed to resolve target path: %w", err)
	}
	targetReal, err := evalSymlinksOrMissing(targetAbs)
	if err != nil {
		return "", fmt.Errorf("failed to canonicalize target path: %w", err)
	}

	if volR, volT := filepath.VolumeName(rootReal), filepath.VolumeName(targetReal); !strings.EqualFold(volR, volT) {
		return "", fmt.Errorf("path %q escapes skills root %q", targetPath, rootDir)
	}

	rel, err := filepath.Rel(rootReal, targetReal)
	if err != nil {
		return "", fmt.Errorf("path %q escapes skills root %q", targetPath, rootDir)
	}
	if rel == "." || rel == ".." || filepath.IsAbs(rel) || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path %q must be strictly inside skills root %q", targetPath, rootDir)
	}
	return targetReal, nil
}

func readFileBounded(path string, maxBytes int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("file %s exceeds max size of %d bytes", filepath.Base(path), maxBytes)
	}
	return data, nil
}

// ---------------------------------------------------------------------------
// Sidecar & Content Hash Helpers
// ---------------------------------------------------------------------------

func isBinaryContent(data []byte) bool {
	limit := len(data)
	if limit > 8192 {
		limit = 8192
	}
	return bytes.IndexByte(data[:limit], 0) >= 0
}

func hashFileNormalized(path string) (string, error) {
	data, err := readFileBounded(path, maxSingleFileBytes)
	if err != nil {
		return "", err
	}
	if !isBinaryContent(data) {
		data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	}
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

func normalizeHash(h string) string {
	h = strings.TrimSpace(strings.ToLower(h))
	if h == "" {
		return ""
	}
	return strings.TrimPrefix(h, "sha256:")
}

// ComputeDirHash returns a deterministic SHA-256 content hash ("sha256:<hex>")
// and normalized slash-path file manifest for skillDir, excluding .git and
// .unjess-skill.json. Symlinks inside skillDir are rejected.
func ComputeDirHash(skillDir string) (string, map[string]string, error) {
	manifest := make(map[string]string)
	var totalBytes int64
	fileCount := 0

	err := filepath.WalkDir(skillDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == skillDir {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if strings.EqualFold(name, ".git") {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			rel, _ := filepath.Rel(skillDir, path)
			return fmt.Errorf("symlink rejected while hashing skill file: %s", filepath.ToSlash(rel))
		}
		if strings.EqualFold(name, SidecarFilename) {
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		fileCount++
		if fileCount > maxSkillFiles {
			return fmt.Errorf("skill exceeds max file count (%d)", maxSkillFiles)
		}
		if info.Size() > maxSingleFileBytes {
			return fmt.Errorf("skill file %s exceeds max file size (%d bytes)", name, maxSingleFileBytes)
		}
		totalBytes += info.Size()
		if totalBytes > maxSkillTotalBytes {
			return fmt.Errorf("skill exceeds max total size (%d bytes)", maxSkillTotalBytes)
		}

		rel, err := filepath.Rel(skillDir, path)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		fh, err := hashFileNormalized(path)
		if err != nil {
			return err
		}
		manifest[relSlash] = fh
		return nil
	})
	if err != nil {
		return "", nil, err
	}

	keys := make([]string, 0, len(manifest))
	for k := range manifest {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	h := sha256.New()
	for _, k := range keys {
		_, _ = io.WriteString(h, k)
		_, _ = io.WriteString(h, "\x00")
		_, _ = io.WriteString(h, manifest[k])
		_, _ = io.WriteString(h, "\n")
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), manifest, nil
}

func diffManifests(oldManifest, newManifest map[string]string) SkillDiffSummary {
	var diff SkillDiffSummary
	scriptSet := make(map[string]bool)

	recordScript := func(rel string) {
		lower := strings.ToLower(rel)
		if strings.HasPrefix(lower, "scripts/") {
			scriptSet[rel] = true
		}
	}

	for path, newHash := range newManifest {
		oldHash, existed := oldManifest[path]
		if !existed {
			diff.AddedFiles = append(diff.AddedFiles, path)
			recordScript(path)
		} else if normalizeHash(oldHash) != normalizeHash(newHash) {
			diff.ModifiedFiles = append(diff.ModifiedFiles, path)
			recordScript(path)
		}
	}
	for path := range oldManifest {
		if _, exists := newManifest[path]; !exists {
			diff.RemovedFiles = append(diff.RemovedFiles, path)
			recordScript(path)
		}
	}

	sort.Strings(diff.AddedFiles)
	sort.Strings(diff.RemovedFiles)
	sort.Strings(diff.ModifiedFiles)
	for sp := range scriptSet {
		diff.ScriptsChanged = append(diff.ScriptsChanged, sp)
	}
	sort.Strings(diff.ScriptsChanged)
	return diff
}

func (d SkillDiffSummary) hasChanges() bool {
	return len(d.AddedFiles) > 0 || len(d.RemovedFiles) > 0 || len(d.ModifiedFiles) > 0
}

func (d SkillDiffSummary) summaryString() string {
	var parts []string
	if len(d.ModifiedFiles) > 0 {
		parts = append(parts, fmt.Sprintf("%d modified: %s", len(d.ModifiedFiles), strings.Join(d.ModifiedFiles, ", ")))
	}
	if len(d.AddedFiles) > 0 {
		parts = append(parts, fmt.Sprintf("%d added: %s", len(d.AddedFiles), strings.Join(d.AddedFiles, ", ")))
	}
	if len(d.RemovedFiles) > 0 {
		parts = append(parts, fmt.Sprintf("%d removed: %s", len(d.RemovedFiles), strings.Join(d.RemovedFiles, ", ")))
	}
	return strings.Join(parts, "; ")
}

// ReadSidecar reads and normalizes .unjess-skill.json from skillDir.
// Returns os.ErrNotExist wrapped if no sidecar exists.
func ReadSidecar(skillDir string) (*SkillSidecar, error) {
	sidecarPath := filepath.Join(skillDir, SidecarFilename)
	if sym, err := isSymlink(sidecarPath); err != nil {
		return nil, err
	} else if sym {
		return nil, fmt.Errorf("sidecar file must not be a symlink")
	}
	data, err := readFileBounded(sidecarPath, 512*1024)
	if err != nil {
		return nil, err
	}
	var sc SkillSidecar
	if err := json.Unmarshal(data, &sc); err != nil {
		return nil, fmt.Errorf("invalid %s: %w", SidecarFilename, err)
	}
	if sc.Ref == "" && sc.Branch != "" {
		sc.Ref = sc.Branch
	} else if sc.Branch == "" && sc.Ref != "" {
		sc.Branch = sc.Ref
	}
	if sc.SchemaVersion == 0 {
		sc.SchemaVersion = sidecarSchemaVersion
	}
	return &sc, nil
}

// WriteSidecar atomically writes .unjess-skill.json into skillDir.
func WriteSidecar(skillDir string, sc *SkillSidecar) error {
	if sc == nil {
		return fmt.Errorf("sidecar is nil")
	}
	cp := *sc
	cp.SchemaVersion = sidecarSchemaVersion
	if cp.Ref == "" && cp.Branch != "" {
		cp.Ref = cp.Branch
	} else if cp.Branch == "" && cp.Ref != "" {
		cp.Branch = cp.Ref
	}
	data, err := json.MarshalIndent(&cp, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	target := filepath.Join(skillDir, SidecarFilename)
	tmp, err := os.CreateTemp(skillDir, ".unjess-sidecar-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpPath, 0644); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, target); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// inferGitDirMetadata inspects a legacy .git directory using pure Go file reads
// (no subprocess) to infer repo URL, branch ref, and commit SHA.
func inferGitDirMetadata(skillDir string) *SkillSidecar {
	gitDir := filepath.Join(skillDir, ".git")
	info, err := os.Lstat(gitDir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil
	}

	cfgBytes, err := readFileBounded(filepath.Join(gitDir, "config"), 128*1024)
	if err != nil {
		return nil
	}

	var originURL string
	inOrigin := false
	for _, rawLine := range strings.Split(string(cfgBytes), "\n") {
		line := strings.TrimSpace(rawLine)
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			inOrigin = strings.EqualFold(line, `[remote "origin"]`)
			continue
		}
		if inOrigin && strings.HasPrefix(strings.ToLower(line), "url") {
			parts := strings.SplitN(line, "=", 2)
			if len(parts) == 2 {
				originURL = strings.TrimSpace(parts[1])
				break
			}
		}
	}
	if originURL == "" {
		return nil
	}
	// Normalize SSH GitHub remote into HTTPS strictly for inference.
	if strings.HasPrefix(originURL, "git@github.com:") {
		originURL = "https://github.com/" + strings.TrimPrefix(originURL, "git@github.com:")
	}
	spec, err := ParseGitHubURL(originURL)
	if err != nil {
		return nil
	}

	ref := ""
	commit := ""
	if headBytes, err := readFileBounded(filepath.Join(gitDir, "HEAD"), 4096); err == nil {
		head := strings.TrimSpace(string(headBytes))
		if strings.HasPrefix(head, "ref: ") {
			fullRef := strings.TrimSpace(strings.TrimPrefix(head, "ref: "))
			if strings.HasPrefix(fullRef, "refs/heads/") {
				candRef := strings.TrimPrefix(fullRef, "refs/heads/")
				if ValidateGitRef(candRef) == nil {
					ref = candRef
				}
			}
			// Read loose ref if present (safely contained inside .git).
			refFile := filepath.Join(gitDir, filepath.FromSlash(fullRef))
			if _, err := canonicalPathWithinRoot(gitDir, refFile); err == nil {
				if rb, err := readFileBounded(refFile, 1024); err == nil {
					c := strings.TrimSpace(string(rb))
					if isHexSHA(c) {
						commit = c
					}
				}
			}
			// Check packed-refs fallback.
			if commit == "" {
				if pb, err := readFileBounded(filepath.Join(gitDir, "packed-refs"), 256*1024); err == nil {
					for _, raw := range strings.Split(string(pb), "\n") {
						line := strings.TrimSpace(raw)
						if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "^") {
							continue
						}
						fields := strings.Fields(line)
						if len(fields) == 2 && fields[1] == fullRef && isHexSHA(fields[0]) {
							commit = fields[0]
							break
						}
					}
				}
			}
		} else if isHexSHA(head) {
			commit = head
		}
	}

	return &SkillSidecar{
		SchemaVersion: sidecarSchemaVersion,
		SourceType:    "github",
		RepoURL:       spec.CanonicalURL(),
		Owner:         spec.Owner,
		Repo:          spec.Repo,
		Ref:           ref,
		Branch:        ref,
		InstallMode:   "git",
		Commit:        commit,
	}
}

func isHexSHA(s string) bool {
	if len(s) < 7 || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')) {
			return false
		}
	}
	return true
}

func inferFrontmatterSidecar(repoURL string) *SkillSidecar {
	if strings.TrimSpace(repoURL) == "" {
		return nil
	}
	spec, err := ParseGitHubURL(repoURL)
	if err != nil {
		return nil
	}
	return &SkillSidecar{
		SchemaVersion: sidecarSchemaVersion,
		SourceType:    "github",
		RepoURL:       spec.CanonicalURL(),
		Owner:         spec.Owner,
		Repo:          spec.Repo,
		SubPath:       spec.SubPath,
		Ref:           spec.Ref,
		Branch:        spec.Ref,
		InstallMode:   "legacy_frontmatter",
	}
}

func resolveSkillSidecar(skill *SkillInfo) (sc *SkillSidecar, fromDisk bool) {
	if skill == nil || skill.Path == "" {
		return nil, false
	}
	info, err := os.Lstat(skill.Path)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		if inferred := inferFrontmatterSidecar(skill.RepoURL); inferred != nil {
			return inferred, false
		}
		return nil, false
	}
	if diskSC, err := ReadSidecar(skill.Path); err == nil {
		return diskSC, true
	}
	if gitSC := inferGitDirMetadata(skill.Path); gitSC != nil {
		return gitSC, false
	}
	if fmSC := inferFrontmatterSidecar(skill.RepoURL); fmSC != nil {
		return fmSC, false
	}
	return nil, false
}

func enrichSkillWithSidecar(skill *SkillInfo) {
	if skill == nil {
		return
	}
	skill.Slug = toSlug(skill.Name)
	sc, fromDisk := resolveSkillSidecar(skill)
	skill.HasSidecar = fromDisk
	if sc == nil {
		if skill.SourceType == "" {
			skill.SourceType = "unknown"
		}
		skill.Updatable = false
		return
	}
	if sc.RepoURL != "" {
		skill.RepoURL = sc.RepoURL
	}
	skill.SourceType = sc.SourceType
	skill.Ref = sc.Ref
	skill.Branch = sc.Branch
	skill.SubPath = sc.SubPath
	skill.Commit = sc.Commit
	skill.InstalledAt = sc.InstalledAt
	skill.UpdatedAt = sc.UpdatedAt
	skill.ContentHash = sc.ContentHash
	if sc.SourceType == "github" && sc.RepoURL != "" {
		if _, err := ParseGitHubURL(sc.RepoURL); err == nil {
			skill.Updatable = true
		}
	}
	if fromDisk && sc.ContentHash != "" {
		if curHash, _, err := ComputeDirHash(skill.Path); err == nil {
			skill.LocalModified = normalizeHash(curHash) != normalizeHash(sc.ContentHash)
		}
	}
}

// ---------------------------------------------------------------------------
// YAML Frontmatter Parsing
// ---------------------------------------------------------------------------

func unquoteYAMLScalar(val string) string {
	trimmed := strings.TrimSpace(val)
	if len(trimmed) >= 2 {
		if (trimmed[0] == '"' && trimmed[len(trimmed)-1] == '"') ||
			(trimmed[0] == '\'' && trimmed[len(trimmed)-1] == '\'') {
			if u, err := strconv.Unquote(trimmed); err == nil {
				return u
			}
			return trimmed[1 : len(trimmed)-1]
		}
	}
	return trimmed
}

func parseYAMLFrontmatterFallback(yamlPart string) map[string]any {
	meta := make(map[string]any)
	var triggers []string
	inTriggers := false

	for _, rawLine := range strings.Split(yamlPart, "\n") {
		line := strings.TrimRight(rawLine, "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if inTriggers {
			if strings.HasPrefix(trimmed, "-") {
				item := unquoteYAMLScalar(strings.TrimPrefix(trimmed, "-"))
				if item != "" {
					triggers = append(triggers, item)
				}
				continue
			} else if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
				continue
			} else {
				inTriggers = false
			}
		}

		if strings.HasPrefix(trimmed, "name:") {
			meta["name"] = unquoteYAMLScalar(strings.TrimPrefix(trimmed, "name:"))
		} else if strings.HasPrefix(trimmed, "description:") {
			meta["description"] = unquoteYAMLScalar(strings.TrimPrefix(trimmed, "description:"))
		} else if strings.HasPrefix(trimmed, "folder:") {
			meta["folder"] = unquoteYAMLScalar(strings.TrimPrefix(trimmed, "folder:"))
		} else if strings.HasPrefix(trimmed, "category:") {
			meta["folder"] = unquoteYAMLScalar(strings.TrimPrefix(trimmed, "category:"))
		} else if strings.HasPrefix(trimmed, "repo_url:") {
			meta["repo_url"] = unquoteYAMLScalar(strings.TrimPrefix(trimmed, "repo_url:"))
		} else if strings.HasPrefix(trimmed, "repository:") {
			meta["repo_url"] = unquoteYAMLScalar(strings.TrimPrefix(trimmed, "repository:"))
		} else if strings.HasPrefix(trimmed, "triggers:") {
			rest := strings.TrimSpace(strings.TrimPrefix(trimmed, "triggers:"))
			if rest == "" {
				inTriggers = true
			} else {
				clean := strings.Trim(rest, "[]")
				for _, part := range strings.Split(clean, ",") {
					item := unquoteYAMLScalar(part)
					if item != "" {
						triggers = append(triggers, item)
					}
				}
			}
		}
	}
	if len(triggers) > 0 {
		meta["triggers"] = triggers
	}
	return meta
}

// parseYAMLFrontmatter parses YAML frontmatter enclosed in --- at the start of markdown.
// Resiliently strips stacked --- blocks and falls back to line-by-line parsing if unquoted colons break YAML.
func parseYAMLFrontmatter(text string) (map[string]any, string) {
	mergedMeta := make(map[string]any)
	hasMeta := false
	current := strings.TrimPrefix(text, "\uFEFF")

	for {
		trimmed := strings.TrimLeft(current, "\r\n\t ")
		if !strings.HasPrefix(trimmed, "---") {
			break
		}

		rest := strings.TrimPrefix(trimmed, "---")
		if strings.HasPrefix(rest, "\r\n") {
			rest = strings.TrimPrefix(rest, "\r\n")
		} else if strings.HasPrefix(rest, "\n") {
			rest = strings.TrimPrefix(rest, "\n")
		} else {
			break
		}

		endIdx := strings.Index(rest, "\n---")
		delimiterLen := 4
		if endIdx == -1 {
			endIdx = strings.Index(rest, "\r\n---")
			delimiterLen = 5
		}
		if endIdx == -1 {
			break
		}

		yamlPart := rest[:endIdx]
		after := rest[endIdx+delimiterLen:]
		after = strings.TrimLeft(after, "\r\n")

		var blockMeta map[string]any
		if err := yaml.Unmarshal([]byte(yamlPart), &blockMeta); err != nil || blockMeta == nil {
			blockMeta = parseYAMLFrontmatterFallback(yamlPart)
		}
		for k, v := range blockMeta {
			if _, exists := mergedMeta[k]; !exists || mergedMeta[k] == "" {
				mergedMeta[k] = v
			}
		}
		hasMeta = true
		current = after
	}

	if !hasMeta {
		return nil, text
	}
	return mergedMeta, current
}

// extractTriggers extracts trigger strings from yaml frontmatter value (slice or comma-separated).
func extractTriggers(v any) []string {
	var triggers []string
	switch val := v.(type) {
	case []any:
		for _, item := range val {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				triggers = append(triggers, strings.TrimSpace(s))
			}
		}
	case []string:
		for _, s := range val {
			if strings.TrimSpace(s) != "" {
				triggers = append(triggers, strings.TrimSpace(s))
			}
		}
	case string:
		for _, s := range strings.Split(val, ",") {
			if strings.TrimSpace(s) != "" {
				triggers = append(triggers, strings.TrimSpace(s))
			}
		}
	}
	return triggers
}

// ---------------------------------------------------------------------------
// Loaders & Discovery
// ---------------------------------------------------------------------------

func loadSkillMDSkill(dir, skillMDPath string) *SkillInfo {
	data, err := readFileBounded(skillMDPath, maxSkillReadBytes)
	if err != nil {
		return nil
	}
	meta, body := parseYAMLFrontmatter(string(data))
	name := filepath.Base(dir)
	description := ""
	var triggers []string
	repoURL := ""
	folder := ""

	if meta != nil {
		if n, ok := meta["name"].(string); ok && strings.TrimSpace(n) != "" {
			name = strings.TrimSpace(n)
		}
		if d, ok := meta["description"].(string); ok {
			description = strings.TrimSpace(d)
		}
		if t, ok := meta["triggers"]; ok {
			triggers = extractTriggers(t)
		}
		if r, ok := meta["repo_url"].(string); ok {
			repoURL = strings.TrimSpace(r)
		} else if r, ok := meta["repository"].(string); ok {
			repoURL = strings.TrimSpace(r)
		}
		if f, ok := meta["folder"].(string); ok && strings.TrimSpace(f) != "" {
			folder = strings.TrimSpace(f)
		} else if f, ok := meta["category"].(string); ok && strings.TrimSpace(f) != "" {
			folder = strings.TrimSpace(f)
		}
	}

	return &SkillInfo{
		Name:         name,
		Description:  description,
		Triggers:     triggers,
		Path:         dir,
		Instructions: body,
		RepoURL:      repoURL,
		Folder:       folder,
		Metadata:     meta,
	}
}

func loadDirJSONSkill(dir, skillJSONPath string) *SkillInfo {
	data, err := readFileBounded(skillJSONPath, maxSkillReadBytes)
	if err != nil {
		return nil
	}
	var meta map[string]any
	if err := json.Unmarshal(data, &meta); err != nil {
		return nil
	}

	name := filepath.Base(dir)
	if n, ok := meta["name"].(string); ok && strings.TrimSpace(n) != "" {
		name = strings.TrimSpace(n)
	}
	description := ""
	if d, ok := meta["description"].(string); ok {
		description = strings.TrimSpace(d)
	}
	triggers := extractTriggers(meta["triggers"])

	instructions := ""
	if instr, ok := meta["instructions"].(string); ok && instr != "" {
		instructions = instr
	} else {
		for _, cand := range []string{"instructions.md", "README.md"} {
			candPath := filepath.Join(dir, cand)
			if cData, err := readFileBounded(candPath, maxSkillReadBytes); err == nil {
				instructions = string(cData)
				break
			}
		}
	}

	repoURL := ""
	if r, ok := meta["repo_url"].(string); ok {
		repoURL = strings.TrimSpace(r)
	} else if r, ok := meta["repository"].(string); ok {
		repoURL = strings.TrimSpace(r)
	}

	return &SkillInfo{
		Name:         name,
		Description:  description,
		Triggers:     triggers,
		Path:         dir,
		Instructions: instructions,
		RepoURL:      repoURL,
		Metadata:     meta,
	}
}

func loadStandaloneJSONSkill(jsonPath string) *SkillInfo {
	data, err := readFileBounded(jsonPath, maxSkillReadBytes)
	if err != nil {
		return nil
	}
	var meta map[string]any
	if err := json.Unmarshal(data, &meta); err != nil {
		return nil
	}

	stem := strings.TrimSuffix(filepath.Base(jsonPath), ".json")
	name := stem
	if n, ok := meta["name"].(string); ok && strings.TrimSpace(n) != "" {
		name = strings.TrimSpace(n)
	}
	description := ""
	if d, ok := meta["description"].(string); ok {
		description = strings.TrimSpace(d)
	}
	triggers := extractTriggers(meta["triggers"])
	instructions := ""
	if instr, ok := meta["instructions"].(string); ok {
		instructions = instr
	}
	repoURL := ""
	if r, ok := meta["repo_url"].(string); ok {
		repoURL = strings.TrimSpace(r)
	} else if r, ok := meta["repository"].(string); ok {
		repoURL = strings.TrimSpace(r)
	}

	return &SkillInfo{
		Name:         name,
		Description:  description,
		Triggers:     triggers,
		Path:         jsonPath,
		Instructions: instructions,
		RepoURL:      repoURL,
		Metadata:     meta,
	}
}

// DiscoverSkills scans global (~/.unjess/skills) and workspace (.agents/skills) roots,
// returning installed skills sorted alphabetically.
func DiscoverSkills(workspacePath string) []SkillInfo {
	var roots []string
	if globalDir, err := globalSkillsDir(); err == nil {
		roots = append(roots, globalDir)
	}
	wsSkillsDir := workspaceSkillsDir(workspacePath)
	if wsSkillsDir != "" {
		roots = append(roots, wsSkillsDir)
	}

	skillsByName := make(map[string]SkillInfo)

	for _, root := range roots {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}

		for _, entry := range entries {
			// Skip hidden temp/staging directories (e.g. .unjess-stage-*, .unjess-old-*).
			if strings.HasPrefix(entry.Name(), ".") {
				continue
			}
			fullPath := filepath.Join(root, entry.Name())
			var skill *SkillInfo

			if entry.IsDir() {
				skillMDPath := filepath.Join(fullPath, "SKILL.md")
				skillJSONPath := filepath.Join(fullPath, "skill.json")

				if _, err := os.Stat(skillMDPath); err == nil {
					skill = loadSkillMDSkill(fullPath, skillMDPath)
				} else if _, err := os.Stat(skillJSONPath); err == nil {
					skill = loadDirJSONSkill(fullPath, skillJSONPath)
				}
			} else if strings.HasSuffix(entry.Name(), ".json") {
				skill = loadStandaloneJSONSkill(fullPath)
			}

			if skill == nil {
				continue
			}

			if wsSkillsDir != "" && root == wsSkillsDir {
				skill.Scope = "workspace"
			} else {
				skill.Scope = "global"
			}

			enrichSkillWithSidecar(skill)
			skillsByName[skill.Name] = *skill
		}
	}

	result := make([]SkillInfo, 0, len(skillsByName))
	for _, s := range skillsByName {
		result = append(result, s)
	}

	sort.Slice(result, func(i, j int) bool {
		li, lj := strings.ToLower(result[i].Name), strings.ToLower(result[j].Name)
		if li != lj {
			return li < lj
		}
		return result[i].Slug < result[j].Slug
	})

	return result
}

// ---------------------------------------------------------------------------
// Save, LinkRepo & Delete
// ---------------------------------------------------------------------------

// SaveSkill creates or updates a skill file in SKILL.md format.
func SaveSkill(req SkillSaveRequest) (SkillInfo, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return SkillInfo{}, fmt.Errorf("name is required")
	}

	slug := toSlug(name)
	scope := strings.ToLower(req.Scope)
	var rootDir string
	if scope == "workspace" && strings.TrimSpace(req.Workspace) != "" {
		rootDir = workspaceSkillsDir(req.Workspace)
	} else {
		var err error
		rootDir, err = globalSkillsDir()
		if err != nil {
			return SkillInfo{}, err
		}
		scope = "global"
	}

	targetDir := filepath.Join(rootDir, slug)
	if err := os.MkdirAll(rootDir, 0755); err != nil {
		return SkillInfo{}, err
	}
	if _, err := canonicalPathWithinRoot(rootDir, targetDir); err != nil {
		return SkillInfo{}, err
	}
	if err := os.MkdirAll(targetDir, 0755); err != nil {
		return SkillInfo{}, err
	}

	skillFile := filepath.Join(targetDir, "SKILL.md")

	// Strip any accidental leading frontmatter from Instructions so frontmatter never duplicates.
	embeddedMeta, cleanInstructions := parseYAMLFrontmatter(req.Instructions)
	cleanInstructions = strings.TrimSpace(cleanInstructions)

	desc := strings.TrimSpace(req.Description)
	if desc == "" && embeddedMeta != nil {
		if d, ok := embeddedMeta["description"].(string); ok {
			desc = strings.TrimSpace(d)
		}
	}
	folder := strings.TrimSpace(req.Folder)
	if folder == "" && embeddedMeta != nil {
		if f, ok := embeddedMeta["folder"].(string); ok {
			folder = strings.TrimSpace(f)
		}
	}
	repoURL := strings.TrimSpace(req.RepoURL)
	if repoURL == "" && embeddedMeta != nil {
		if r, ok := embeddedMeta["repo_url"].(string); ok {
			repoURL = strings.TrimSpace(r)
		}
	}

	var cleanTriggers []string
	seenTrig := make(map[string]bool)
	for _, t := range req.Triggers {
		ct := strings.TrimSpace(t)
		if ct != "" && !seenTrig[strings.ToLower(ct)] {
			seenTrig[strings.ToLower(ct)] = true
			cleanTriggers = append(cleanTriggers, ct)
		}
	}
	if len(cleanTriggers) == 0 && embeddedMeta != nil {
		if t, ok := embeddedMeta["triggers"]; ok {
			for _, ct := range extractTriggers(t) {
				if ct != "" && !seenTrig[strings.ToLower(ct)] {
					seenTrig[strings.ToLower(ct)] = true
					cleanTriggers = append(cleanTriggers, ct)
				}
			}
		}
	}

	var sb strings.Builder
	sb.WriteString("---\n")
	sb.WriteString(fmt.Sprintf("name: %s\n", strconv.Quote(name)))
	if desc != "" {
		sb.WriteString(fmt.Sprintf("description: %s\n", strconv.Quote(desc)))
	}
	if folder != "" {
		sb.WriteString(fmt.Sprintf("folder: %s\n", strconv.Quote(folder)))
	}
	if len(cleanTriggers) > 0 {
		sb.WriteString("triggers:\n")
		for _, t := range cleanTriggers {
			sb.WriteString(fmt.Sprintf("  - %s\n", strconv.Quote(t)))
		}
	}
	if repoURL != "" {
		sb.WriteString(fmt.Sprintf("repo_url: %s\n", strconv.Quote(repoURL)))
	}
	sb.WriteString("---\n\n")
	sb.WriteString(cleanInstructions)
	if !strings.HasSuffix(cleanInstructions, "\n") {
		sb.WriteString("\n")
	}

	if err := os.WriteFile(skillFile, []byte(sb.String()), 0644); err != nil {
		return SkillInfo{}, err
	}

	info := SkillInfo{
		Name:         name,
		Slug:         slug,
		Description:  desc,
		Triggers:     cleanTriggers,
		Path:         targetDir,
		Scope:        scope,
		Instructions: cleanInstructions,
		RepoURL:      repoURL,
		Folder:       folder,
		SourceType:   "local",
	}
	enrichSkillWithSidecar(&info)
	return info, nil
}

// LinkRepo associates an existing global skill (matched by slug or directory name)
// with a GitHub repository by writing .unjess-skill.json so it becomes updatable.
func LinkRepo(slug, repoURL, subpath, ref string) (*SkillSidecar, error) {
	return LinkRepoInWorkspace(slug, repoURL, subpath, ref, "")
}

// LinkRepoInWorkspace associates an existing global or workspace skill with a GitHub repo.
func LinkRepoInWorkspace(slug, repoURL, subpath, ref, workspace string) (*SkillSidecar, error) {
	if err := ValidateSkillName(slug); err != nil {
		return nil, err
	}
	spec, err := ParseGitHubURL(repoURL)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(subpath) != "" {
		cleanSub, err := ValidateSubPath(subpath)
		if err != nil {
			return nil, err
		}
		spec.SubPath = cleanSub
	}
	if strings.TrimSpace(ref) != "" {
		if err := ValidateGitRef(ref); err != nil {
			return nil, err
		}
		spec.Ref = strings.TrimSpace(ref)
	}

	skill, rootDir, err := findSkillAndRoot(slug, workspace)
	if err != nil {
		return nil, err
	}
	if _, err := canonicalPathWithinRoot(rootDir, skill.Path); err != nil {
		return nil, err
	}
	info, err := os.Lstat(skill.Path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("refusing to link symlinked skill path %q", skill.Path)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("only directory-based skills can be linked to a GitHub repository")
	}

	contentHash, manifest, err := ComputeDirHash(skill.Path)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC().Format(time.RFC3339)
	installedAt := now
	commit := ""
	if existing, err := ReadSidecar(skill.Path); err == nil {
		if existing.InstalledAt != "" {
			installedAt = existing.InstalledAt
		}
		if existing.RepoURL == spec.CanonicalURL() && existing.SubPath == spec.SubPath && existing.Ref == spec.Ref {
			commit = existing.Commit
		}
	}

	sc := &SkillSidecar{
		SchemaVersion: sidecarSchemaVersion,
		SourceType:    "github",
		RepoURL:       spec.CanonicalURL(),
		Owner:         spec.Owner,
		Repo:          spec.Repo,
		SubPath:       spec.SubPath,
		Ref:           spec.Ref,
		Branch:        spec.Ref,
		InstallMode:   "linked",
		Commit:        commit,
		InstalledAt:   installedAt,
		UpdatedAt:     now,
		ContentHash:   contentHash,
		FilesManifest: manifest,
	}
	if err := WriteSidecar(skill.Path, sc); err != nil {
		return nil, err
	}
	return sc, nil
}

func allowedSkillRoots(workspace string) []string {
	var roots []string
	if g, err := globalSkillsDir(); err == nil {
		roots = append(roots, g)
	}
	if ws := workspaceSkillsDir(workspace); ws != "" {
		roots = append(roots, ws)
	}
	return roots
}

func findSkillAndRoot(slugOrName, workspace string) (*SkillInfo, string, error) {
	if err := ValidateSkillName(slugOrName); err != nil {
		return nil, "", err
	}
	wantLower := strings.ToLower(strings.TrimSpace(slugOrName))
	wantSlug := toSlug(slugOrName)

	all := DiscoverSkills(workspace)
	roots := allowedSkillRoots(workspace)
	for i := range all {
		s := &all[i]
		dirBase := strings.ToLower(filepath.Base(s.Path))
		if strings.ToLower(s.Name) == wantLower || strings.ToLower(s.Slug) == wantSlug || dirBase == wantLower || dirBase == wantSlug {
			for _, root := range roots {
				if _, err := canonicalPathWithinRoot(root, s.Path); err == nil {
					return s, root, nil
				}
			}
			return nil, "", fmt.Errorf("skill path %q is outside allowed skills directories", s.Path)
		}
	}
	return nil, "", fmt.Errorf("skill %q not found", slugOrName)
}

// DeleteSkill deletes a skill strictly contained inside ~/.unjess/skills or
// <workspace>/.agents/skills. Rejects traversal, root deletion, and escaping symlinks.
func DeleteSkill(name, pathParam, workspace string) ([]string, error) {
	if strings.TrimSpace(name) == "" && strings.TrimSpace(pathParam) == "" {
		return nil, fmt.Errorf("skill name or path is required")
	}

	roots := allowedSkillRoots(workspace)
	if len(roots) == 0 {
		return nil, fmt.Errorf("unable to resolve skills directories")
	}

	var deleted []string
	seen := make(map[string]bool)

	removeChecked := func(root, cand string) (bool, error) {
		canonical, err := canonicalPathWithinRoot(root, cand)
		if err != nil {
			return false, err
		}
		info, err := os.Lstat(cand)
		if err != nil {
			if os.IsNotExist(err) {
				return false, nil
			}
			return false, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return false, fmt.Errorf("refusing to delete symlink %q", cand)
		}
		if seen[strings.ToLower(canonical)] {
			return false, nil
		}
		if err := os.RemoveAll(canonical); err != nil {
			return false, err
		}
		seen[strings.ToLower(canonical)] = true
		deleted = append(deleted, canonical)
		return true, nil
	}

	if strings.TrimSpace(pathParam) != "" {
		cleanParam := strings.TrimSpace(pathParam)
		if strings.ContainsRune(cleanParam, '\x00') {
			return nil, fmt.Errorf("invalid skill path")
		}
		var matchedRoot string
		for _, root := range roots {
			if _, err := canonicalPathWithinRoot(root, cleanParam); err == nil {
				matchedRoot = root
				break
			}
		}
		if matchedRoot == "" {
			return nil, fmt.Errorf("refusing to delete path %q: outside allowed skills directories", pathParam)
		}
		if _, err := removeChecked(matchedRoot, cleanParam); err != nil {
			return nil, err
		}
	}

	if strings.TrimSpace(name) != "" {
		if err := ValidateSkillName(name); err != nil {
			return nil, err
		}
		rawName := strings.TrimSpace(name)
		slug := toSlug(rawName)
		names := []string{rawName}
		if slug != rawName && strings.ToLower(slug) != strings.ToLower(rawName) {
			names = append(names, slug)
		}

		for _, root := range roots {
			if _, err := os.Stat(root); os.IsNotExist(err) {
				continue
			}
			for _, n := range names {
				for _, cand := range []string{
					filepath.Join(root, n),
					filepath.Join(root, n+".json"),
				} {
					if _, err := removeChecked(root, cand); err != nil {
						return deleted, err
					}
				}
			}
		}
	}

	return deleted, nil
}
