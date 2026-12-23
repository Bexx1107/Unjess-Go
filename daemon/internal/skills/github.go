package skills

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	maxFetchFileBytes = 2 * 1024 * 1024 // 2 MiB
	maxFetchTreeBytes = 5 * 1024 * 1024 // 5 MiB
	maxCheckWorkers   = 5
	perSkillTimeout   = 20 * time.Second
)

var (
	githubOwnerRegex = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})$`)
	githubRepoRegex  = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	githubRefRegex   = regexp.MustCompile(`^[A-Za-z0-9._/\-]+$`)

	allowedGitHubHosts = map[string]bool{
		"github.com":                    true,
		"api.github.com":                true,
		"raw.githubusercontent.com":     true,
		"objects.githubusercontent.com": true,
		"codeload.github.com":           true,
	}

	// Test-overridable seams (kept unexported so production callers always hit validated HTTPS/git).
	fetchRemoteCommit    = defaultFetchRemoteCommit
	stageSkillFromGitHub = defaultStageSkillFromGitHub
)

// GitHubSpec is a strictly validated reference to a GitHub repository or skill subpath.
type GitHubSpec struct {
	Owner   string
	Repo    string
	Ref     string
	SubPath string
}

// CanonicalURL returns the canonical HTTPS GitHub URL for this spec.
func (s GitHubSpec) CanonicalURL() string {
	base := fmt.Sprintf("https://github.com/%s/%s", s.Owner, s.Repo)
	if s.SubPath != "" {
		ref := s.Ref
		if ref == "" {
			ref = "HEAD"
		}
		return fmt.Sprintf("%s/tree/%s/%s", base, ref, s.SubPath)
	}
	return base
}

// GitCloneURL returns the HTTPS clone URL for this spec.
func (s GitHubSpec) GitCloneURL() string {
	return fmt.Sprintf("https://github.com/%s/%s.git", s.Owner, s.Repo)
}

// ValidateGitRef validates a branch name, tag, or commit SHA against git option
// injection and illegal ref syntax.
func ValidateGitRef(ref string) error {
	trimmed := strings.TrimSpace(ref)
	if trimmed == "" {
		return nil
	}
	if len(trimmed) > 128 {
		return fmt.Errorf("git ref too long")
	}
	if strings.HasPrefix(trimmed, "-") || strings.HasPrefix(trimmed, "/") || strings.HasSuffix(trimmed, "/") {
		return fmt.Errorf("invalid git ref %q", ref)
	}
	if strings.Contains(trimmed, "..") || strings.Contains(trimmed, "//") || strings.Contains(trimmed, "@{") {
		return fmt.Errorf("invalid git ref %q", ref)
	}
	if strings.HasSuffix(trimmed, ".lock") || strings.HasSuffix(trimmed, ".") {
		return fmt.Errorf("invalid git ref %q", ref)
	}
	if !githubRefRegex.MatchString(trimmed) {
		return fmt.Errorf("invalid git ref %q: contains disallowed characters", ref)
	}
	return nil
}

// ValidateSubPath validates a relative slash-separated subpath inside a repository.
func ValidateSubPath(sub string) (string, error) {
	trimmed := strings.TrimSpace(sub)
	if trimmed == "" {
		return "", nil
	}
	if strings.ContainsRune(trimmed, '\x00') {
		return "", fmt.Errorf("invalid subpath: contains NUL byte")
	}
	if strings.ContainsAny(trimmed, "\\:") {
		return "", fmt.Errorf("invalid subpath %q: backslashes and drive letters are not allowed", sub)
	}
	if strings.HasPrefix(trimmed, "/") {
		return "", fmt.Errorf("invalid subpath %q: absolute path is not allowed", sub)
	}
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("invalid subpath %q: contains control character", sub)
		}
	}
	trimmed = strings.Trim(trimmed, "/")
	if trimmed == "" {
		return "", nil
	}
	segments := strings.Split(trimmed, "/")
	for _, seg := range segments {
		if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, "-") {
			return "", fmt.Errorf("invalid subpath %q: disallowed segment %q", sub, seg)
		}
	}
	cleaned := path.Clean(trimmed)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "/") || strings.HasPrefix(cleaned, "../") {
		return "", fmt.Errorf("invalid subpath %q", sub)
	}
	return cleaned, nil
}

// ParseGitHubURL strictly validates an HTTPS GitHub URL (rejecting http://, file://,
// ssh://, git://, ext::, leading dashes, userinfo, traversal, and disallowed characters).
func ParseGitHubURL(rawURL string) (GitHubSpec, error) {
	raw := strings.TrimSpace(rawURL)
	if raw == "" {
		return GitHubSpec{}, fmt.Errorf("url is required")
	}
	if strings.HasPrefix(raw, "-") {
		return GitHubSpec{}, fmt.Errorf("invalid GitHub URL: must not start with '-'")
	}
	if strings.ContainsRune(raw, '\x00') {
		return GitHubSpec{}, fmt.Errorf("invalid GitHub URL: contains NUL byte")
	}
	if strings.Contains(raw, "\\") {
		return GitHubSpec{}, fmt.Errorf("invalid GitHub URL: backslashes are not allowed")
	}
	if strings.HasPrefix(strings.ToLower(raw), "ext::") {
		return GitHubSpec{}, fmt.Errorf("invalid GitHub URL: ext:: transport is not allowed")
	}

	// Only allow explicit https:// scheme. Reject any other scheme (http://, file://, ssh://, git://, etc.).
	if !strings.HasPrefix(raw, "https://") {
		return GitHubSpec{}, fmt.Errorf("invalid GitHub URL %q: only https://github.com/ URLs are allowed", rawURL)
	}

	u, err := url.Parse(raw)
	if err != nil {
		return GitHubSpec{}, fmt.Errorf("invalid GitHub URL %q: %w", rawURL, err)
	}
	if u.Scheme != "https" {
		return GitHubSpec{}, fmt.Errorf("invalid GitHub URL %q: scheme must be https", rawURL)
	}
	if !strings.EqualFold(u.Host, "github.com") {
		return GitHubSpec{}, fmt.Errorf("invalid GitHub URL %q: host must be github.com", rawURL)
	}
	if u.User != nil {
		return GitHubSpec{}, fmt.Errorf("invalid GitHub URL %q: embedded credentials are not allowed", rawURL)
	}

	cleanPath := strings.Trim(u.Path, "/")
	if cleanPath == "" {
		return GitHubSpec{}, fmt.Errorf("invalid GitHub URL %q: missing owner/repo", rawURL)
	}
	parts := strings.Split(cleanPath, "/")
	if len(parts) < 2 {
		return GitHubSpec{}, fmt.Errorf("invalid GitHub repo format: %s", rawURL)
	}

	owner := parts[0]
	repo := strings.TrimSuffix(parts[1], ".git")
	if !githubOwnerRegex.MatchString(owner) {
		return GitHubSpec{}, fmt.Errorf("invalid GitHub owner %q", owner)
	}
	if repo == "" || repo == "." || repo == ".." || strings.HasPrefix(repo, "-") ||
		strings.Contains(repo, "..") || strings.HasSuffix(repo, ".") || !githubRepoRegex.MatchString(repo) {
		return GitHubSpec{}, fmt.Errorf("invalid GitHub repo %q", repo)
	}

	spec := GitHubSpec{
		Owner: owner,
		Repo:  repo,
	}
	if len(parts) >= 4 && (parts[2] == "tree" || parts[2] == "blob") {
		if err := ValidateGitRef(parts[3]); err != nil {
			return GitHubSpec{}, err
		}
		spec.Ref = parts[3]
		if len(parts) > 4 {
			rawSub := strings.Join(parts[4:], "/")
			rawSub = strings.TrimSuffix(rawSub, "/SKILL.md")
			rawSub = strings.TrimSuffix(rawSub, "/skill.md")
			if strings.EqualFold(rawSub, "SKILL.md") || strings.EqualFold(rawSub, "skill.md") {
				rawSub = ""
			}
			cleanSub, err := ValidateSubPath(rawSub)
			if err != nil {
				return GitHubSpec{}, err
			}
			spec.SubPath = cleanSub
		}
	} else if len(parts) > 2 {
		return GitHubSpec{}, fmt.Errorf("invalid GitHub URL path %q", rawURL)
	}

	return spec, nil
}

// ---------------------------------------------------------------------------
// Safe HTTP & Git Execution
// ---------------------------------------------------------------------------

func newGitHubHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("too many redirects")
			}
			if req.URL.Scheme != "https" || !allowedGitHubHosts[strings.ToLower(req.URL.Hostname())] {
				return fmt.Errorf("blocked redirect to disallowed host %q", req.URL.String())
			}
			return nil
		},
	}
}

func githubAuthToken() string {
	if tok := strings.TrimSpace(os.Getenv("GITHUB_TOKEN")); tok != "" {
		return tok
	}
	return strings.TrimSpace(os.Getenv("GH_TOKEN"))
}

func fetchBounded(ctx context.Context, rawURL, accept string, timeout time.Duration, maxBytes int64) ([]byte, int, error) {
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("User-Agent", "Unjess-Agent/3.3")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	if u, err := url.Parse(rawURL); err == nil && strings.EqualFold(u.Hostname(), "api.github.com") {
		if tok := githubAuthToken(); tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
	}

	client := newGitHubHTTPClient(timeout)
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, resp.StatusCode, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	if int64(len(b)) > maxBytes {
		return nil, resp.StatusCode, fmt.Errorf("response exceeds max allowed size (%d bytes)", maxBytes)
	}
	return b, resp.StatusCode, nil
}

func runGitCommand(ctx context.Context, args ...string) ([]byte, error) {
	baseArgs := []string{
		"-c", "core.symlinks=false",
		"-c", "protocol.allow=never",
		"-c", "protocol.https.allow=always",
	}
	cmd := exec.CommandContext(ctx, "git", append(baseArgs, args...)...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	return cmd.Output()
}

func gitRevParseHEAD(ctx context.Context, repoDir string) string {
	out, err := runGitCommand(ctx, "-C", repoDir, "rev-parse", "HEAD")
	if err != nil {
		return ""
	}
	sha := strings.TrimSpace(string(out))
	if isHexSHA(sha) {
		return sha
	}
	return ""
}

// ---------------------------------------------------------------------------
// Safe Copy, Backup & Windows-Safe Atomic Swap
// ---------------------------------------------------------------------------

func copyFile(src, dst string) error {
	linfo, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if linfo.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("symlink rejected during copy: %s", filepath.Base(src))
	}
	if !linfo.Mode().IsRegular() {
		return fmt.Errorf("non-regular file rejected during copy: %s", filepath.Base(src))
	}
	if linfo.Size() > maxSingleFileBytes {
		return fmt.Errorf("file %s exceeds max size (%d bytes)", filepath.Base(src), maxSingleFileBytes)
	}

	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return err
	}

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		return err
	}

	n, copyErr := io.Copy(out, io.LimitReader(in, maxSingleFileBytes+1))
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(dst)
		return copyErr
	}
	if closeErr != nil {
		_ = os.Remove(dst)
		return closeErr
	}
	if n > maxSingleFileBytes {
		_ = os.Remove(dst)
		return fmt.Errorf("file %s exceeds max size (%d bytes)", filepath.Base(src), maxSingleFileBytes)
	}

	// Preserve only standard rwx bits (never setuid/setgid/sticky).
	safeMode := linfo.Mode().Perm() & 0755
	if safeMode == 0 {
		safeMode = 0644
	}
	_ = os.Chmod(dst, safeMode)
	return nil
}

func copyDir(src, dst string) error {
	if sym, err := isSymlink(src); err != nil {
		return err
	} else if sym {
		return fmt.Errorf("symlink source directory rejected: %s", src)
	}
	if err := os.MkdirAll(dst, 0755); err != nil {
		return err
	}

	fileCount := 0
	var totalBytes int64
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == src {
			return nil
		}
		name := d.Name()
		if d.IsDir() && strings.EqualFold(name, ".git") {
			return filepath.SkipDir
		}
		if d.Type()&os.ModeSymlink != 0 {
			rel, _ := filepath.Rel(src, p)
			return fmt.Errorf("symlink rejected in skill package: %s", filepath.ToSlash(rel))
		}
		if !d.IsDir() && strings.EqualFold(name, SidecarFilename) {
			return nil
		}

		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		if rel == ".." || filepath.IsAbs(rel) || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return fmt.Errorf("path traversal rejected during copy: %s", rel)
		}

		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0755)
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("non-regular file rejected in skill package: %s", filepath.ToSlash(rel))
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		fileCount++
		if fileCount > maxSkillFiles {
			return fmt.Errorf("skill package exceeds max file count (%d)", maxSkillFiles)
		}
		totalBytes += info.Size()
		if totalBytes > maxSkillTotalBytes {
			return fmt.Errorf("skill package exceeds max total size (%d bytes)", maxSkillTotalBytes)
		}
		return copyFile(p, target)
	})
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(b)
}

func backupSkillDir(targetDir, slug string) (string, error) {
	backupsRoot, err := skillBackupsDir()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(backupsRoot, 0755); err != nil {
		return "", err
	}
	safeSlug := toSlug(slug)
	ts := time.Now().UTC().Format("20060102-150405.000000000")
	backupPath := filepath.Join(backupsRoot, fmt.Sprintf("%s-%s", safeSlug, ts))
	if err := copyDir(targetDir, backupPath); err != nil {
		_ = os.RemoveAll(backupPath)
		return "", fmt.Errorf("failed to backup skill %q: %w", slug, err)
	}
	// Best-effort copy of existing sidecar into backup so backups are complete snapshots.
	oldSidecar := filepath.Join(targetDir, SidecarFilename)
	if _, err := os.Lstat(oldSidecar); err == nil {
		_ = copyFile(oldSidecar, filepath.Join(backupPath, SidecarFilename))
	}
	pruneOldBackups(backupsRoot, safeSlug, maxBackupsPerSkill)
	return backupPath, nil
}

func pruneOldBackups(backupsRoot, safeSlug string, keep int) {
	if keep <= 0 {
		return
	}
	entries, err := os.ReadDir(backupsRoot)
	if err != nil {
		return
	}
	prefix := safeSlug + "-"
	var matches []string
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), prefix) {
			matches = append(matches, e.Name())
		}
	}
	if len(matches) <= keep {
		return
	}
	sort.Strings(matches)
	for _, name := range matches[:len(matches)-keep] {
		cand := filepath.Join(backupsRoot, name)
		if _, err := canonicalPathWithinRoot(backupsRoot, cand); err == nil {
			_ = os.RemoveAll(cand)
		}
	}
}

func renameWithRetry(src, dst string) error {
	var lastErr error
	for i := 0; i < 4; i++ {
		if err := os.Rename(src, dst); err == nil {
			return nil
		} else {
			lastErr = err
		}
		time.Sleep(time.Duration(40*(i+1)) * time.Millisecond)
	}
	return lastErr
}

// atomicReplaceDir replaces targetDir with stagedDir using same-parent renames
// (Windows-safe) and rolls back on failure. stagedDir must be a sibling of targetDir.
func atomicReplaceDir(stagedDir, targetDir string) error {
	if _, err := os.Lstat(targetDir); os.IsNotExist(err) {
		return renameWithRetry(stagedDir, targetDir)
	} else if err != nil {
		return err
	} else if sym, _ := isSymlink(targetDir); sym {
		return fmt.Errorf("refusing to overwrite symlink %q", targetDir)
	}

	parent := filepath.Dir(targetDir)
	oldTmp := filepath.Join(parent, ".unjess-old-"+randomHex(6))
	if err := renameWithRetry(targetDir, oldTmp); err != nil {
		return fmt.Errorf("failed moving existing skill aside: %w", err)
	}
	if err := renameWithRetry(stagedDir, targetDir); err != nil {
		// Roll back original directory.
		_ = renameWithRetry(oldTmp, targetDir)
		return fmt.Errorf("failed activating staged skill update: %w", err)
	}
	_ = os.RemoveAll(oldTmp)
	return nil
}

func makeSiblingStageDir(skillsRoot, slug string) (string, error) {
	if err := os.MkdirAll(skillsRoot, 0755); err != nil {
		return "", err
	}
	return os.MkdirTemp(skillsRoot, ".unjess-stage-"+toSlug(slug)+"-*")
}

// ---------------------------------------------------------------------------
// Remote Commit Checking & Staging
// ---------------------------------------------------------------------------

func fetchCommitFromAPIBase(ctx context.Context, apiBase string, spec GitHubSpec) (string, error) {
	ref := spec.Ref
	if ref == "" {
		ref = "HEAD"
	}
	if spec.SubPath != "" {
		q := url.Values{}
		q.Set("path", spec.SubPath)
		q.Set("sha", ref)
		q.Set("per_page", "1")
		endpoint := fmt.Sprintf("%s/repos/%s/%s/commits?%s", strings.TrimRight(apiBase, "/"), url.PathEscape(spec.Owner), url.PathEscape(spec.Repo), q.Encode())
		body, _, err := fetchBounded(ctx, endpoint, "application/vnd.github+json", 12*time.Second, 256*1024)
		if err != nil {
			return "", err
		}
		var commits []struct {
			SHA string `json:"sha"`
		}
		if err := json.Unmarshal(body, &commits); err != nil {
			return "", err
		}
		if len(commits) > 0 && isHexSHA(commits[0].SHA) {
			return commits[0].SHA, nil
		}
	}

	endpoint := fmt.Sprintf("%s/repos/%s/%s/commits/%s", strings.TrimRight(apiBase, "/"), url.PathEscape(spec.Owner), url.PathEscape(spec.Repo), url.PathEscape(ref))
	body, _, err := fetchBounded(ctx, endpoint, "application/vnd.github.sha", 12*time.Second, 4096)
	if err != nil {
		return "", err
	}
	sha := strings.TrimSpace(string(body))
	if !isHexSHA(sha) {
		return "", fmt.Errorf("unexpected commit SHA response %q", sha)
	}
	return sha, nil
}

func defaultFetchRemoteCommit(ctx context.Context, spec GitHubSpec) (string, error) {
	// Prefer GitHub API when authenticated or checking a specific monorepo subpath.
	if githubAuthToken() != "" || spec.SubPath != "" {
		if sha, err := fetchCommitFromAPIBase(ctx, "https://api.github.com", spec); err == nil {
			return sha, nil
		}
	}

	// Fallback to git ls-remote (no 60 req/hr anonymous API rate limit).
	ref := spec.Ref
	if ref == "" {
		ref = "HEAD"
	}
	out, err := runGitCommand(ctx, "ls-remote", "--", spec.GitCloneURL(), ref)
	if err == nil {
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		for _, line := range lines {
			fields := strings.Fields(line)
			if len(fields) >= 1 && isHexSHA(fields[0]) {
				return fields[0], nil
			}
		}
	}

	// Final fallback: unauthenticated GitHub REST API.
	return fetchCommitFromAPIBase(ctx, "https://api.github.com", spec)
}

func fetchBranchCommit(ctx context.Context, spec GitHubSpec) string {
	if sha, err := defaultFetchRemoteCommit(ctx, spec); err == nil {
		return sha
	}
	return ""
}

func defaultStageSkillFromGitHub(ctx context.Context, spec GitHubSpec, stageDir string) (newCommit, installMode string, err error) {
	// Strategy A: full shallow git clone (preserving scripts/, reference/, data/, agents/).
	tempCloneDir, errClone := os.MkdirTemp("", "unjess-skill-clone-*")
	if errClone == nil {
		defer os.RemoveAll(tempCloneDir)
		args := []string{"clone", "--depth", "1"}
		if spec.Ref != "" {
			args = append(args, "--branch", spec.Ref)
		}
		args = append(args, "--", spec.GitCloneURL(), tempCloneDir)
		if _, cloneErr := runGitCommand(ctx, args...); cloneErr == nil {
			var srcDir string
			if spec.SubPath != "" {
				candDir := filepath.Join(tempCloneDir, filepath.FromSlash(spec.SubPath))
				if _, cErr := canonicalPathWithinRoot(tempCloneDir, candDir); cErr == nil {
					if fi, errS := os.Lstat(filepath.Join(candDir, "SKILL.md")); errS == nil && !fi.IsDir() && fi.Mode()&os.ModeSymlink == 0 {
						srcDir = candDir
					}
				}
			} else if fi, errS := os.Lstat(filepath.Join(tempCloneDir, "SKILL.md")); errS == nil && !fi.IsDir() && fi.Mode()&os.ModeSymlink == 0 {
				srcDir = tempCloneDir
			}
			if srcDir != "" {
				if errCopy := copyDir(srcDir, stageDir); errCopy != nil {
					return "", "", errCopy
				}
				return gitRevParseHEAD(ctx, tempCloneDir), "git", nil
			}
		}
	}

	// Strategy B: raw fetch when a specific subPath is provided.
	candBranches := []string{"HEAD", "main", "master"}
	if spec.Ref != "" {
		candBranches = []string{spec.Ref}
	}
	if spec.SubPath != "" {
		for _, br := range candBranches {
			rawURL := fmt.Sprintf("https://raw.githubusercontent.com/%s/%s/%s/%s/SKILL.md", spec.Owner, spec.Repo, br, spec.SubPath)
			rawBytes, _, err := fetchBounded(ctx, rawURL, "", 12*time.Second, maxFetchFileBytes)
			if err == nil && strings.TrimSpace(string(rawBytes)) != "" {
				if err := os.WriteFile(filepath.Join(stageDir, "SKILL.md"), rawBytes, 0644); err != nil {
					return "", "", err
				}
				specCopy := spec
				if specCopy.Ref == "" {
					specCopy.Ref = br
				}
				return fetchBranchCommit(ctx, specCopy), "raw", nil
			}
		}
	}

	// Strategy D: raw root SKILL.md fallback.
	if spec.SubPath == "" {
		for _, br := range candBranches {
			rawURL := fmt.Sprintf("https://raw.githubusercontent.com/%s/%s/%s/SKILL.md", spec.Owner, spec.Repo, br)
			rawBytes, _, err := fetchBounded(ctx, rawURL, "", 10*time.Second, maxFetchFileBytes)
			if err == nil && strings.TrimSpace(string(rawBytes)) != "" {
				if err := os.WriteFile(filepath.Join(stageDir, "SKILL.md"), rawBytes, 0644); err != nil {
					return "", "", err
				}
				specCopy := spec
				if specCopy.Ref == "" {
					specCopy.Ref = br
				}
				return fetchBranchCommit(ctx, specCopy), "raw", nil
			}
		}
	}

	return "", "", fmt.Errorf("failed to fetch SKILL.md from %s", spec.CanonicalURL())
}

// ---------------------------------------------------------------------------
// InstallFromGitHub
// ---------------------------------------------------------------------------

// InstallFromGitHub inspects and installs one or more skills from a GitHub URL
// into ~/.unjess/skills with strict validation, symlink rejection, sidecar metadata,
// backup, and atomic replacement.
func InstallFromGitHub(repoURL string) (map[string]any, error) {
	return InstallFromGitHubWithContext(context.Background(), repoURL)
}

// InstallFromGitHubWithContext is the context-aware variant of InstallFromGitHub.
func InstallFromGitHubWithContext(ctx context.Context, repoURL string) (map[string]any, error) {
	spec, err := ParseGitHubURL(repoURL)
	if err != nil {
		return nil, err
	}

	userSkillsDir, err := globalSkillsDir()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(userSkillsDir, 0755); err != nil {
		return nil, err
	}

	installStaged := func(rawName string, populate func(stageDir string) (commit, installMode string, err error)) (map[string]any, error) {
		slug := toSlug(rawName)
		destDir := filepath.Join(userSkillsDir, slug)
		if _, err := canonicalPathWithinRoot(userSkillsDir, destDir); err != nil {
			return nil, err
		}

		stageDir, err := makeSiblingStageDir(userSkillsDir, slug)
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(stageDir)

		commit, mode, err := populate(stageDir)
		if err != nil {
			return nil, err
		}

		contentHash, manifest, err := ComputeDirHash(stageDir)
		if err != nil {
			return nil, err
		}

		now := time.Now().UTC().Format(time.RFC3339)
		installedAt := now
		if existingSC, rErr := ReadSidecar(destDir); rErr == nil && existingSC.InstalledAt != "" {
			installedAt = existingSC.InstalledAt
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
			InstallMode:   mode,
			Commit:        commit,
			InstalledAt:   installedAt,
			UpdatedAt:     now,
			ContentHash:   contentHash,
			FilesManifest: manifest,
		}
		if err := WriteSidecar(stageDir, sc); err != nil {
			return nil, err
		}

		backupPath := ""
		if _, err := os.Lstat(destDir); err == nil {
			bp, bErr := backupSkillDir(destDir, slug)
			if bErr != nil {
				return nil, bErr
			}
			backupPath = bp
		}

		if err := atomicReplaceDir(stageDir, destDir); err != nil {
			return nil, err
		}

		entry := map[string]any{
			"name":     slug,
			"path":     destDir,
			"repo_url": spec.CanonicalURL(),
			"subpath":  spec.SubPath,
			"ref":      spec.Ref,
			"commit":   commit,
		}
		if backupPath != "" {
			entry["backup_path"] = backupPath
		}
		return entry, nil
	}

	var results []map[string]any
	foundSkills := false

	// Strategy A: Full-Directory Multi-File Package Clone (preserving scripts/, reference/, data/, agents/).
	tempCloneDir, errClone := os.MkdirTemp("", "unjess-skill-clone-*")
	if errClone == nil {
		defer os.RemoveAll(tempCloneDir)
		args := []string{"clone", "--depth", "1"}
		if spec.Ref != "" {
			args = append(args, "--branch", spec.Ref)
		}
		args = append(args, "--", spec.GitCloneURL(), tempCloneDir)
		if _, cloneErr := runGitCommand(ctx, args...); cloneErr == nil {
			cloneCommit := gitRevParseHEAD(ctx, tempCloneDir)
			type foundEntry struct {
				srcDir  string
				subPath string
			}
			skillSources := make(map[string]foundEntry)
			if spec.SubPath != "" {
				candDir := filepath.Join(tempCloneDir, filepath.FromSlash(spec.SubPath))
				if _, cErr := canonicalPathWithinRoot(tempCloneDir, candDir); cErr == nil {
					if fi, errS := os.Lstat(filepath.Join(candDir, "SKILL.md")); errS == nil && !fi.IsDir() && fi.Mode()&os.ModeSymlink == 0 {
						slug := toSlug(filepath.Base(candDir))
						skillSources[slug] = foundEntry{srcDir: candDir, subPath: spec.SubPath}
					}
				}
			} else if fi, errS := os.Lstat(filepath.Join(tempCloneDir, "SKILL.md")); errS == nil && !fi.IsDir() && fi.Mode()&os.ModeSymlink == 0 {
				skillSources[toSlug(spec.Repo)] = foundEntry{srcDir: tempCloneDir, subPath: ""}
			} else {
				_ = filepath.WalkDir(tempCloneDir, func(p string, d fs.DirEntry, err error) error {
					if err != nil {
						return nil
					}
					if d.IsDir() && strings.EqualFold(d.Name(), ".git") {
						return filepath.SkipDir
					}
					if d.Type()&os.ModeSymlink != 0 {
						if d.IsDir() {
							return filepath.SkipDir
						}
						return nil
					}
					if !d.IsDir() && strings.EqualFold(d.Name(), "SKILL.md") {
						dir := filepath.Dir(p)
						if dir != tempCloneDir {
							relSub, rErr := filepath.Rel(tempCloneDir, dir)
							if rErr != nil {
								return nil
							}
							slug := toSlug(filepath.Base(dir))
							if _, exists := skillSources[slug]; !exists {
								skillSources[slug] = foundEntry{srcDir: dir, subPath: filepath.ToSlash(relSub)}
							}
						}
					}
					return nil
				})
			}

			if len(skillSources) > 0 {
				keys := make([]string, 0, len(skillSources))
				for k := range skillSources {
					keys = append(keys, k)
				}
				sort.Strings(keys)

				savedSub := spec.SubPath
				for _, slug := range keys {
					fe := skillSources[slug]
					spec.SubPath = fe.subPath
					entry, errInst := installStaged(slug, func(stageDir string) (string, string, error) {
						if errCopy := copyDir(fe.srcDir, stageDir); errCopy != nil {
							return "", "", errCopy
						}
						return cloneCommit, "git", nil
					})
					if errInst != nil {
						spec.SubPath = savedSub
						return nil, errInst
					}
					results = append(results, entry)
					foundSkills = true
				}
				spec.SubPath = savedSub
			}
		}
	}

	// Strategy B: Fast-path when a specific subPath is provided (ONLY when Strategy A found nothing).
	if !foundSkills && spec.SubPath != "" {
		candBranches := []string{"HEAD", "main", "master"}
		if spec.Ref != "" {
			candBranches = append([]string{spec.Ref}, candBranches...)
		}
		for _, br := range candBranches {
			rawSkillURL := fmt.Sprintf("https://raw.githubusercontent.com/%s/%s/%s/%s/SKILL.md", spec.Owner, spec.Repo, br, spec.SubPath)
			rawBytes, _, err := fetchBounded(ctx, rawSkillURL, "", 10*time.Second, maxFetchFileBytes)
			if err == nil && strings.TrimSpace(string(rawBytes)) != "" {
				subParts := strings.Split(spec.SubPath, "/")
				skillSlug := toSlug(subParts[len(subParts)-1])
				commitSpec := spec
				if commitSpec.Ref == "" {
					commitSpec.Ref = br
				}
				entry, errInst := installStaged(skillSlug, func(stageDir string) (string, string, error) {
					if err := os.WriteFile(filepath.Join(stageDir, "SKILL.md"), rawBytes, 0644); err != nil {
						return "", "", err
					}
					return fetchBranchCommit(ctx, commitSpec), "raw", nil
				})
				if errInst != nil {
					return nil, errInst
				}
				results = append(results, entry)
				foundSkills = true
				break
			}
		}
	}

	// Strategy C: Try GitHub Tree API.
	if !foundSkills {
		treeRef := "HEAD"
		if spec.Ref != "" {
			treeRef = spec.Ref
		}
		treeURL := fmt.Sprintf("https://api.github.com/repos/%s/%s/git/trees/%s?recursive=1", url.PathEscape(spec.Owner), url.PathEscape(spec.Repo), url.PathEscape(treeRef))
		if treeData, _, err := fetchBounded(ctx, treeURL, "application/vnd.github+json", 10*time.Second, maxFetchTreeBytes); err == nil {
			var treeResp struct {
				SHA  string `json:"sha"`
				Tree []struct {
					Path string `json:"path"`
					Type string `json:"type"`
				} `json:"tree"`
			}
			if err := json.Unmarshal(treeData, &treeResp); err == nil {
				type candidateSkill struct {
					normPath  string
					subPath   string
					skillSlug string
					isPrimary bool
				}
				var candidates []candidateSkill
				repoBase := strings.TrimSuffix(strings.ToLower(spec.Repo), "-skill")
				hasPrimary := false

				for _, item := range treeResp.Tree {
					if item.Type != "" && item.Type != "blob" {
						continue
					}
					normPath := filepath.ToSlash(item.Path)
					cleanItem, cErr := ValidateSubPath(normPath)
					if cErr != nil {
						continue
					}
					if spec.SubPath != "" && !strings.HasPrefix(strings.ToLower(cleanItem), strings.ToLower(spec.SubPath)+"/") && !strings.EqualFold(cleanItem, spec.SubPath+"/SKILL.md") {
						continue
					}
					if strings.HasSuffix(strings.ToLower(cleanItem), "skill.md") {
						pParts := strings.Split(cleanItem, "/")
						rawSkillName := spec.Repo
						itemSub := ""
						if len(pParts) >= 2 && strings.EqualFold(pParts[len(pParts)-1], "skill.md") {
							parentDir := pParts[len(pParts)-2]
							itemSub = strings.Join(pParts[:len(pParts)-1], "/")
							if parentDir != "." && parentDir != "skills" && parentDir != ".claude" && parentDir != ".cursor" {
								rawSkillName = parentDir
							}
						}
						slug := toSlug(rawSkillName)
						primary := strings.EqualFold(cleanItem, "SKILL.md") ||
							strings.EqualFold(slug, toSlug(spec.Repo)) ||
							strings.EqualFold(slug, toSlug(repoBase))
						if primary {
							hasPrimary = true
						}
						candidates = append(candidates, candidateSkill{
							normPath:  cleanItem,
							subPath:   itemSub,
							skillSlug: slug,
							isPrimary: primary,
						})
					}
				}

				seenSlugs := make(map[string]bool)
				savedSub := spec.SubPath
				for _, cand := range candidates {
					if spec.SubPath == "" && hasPrimary && !cand.isPrimary {
						continue
					}
					if seenSlugs[cand.skillSlug] {
						continue
					}
					rawBytes, _, err := fetchBounded(ctx, fmt.Sprintf("https://raw.githubusercontent.com/%s/%s/%s/%s", spec.Owner, spec.Repo, treeRef, cand.normPath), "", 10*time.Second, maxFetchFileBytes)
					if err != nil || len(strings.TrimSpace(string(rawBytes))) == 0 {
						continue
					}
					seenSlugs[cand.skillSlug] = true
					spec.SubPath = cand.subPath
					entry, errInst := installStaged(cand.skillSlug, func(stageDir string) (string, string, error) {
						if err := os.WriteFile(filepath.Join(stageDir, "SKILL.md"), rawBytes, 0644); err != nil {
							return "", "", err
						}
						return fetchBranchCommit(ctx, spec), "api", nil
					})
					if errInst != nil {
						spec.SubPath = savedSub
						return nil, errInst
					}
					results = append(results, entry)
					foundSkills = true
				}
				spec.SubPath = savedSub
			}
		}
	}

	// Strategy D: fallback checking main and master for root SKILL.md.
	branches := []string{"main", "master"}
	if spec.Ref != "" {
		branches = append([]string{spec.Ref}, branches...)
	}
	if !foundSkills && spec.SubPath == "" {
		for _, br := range branches {
			rawBytes, _, err := fetchBounded(ctx, fmt.Sprintf("https://raw.githubusercontent.com/%s/%s/%s/SKILL.md", spec.Owner, spec.Repo, br), "", 8*time.Second, maxFetchFileBytes)
			if err == nil && strings.TrimSpace(string(rawBytes)) != "" {
				commitSpec := spec
				if commitSpec.Ref == "" {
					commitSpec.Ref = br
				}
				entry, errInst := installStaged(spec.Repo, func(stageDir string) (string, string, error) {
					if err := os.WriteFile(filepath.Join(stageDir, "SKILL.md"), rawBytes, 0644); err != nil {
						return "", "", err
					}
					return fetchBranchCommit(ctx, commitSpec), "raw", nil
				})
				if errInst != nil {
					return nil, errInst
				}
				results = append(results, entry)
				foundSkills = true
				break
			}
		}
	}

	// Strategy E: fallback checking README.md or authenticated gh CLI (private repos).
	if !foundSkills {
		var readmeText string
		usedBranch := spec.Ref
		usedGH := false
		var ghCommit string

		for _, br := range branches {
			rawBytes, _, err := fetchBounded(ctx, fmt.Sprintf("https://raw.githubusercontent.com/%s/%s/%s/README.md", spec.Owner, spec.Repo, br), "", 8*time.Second, maxFetchFileBytes)
			if err == nil && strings.TrimSpace(string(rawBytes)) != "" {
				readmeText = string(rawBytes)
				if usedBranch == "" {
					usedBranch = br
				}
				break
			}
		}

		var tmpGHClone string
		if strings.TrimSpace(readmeText) == "" {
			if ghBin, lookErr := exec.LookPath("gh"); lookErr == nil && ghBin != "" {
				if tmpDir, tmpErr := os.MkdirTemp("", "unjess-gh-skill-*"); tmpErr == nil {
					defer os.RemoveAll(tmpDir)
					cloneCmd := exec.CommandContext(ctx, ghBin, "repo", "clone", fmt.Sprintf("%s/%s", spec.Owner, spec.Repo), tmpDir, "--", "--depth", "1", "-c", "core.symlinks=false")
					cloneCmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
					if err := cloneCmd.Run(); err == nil {
						tmpGHClone = tmpDir
						usedGH = true
						ghCommit = gitRevParseHEAD(ctx, tmpDir)
						for _, docCand := range []string{"SKILL.md", "AGENTS.md", "README.md"} {
							if b, rErr := readFileBounded(filepath.Join(tmpDir, docCand), maxFetchFileBytes); rErr == nil && len(strings.TrimSpace(string(b))) > 0 {
								readmeText = string(b)
								break
							}
						}
					}
				}
			}
		}

		if strings.TrimSpace(readmeText) == "" && tmpGHClone == "" {
			return nil, fmt.Errorf("could not find SKILL.md or README.md in %s", spec.CanonicalURL())
		}

		entry, errInst := installStaged(spec.Repo, func(stageDir string) (string, string, error) {
			commit := ghCommit
			mode := "raw"
			if usedGH && tmpGHClone != "" {
				mode = "gh"
				if err := copyDir(tmpGHClone, stageDir); err != nil {
					return "", "", err
				}
			} else {
				commitSpec := spec
				if commitSpec.Ref == "" {
					commitSpec.Ref = usedBranch
				}
				commit = fetchBranchCommit(ctx, commitSpec)
			}

			existingSkillMD := filepath.Join(stageDir, "SKILL.md")
			if b, rErr := readFileBounded(existingSkillMD, maxFetchFileBytes); rErr != nil || !strings.HasPrefix(strings.TrimSpace(string(b)), "---") {
				firstLine := ""
				for _, l := range strings.Split(readmeText, "\n") {
					trimmed := strings.TrimSpace(l)
					if trimmed != "" && !strings.HasPrefix(trimmed, "#") {
						firstLine = truncateRunes(trimmed, 120)
						break
					}
				}
				if firstLine == "" {
					firstLine = fmt.Sprintf("GitHub skill from %s/%s", spec.Owner, spec.Repo)
				}
				slug := toSlug(spec.Repo)
				synthesized := fmt.Sprintf("---\nname: %s\ndescription: %s\ntriggers:\n  - %s\nrepo_url: %s\n---\n\n%s\n",
					strconv.Quote(slug),
					strconv.Quote(firstLine),
					strconv.Quote(slug),
					strconv.Quote(spec.CanonicalURL()),
					strings.TrimSpace(readmeText),
				)
				if err := os.WriteFile(existingSkillMD, []byte(synthesized), 0644); err != nil {
					return "", "", err
				}
			}
			return commit, mode, nil
		})
		if errInst != nil {
			return nil, errInst
		}
		results = append(results, entry)
	}

	installed := make([]string, 0, len(results))
	for _, r := range results {
		if n, ok := r["name"].(string); ok {
			installed = append(installed, n)
		}
	}

	var primarySkill map[string]any
	if len(results) > 0 {
		primarySkill = results[0]
	}

	return map[string]any{
		"status":    "ok",
		"success":   true,
		"installed": installed,
		"skill":     primarySkill,
		"skills":    results,
	}, nil
}

// ---------------------------------------------------------------------------
// Update Checking & Atomic Updating
// ---------------------------------------------------------------------------

// CheckUpdates checks installed global skills (or a single skill matching slugFilter)
// for remote GitHub updates using bounded concurrency and timeouts.
func CheckUpdates(ctx context.Context, slugFilter string) ([]SkillUpdateStatus, error) {
	return CheckUpdatesInWorkspace(ctx, slugFilter, "")
}

// CheckUpdatesInWorkspace checks global and workspace skills for remote updates.
func CheckUpdatesInWorkspace(ctx context.Context, slugFilter, workspace string) ([]SkillUpdateStatus, error) {
	all := DiscoverSkills(workspace)
	filterTrim := strings.TrimSpace(slugFilter)
	filterLower := strings.ToLower(filterTrim)
	filterSlug := toSlug(filterTrim)

	var targets []SkillInfo
	for _, s := range all {
		if filterTrim != "" {
			dirBase := strings.ToLower(filepath.Base(s.Path))
			if strings.ToLower(s.Name) != filterLower && strings.ToLower(s.Slug) != filterSlug && dirBase != filterLower && dirBase != filterSlug {
				continue
			}
		}
		targets = append(targets, s)
	}

	statuses := make([]SkillUpdateStatus, len(targets))
	sem := make(chan struct{}, maxCheckWorkers)
	var wg sync.WaitGroup

	for i, s := range targets {
		i, s := i, s
		st := SkillUpdateStatus{
			Name:          s.Name,
			Slug:          s.Slug,
			Scope:         s.Scope,
			Path:          s.Path,
			RepoURL:       s.RepoURL,
			Ref:           s.Ref,
			SubPath:       s.SubPath,
			CurrentCommit: s.Commit,
			CurrentHash:   s.ContentHash,
			LocalModified: s.LocalModified,
			Updatable:     s.Updatable,
		}
		if st.Slug == "" {
			st.Slug = toSlug(s.Name)
		}

		sc, fromDisk := resolveSkillSidecar(&s)
		if sc == nil || sc.SourceType != "github" {
			st.Untracked = true
			st.Updatable = false
			statuses[i] = st
			continue
		}
		spec, err := ParseGitHubURL(sc.RepoURL)
		if err != nil {
			st.Untracked = true
			st.Updatable = false
			st.Error = err.Error()
			statuses[i] = st
			continue
		}
		if sc.SubPath != "" {
			if cleanSub, sErr := ValidateSubPath(sc.SubPath); sErr == nil {
				spec.SubPath = cleanSub
			}
		}
		if sc.Ref != "" {
			if rErr := ValidateGitRef(sc.Ref); rErr == nil {
				spec.Ref = sc.Ref
			}
		}
		st.RepoURL = spec.CanonicalURL()
		st.Ref = spec.Ref
		st.SubPath = spec.SubPath
		st.CurrentCommit = sc.Commit
		st.CurrentHash = sc.ContentHash
		st.Updatable = true
		if fromDisk && (sc.ContentHash != "" || len(sc.FilesManifest) > 0) {
			if curHash, curManifest, hErr := ComputeDirHash(s.Path); hErr == nil {
				if len(sc.FilesManifest) > 0 {
					st.LocalModified = diffManifests(sc.FilesManifest, curManifest).hasChanges()
				} else {
					st.LocalModified = normalizeHash(curHash) != normalizeHash(sc.ContentHash)
				}
			}
		}

		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				st.Error = ctx.Err().Error()
				statuses[i] = st
				return
			}

			cCtx, cancel := context.WithTimeout(ctx, perSkillTimeout)
			defer cancel()

			remoteSHA, rErr := fetchRemoteCommit(cCtx, spec)
			if rErr != nil {
				st.Error = rErr.Error()
			} else {
				st.RemoteCommit = remoteSHA
				if st.CurrentCommit == "" || !strings.EqualFold(st.CurrentCommit, remoteSHA) {
					st.HasUpdate = true
				}
			}
			statuses[i] = st
		}()
	}

	wg.Wait()
	sort.Slice(statuses, func(i, j int) bool {
		if statuses[i].Slug != statuses[j].Slug {
			return statuses[i].Slug < statuses[j].Slug
		}
		return statuses[i].Scope < statuses[j].Scope
	})
	return statuses, ctx.Err()
}

// UpdateSkill safely updates a single installed GitHub-tracked skill.
// Returns *LocalModificationError (wrapping ErrLocalModifications) when local
// modifications exist and force is false.
func UpdateSkill(ctx context.Context, slug string, force bool) (*SkillUpdateResult, error) {
	return UpdateSkillInWorkspace(ctx, slug, force, "")
}

// UpdateSkillInWorkspace safely updates a single global or workspace skill.
func UpdateSkillInWorkspace(ctx context.Context, slug string, force bool, workspace string) (*SkillUpdateResult, error) {
	skill, rootDir, err := findSkillAndRoot(slug, workspace)
	if err != nil {
		return nil, err
	}
	if _, err := canonicalPathWithinRoot(rootDir, skill.Path); err != nil {
		return nil, err
	}
	linfo, err := os.Lstat(skill.Path)
	if err != nil {
		return nil, err
	}
	if linfo.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("refusing to update symlinked skill %q", skill.Path)
	}
	if !linfo.IsDir() {
		return nil, fmt.Errorf("skill %q is not a directory skill and cannot be auto-updated", skill.Name)
	}

	sc, fromDisk := resolveSkillSidecar(skill)
	if sc == nil || sc.SourceType != "github" {
		return nil, fmt.Errorf("skill %q is not tracked to a GitHub repository; link a repo first", skill.Name)
	}
	spec, err := ParseGitHubURL(sc.RepoURL)
	if err != nil {
		return nil, fmt.Errorf("invalid tracked repository URL for %q: %w", skill.Name, err)
	}
	if sc.SubPath != "" {
		cleanSub, err := ValidateSubPath(sc.SubPath)
		if err != nil {
			return nil, fmt.Errorf("invalid tracked subpath for %q: %w", skill.Name, err)
		}
		spec.SubPath = cleanSub
	}
	if sc.Ref != "" {
		if err := ValidateGitRef(sc.Ref); err != nil {
			return nil, fmt.Errorf("invalid tracked ref for %q: %w", skill.Name, err)
		}
		spec.Ref = sc.Ref
	}

	curHash, curManifest, err := ComputeDirHash(skill.Path)
	if err != nil {
		return nil, fmt.Errorf("failed hashing local skill %q: %w", skill.Name, err)
	}

	localModified := false
	var localDiff SkillDiffSummary
	if fromDisk && (sc.ContentHash != "" || len(sc.FilesManifest) > 0) {
		if len(sc.FilesManifest) > 0 {
			localDiff = diffManifests(sc.FilesManifest, curManifest)
			localModified = localDiff.hasChanges()
		} else {
			localModified = normalizeHash(curHash) != normalizeHash(sc.ContentHash)
			if localModified {
				localDiff = SkillDiffSummary{ModifiedFiles: []string{"(content hash mismatch)"}}
			}
		}
	}

	resolvedSlug := skill.Slug
	if resolvedSlug == "" {
		resolvedSlug = toSlug(skill.Name)
	}

	if localModified && !force {
		return nil, &LocalModificationError{
			Slug:          resolvedSlug,
			ModifiedFiles: localDiff.ModifiedFiles,
			AddedFiles:    localDiff.AddedFiles,
			RemovedFiles:  localDiff.RemovedFiles,
			Summary:       localDiff.summaryString(),
		}
	}

	cCtx, cancel := context.WithTimeout(ctx, 2*perSkillTimeout)
	defer cancel()

	// Check if already at latest commit before downloading.
	if !force && !localModified && sc.Commit != "" {
		if remoteSHA, rErr := fetchRemoteCommit(cCtx, spec); rErr == nil && strings.EqualFold(remoteSHA, sc.Commit) {
			return &SkillUpdateResult{
				Name:           skill.Name,
				Slug:           resolvedSlug,
				Scope:          skill.Scope,
				Path:           skill.Path,
				Status:         "up_to_date",
				PreviousCommit: sc.Commit,
				NewCommit:      remoteSHA,
				Skill:          skill,
			}, nil
		}
	}

	stageDir, err := makeSiblingStageDir(rootDir, resolvedSlug)
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(stageDir)

	newCommit, installMode, err := stageSkillFromGitHub(cCtx, spec, stageDir)
	if err != nil {
		return nil, err
	}

	newHash, newManifest, err := ComputeDirHash(stageDir)
	if err != nil {
		return nil, fmt.Errorf("failed hashing staged update for %q: %w", skill.Name, err)
	}
	diff := diffManifests(curManifest, newManifest)

	now := time.Now().UTC().Format(time.RFC3339)
	installedAt := now
	if sc.InstalledAt != "" {
		installedAt = sc.InstalledAt
	}
	newSC := &SkillSidecar{
		SchemaVersion: sidecarSchemaVersion,
		SourceType:    "github",
		RepoURL:       spec.CanonicalURL(),
		Owner:         spec.Owner,
		Repo:          spec.Repo,
		SubPath:       spec.SubPath,
		Ref:           spec.Ref,
		Branch:        spec.Ref,
		InstallMode:   installMode,
		Commit:        newCommit,
		InstalledAt:   installedAt,
		UpdatedAt:     now,
		LastCheckedAt: now,
		ContentHash:   newHash,
		FilesManifest: newManifest,
	}
	if err := WriteSidecar(stageDir, newSC); err != nil {
		return nil, err
	}

	backupPath, err := backupSkillDir(skill.Path, resolvedSlug)
	if err != nil {
		return nil, err
	}

	if err := atomicReplaceDir(stageDir, skill.Path); err != nil {
		return nil, err
	}

	var updatedSkill *SkillInfo
	if _, statErr := os.Stat(filepath.Join(skill.Path, "SKILL.md")); statErr == nil {
		updatedSkill = loadSkillMDSkill(skill.Path, filepath.Join(skill.Path, "SKILL.md"))
	} else if _, statErr := os.Stat(filepath.Join(skill.Path, "skill.json")); statErr == nil {
		updatedSkill = loadDirJSONSkill(skill.Path, filepath.Join(skill.Path, "skill.json"))
	}
	if updatedSkill != nil {
		updatedSkill.Scope = skill.Scope
		enrichSkillWithSidecar(updatedSkill)
	}

	return &SkillUpdateResult{
		Name:           skill.Name,
		Slug:           resolvedSlug,
		Scope:          skill.Scope,
		Path:           skill.Path,
		Status:         "updated",
		PreviousCommit: sc.Commit,
		NewCommit:      newCommit,
		BackupPath:     backupPath,
		LocalModified:  localModified,
		Diff:           &diff,
		Skill:          updatedSkill,
	}, nil
}

// UpdateAll updates all GitHub-tracked global skills and returns per-skill results.
func UpdateAll(ctx context.Context, force bool) ([]SkillUpdateResult, error) {
	return UpdateAllInWorkspace(ctx, force, "")
}

// UpdateAllInWorkspace updates all GitHub-tracked global and workspace skills.
func UpdateAllInWorkspace(ctx context.Context, force bool, workspace string) ([]SkillUpdateResult, error) {
	all := DiscoverSkills(workspace)
	sort.Slice(all, func(i, j int) bool {
		if all[i].Slug != all[j].Slug {
			return all[i].Slug < all[j].Slug
		}
		return all[i].Scope < all[j].Scope
	})

	results := make([]SkillUpdateResult, 0, len(all))
	for _, s := range all {
		if err := ctx.Err(); err != nil {
			return results, err
		}
		slug := s.Slug
		if slug == "" {
			slug = toSlug(s.Name)
		}
		if !s.Updatable {
			results = append(results, SkillUpdateResult{
				Name:   s.Name,
				Slug:   slug,
				Scope:  s.Scope,
				Path:   s.Path,
				Status: "skipped",
			})
			continue
		}

		res, err := UpdateSkillInWorkspace(ctx, slug, force, workspace)
		if err != nil {
			var lme *LocalModificationError
			if errors.As(err, &lme) || errors.Is(err, ErrLocalModifications) {
				results = append(results, SkillUpdateResult{
					Name:          s.Name,
					Slug:          slug,
					Scope:         s.Scope,
					Path:          s.Path,
					Status:        "conflict",
					LocalModified: true,
					Error:         err.Error(),
				})
				continue
			}
			results = append(results, SkillUpdateResult{
				Name:   s.Name,
				Slug:   slug,
				Scope:  s.Scope,
				Path:   s.Path,
				Status: "error",
				Error:  err.Error(),
			})
			continue
		}
		results = append(results, *res)
	}
	return results, nil
}
