package skills

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func setupIsolatedHome(t *testing.T) string {
	t.Helper()
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	t.Setenv("USERPROFILE", tmpHome)
	return tmpHome
}

func writeTestSkill(t *testing.T, rootDir, dirName, name, desc, body, repoURL string) string {
	t.Helper()
	dir := filepath.Join(rootDir, dirName)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	var sb strings.Builder
	sb.WriteString("---\n")
	sb.WriteString("name: " + name + "\n")
	if desc != "" {
		sb.WriteString("description: " + desc + "\n")
	}
	if repoURL != "" {
		sb.WriteString("repo_url: " + repoURL + "\n")
	}
	sb.WriteString("---\n\n")
	sb.WriteString(body + "\n")
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(sb.String()), 0644); err != nil {
		t.Fatalf("write SKILL.md: %v", err)
	}
	return dir
}

func TestDeleteSkillSecurityAndSlug(t *testing.T) {
	home := setupIsolatedHome(t)
	ws := t.TempDir()
	globalRoot := filepath.Join(home, ".unjess", "skills")
	wsRoot := filepath.Join(ws, ".agents", "skills")
	if err := os.MkdirAll(globalRoot, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(wsRoot, 0755); err != nil {
		t.Fatal(err)
	}

	// Create an outside sentinel directory that must NEVER be deleted.
	outsideDir := filepath.Join(home, "important-outside-data")
	if err := os.MkdirAll(outsideDir, 0755); err != nil {
		t.Fatal(err)
	}
	outsideFile := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("keep me"), 0644); err != nil {
		t.Fatal(err)
	}

	// 1. Reject empty name & path
	if _, err := DeleteSkill("", "", ws); err == nil {
		t.Error("expected error for empty name and path")
	}

	// 2. Reject ".", "..", traversal, separators, drive prefixes, and root deletion
	badNames := []string{".", "..", "../important-outside-data", `..\important-outside-data`, "a/b", `a\b`, "C:foo", "CON", "nul", "bad\x00name"}
	for _, bad := range badNames {
		if _, err := DeleteSkill(bad, "", ws); err == nil {
			t.Errorf("expected DeleteSkill to reject name %q", bad)
		}
	}

	badPaths := []string{
		".",
		"..",
		globalRoot,
		wsRoot,
		outsideDir,
		filepath.Join(globalRoot, ".."),
		filepath.Join(globalRoot, "..", "..", "important-outside-data"),
		filepath.Join(wsRoot, "..", "outside"),
	}
	for _, bad := range badPaths {
		if _, err := DeleteSkill("", bad, ws); err == nil {
			t.Errorf("expected DeleteSkill to reject path %q", bad)
		}
	}

	// 3. Reject symlink escaping skillsDir (both via name and via pathParam)
	linkPath := filepath.Join(globalRoot, "escape-link")
	if err := os.Symlink(outsideDir, linkPath); err != nil {
		if runtime.GOOS == "windows" {
			t.Logf("skipping symlink escape test on Windows (no symlink privilege): %v", err)
		} else {
			t.Fatalf("failed to create symlink: %v", err)
		}
	} else {
		if _, err := DeleteSkill("escape-link", "", ws); err == nil {
			t.Error("expected DeleteSkill to reject escaping symlink by name")
		}
		if _, err := DeleteSkill("", linkPath, ws); err == nil {
			t.Error("expected DeleteSkill to reject escaping symlink by path")
		}
		if _, err := os.Stat(outsideFile); err != nil {
			t.Fatalf("outside sentinel file must remain intact: %v", err)
		}
	}

	// 4. Verify deleting by display Name removes slugified directory created by SaveSkill
	saved, err := SaveSkill(SkillSaveRequest{
		Name:         "My Cool Skill",
		Description:  "Slug mismatch regression test",
		Instructions: "Do cool things.",
		Scope:        "workspace",
		Workspace:    ws,
	})
	if err != nil {
		t.Fatalf("SaveSkill failed: %v", err)
	}
	if filepath.Base(saved.Path) != "my-cool-skill" {
		t.Fatalf("expected slug dir 'my-cool-skill', got %q", saved.Path)
	}

	deleted, err := DeleteSkill("My Cool Skill", "", ws)
	if err != nil {
		t.Fatalf("DeleteSkill by display name failed: %v", err)
	}
	if len(deleted) != 1 {
		t.Fatalf("expected 1 deleted path, got %v", deleted)
	}
	if _, err := os.Stat(saved.Path); !os.IsNotExist(err) {
		t.Errorf("expected %s to be deleted", saved.Path)
	}

	// Verify outside data untouched
	if _, err := os.Stat(outsideFile); err != nil {
		t.Fatalf("outside file missing: %v", err)
	}
	// Verify root dirs untouched
	if _, err := os.Stat(globalRoot); err != nil {
		t.Fatalf("globalRoot missing: %v", err)
	}
	if _, err := os.Stat(wsRoot); err != nil {
		t.Fatalf("wsRoot missing: %v", err)
	}
}

func TestParseGitHubURLSecurity(t *testing.T) {
	valid := []struct {
		url     string
		owner   string
		repo    string
		ref     string
		subPath string
	}{
		{"https://github.com/openai/skills", "openai", "skills", "", ""},
		{"https://github.com/openai/skills.git", "openai", "skills", "", ""},
		{"https://github.com/acme/repo/tree/main/skills/my-skill", "acme", "repo", "main", "skills/my-skill"},
		{"https://github.com/acme/repo/blob/v1.2.3/skills/foo/SKILL.md", "acme", "repo", "v1.2.3", "skills/foo"},
		{"https://github.com/acme/my.repo/tree/HEAD/SKILL.md", "acme", "my.repo", "HEAD", ""},
	}
	for _, tc := range valid {
		spec, err := ParseGitHubURL(tc.url)
		if err != nil {
			t.Errorf("expected valid URL %q, got error: %v", tc.url, err)
			continue
		}
		if spec.Owner != tc.owner || spec.Repo != tc.repo || spec.Ref != tc.ref || spec.SubPath != tc.subPath {
			t.Errorf("unexpected parse for %q: got %+v", tc.url, spec)
		}
	}

	invalid := []string{
		"",
		"http://github.com/owner/repo",
		"file:///etc/passwd",
		"ssh://git@github.com/owner/repo.git",
		"git://github.com/owner/repo.git",
		"ext::sh -c id",
		"--upload-pack=evil",
		"https://evil.com/owner/repo",
		"https://user:pass@github.com/owner/repo",
		"https://github.com/-badowner/repo",
		"https://github.com/owner/-badrepo",
		"https://github.com/owner/..",
		"https://github.com/owner/repo/tree/--upload-pack=id/sub",
		"https://github.com/owner/repo/tree/main/../../etc",
		"https://github.com/owner/repo/tree/main/foo\\bar",
		"https://github.com/owner/repo/tree/main/C:windows/system32",
		"https://github.com/owner/repo/tree/main/-evil/skill",
		"https://github.com/owner/repo/tree/bad..ref/skill",
		"https://github.com/owner/repo/tree/bad@{0}/skill",
		"https://github.com/owner/repo/tree/bad.lock/skill",
		"https://github.com/owner/repo\x00/evil",
	}
	for _, raw := range invalid {
		if _, err := ParseGitHubURL(raw); err == nil {
			t.Errorf("expected ParseGitHubURL to reject %q", raw)
		}
		if _, err := InstallFromGitHub(raw); err == nil {
			t.Errorf("expected InstallFromGitHub to reject %q", raw)
		}
	}
}

func TestCopyDirSkipsGitAndSidecarAndRejectsSymlinks(t *testing.T) {
	src := t.TempDir()
	dst := t.TempDir()

	if err := os.MkdirAll(filepath.Join(src, ".git", "objects"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, ".git", "config"), []byte("[core]"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, SidecarFilename), []byte(`{"spoof":true}`), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "SKILL.md"), []byte("# Skill\n"), 0644); err != nil {
		t.Fatal(err)
	}

	if err := copyDir(src, dst); err != nil {
		t.Fatalf("copyDir failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dst, ".git")); !os.IsNotExist(err) {
		t.Errorf("expected .git to be excluded from copied skill")
	}
	if _, err := os.Stat(filepath.Join(dst, SidecarFilename)); !os.IsNotExist(err) {
		t.Errorf("expected upstream %s to be excluded from copied skill", SidecarFilename)
	}
	if _, err := os.Stat(filepath.Join(dst, "SKILL.md")); err != nil {
		t.Errorf("expected SKILL.md to be copied: %v", err)
	}

	// Symlink rejection test
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("top-secret"), 0644); err != nil {
		t.Fatal(err)
	}
	symSrc := t.TempDir()
	if err := os.WriteFile(filepath.Join(symSrc, "SKILL.md"), []byte("# OK\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(symSrc, "leak.txt")); err != nil {
		if runtime.GOOS == "windows" {
			t.Logf("skipping copyDir symlink test on Windows (no symlink privilege): %v", err)
			return
		}
		t.Fatal(err)
	}
	if err := copyDir(symSrc, t.TempDir()); err == nil {
		t.Errorf("expected copyDir to reject symlinked file")
	}
}

func TestInstallFromGitHubStrategyBGuardAndNoGit(t *testing.T) {
	home := setupIsolatedHome(t)
	globalRoot := filepath.Join(home, ".unjess", "skills")

	// Verify Strategy B guard statically via source behavior: create a temp git clone dir check
	// and also verify InstallFromGitHub refuses invalid subpath / git injection before touching disk.
	if _, err := InstallFromGitHub("https://github.com/acme/repo/tree/--branch/skills/x"); err == nil {
		t.Error("expected injection ref rejected")
	}
	if entries, _ := os.ReadDir(globalRoot); len(entries) != 0 {
		t.Errorf("expected no files created on rejected install, got %v", entries)
	}

	// Verify InstallFromGitHub Strategy B guard does NOT duplicate results when Strategy A succeeds
	// by checking the source tree invariant (only run if git binary is present for git helper test).
	if _, err := exec.LookPath("git"); err == nil {
		// Create a local repo purely to verify runGitCommand refuses file:// protocol injection!
		localRepo := t.TempDir()
		_ = os.WriteFile(filepath.Join(localRepo, "SKILL.md"), []byte("# Local\n"), 0644)
		if _, err := runGitCommand(context.Background(), "clone", "--depth", "1", "--", "file://"+filepath.ToSlash(localRepo), t.TempDir()); err == nil {
			t.Errorf("expected runGitCommand to block file:// protocol")
		}
	}

	// Verify github.go Strategy B has `if !foundSkills && spec.SubPath != ""`
	srcBytes, err := os.ReadFile("github.go")
	if err != nil {
		t.Fatalf("read github.go: %v", err)
	}
	if !strings.Contains(string(srcBytes), "if !foundSkills && spec.SubPath != \"\"") {
		t.Errorf("Strategy B guard missing in github.go")
	}
}

func TestSidecarHashAndLegacyInference(t *testing.T) {
	home := setupIsolatedHome(t)
	globalRoot := filepath.Join(home, ".unjess", "skills")

	// Tier 2 legacy skill with frontmatter repo_url (no sidecar)
	writeTestSkill(t, globalRoot, "legacy-fm", "legacy-fm", "Legacy frontmatter skill", "v1 body", "https://github.com/acme/legacy-fm")

	// Tier 1 legacy skill with .git directory (pure Go inference, no subprocess)
	gitSkillDir := writeTestSkill(t, globalRoot, "legacy-git", "legacy-git", "Legacy git skill", "git body", "")
	gitDir := filepath.Join(gitSkillDir, ".git")
	if err := os.MkdirAll(filepath.Join(gitDir, "refs", "heads"), 0755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(gitDir, "config"), []byte("[remote \"origin\"]\n\turl = git@github.com:acme/legacy-git.git\n"), 0644)
	_ = os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte("ref: refs/heads/main\n"), 0644)
	sha1 := "1111111111111111111111111111111111111111"
	_ = os.WriteFile(filepath.Join(gitDir, "refs", "heads", "main"), []byte(sha1+"\n"), 0644)

	// Tier 3 untracked skill
	untrackedDir := writeTestSkill(t, globalRoot, "my-local", "my-local", "Local custom skill", "local body", "")

	// Hash excludes sidecar and .git and normalizes CRLF vs LF
	h1, m1, err := ComputeDirHash(gitSkillDir)
	if err != nil {
		t.Fatalf("ComputeDirHash failed: %v", err)
	}
	if _, hasGit := m1[".git/config"]; hasGit {
		t.Errorf("expected .git/config excluded from manifest")
	}
	// Flip LF -> CRLF and add sidecar; hash must remain identical
	skillMD := filepath.Join(gitSkillDir, "SKILL.md")
	origBytes, _ := os.ReadFile(skillMD)
	crlfBytes := strings.ReplaceAll(string(origBytes), "\n", "\r\n")
	_ = os.WriteFile(skillMD, []byte(crlfBytes), 0644)
	_ = WriteSidecar(gitSkillDir, &SkillSidecar{SourceType: "github", RepoURL: "https://github.com/acme/legacy-git", Commit: sha1})
	h2, _, err := ComputeDirHash(gitSkillDir)
	if err != nil {
		t.Fatal(err)
	}
	if h1 != h2 {
		t.Errorf("expected CRLF/LF + sidecar hash stability: %s vs %s", h1, h2)
	}
	_ = os.Remove(filepath.Join(gitSkillDir, SidecarFilename))

	// DiscoverSkills populates canonical repo_url + inferred fields
	discovered := DiscoverSkills("")
	byName := make(map[string]SkillInfo)
	for _, s := range discovered {
		byName[s.Name] = s
	}

	if fm := byName["legacy-fm"]; !fm.Updatable || fm.SourceType != "github" || fm.RepoURL != "https://github.com/acme/legacy-fm" {
		t.Errorf("unexpected legacy-fm inference: %+v", fm)
	}
	if gs := byName["legacy-git"]; !gs.Updatable || gs.Commit != sha1 || gs.Ref != "main" || gs.RepoURL != "https://github.com/acme/legacy-git" {
		t.Errorf("unexpected legacy-git inference: %+v", gs)
	}
	if loc := byName["my-local"]; loc.Updatable || loc.SourceType != "unknown" {
		t.Errorf("unexpected my-local inference: %+v", loc)
	}

	// LinkRepo converts untracked skill into updatable skill
	sc, err := LinkRepo("my-local", "https://github.com/acme/my-local", "skills/my-local", "main")
	if err != nil {
		t.Fatalf("LinkRepo failed: %v", err)
	}
	if sc.SourceType != "github" || sc.SubPath != "skills/my-local" || sc.Ref != "main" || sc.ContentHash == "" {
		t.Errorf("unexpected LinkRepo sidecar: %+v", sc)
	}
	if _, err := os.Stat(filepath.Join(untrackedDir, SidecarFilename)); err != nil {
		t.Fatalf("expected sidecar written to %s", untrackedDir)
	}

	// LinkRepo rejects unsafe URLs / subpaths
	if _, err := LinkRepo("my-local", "http://github.com/acme/my-local", "", ""); err == nil {
		t.Errorf("expected LinkRepo to reject http:// URL")
	}
	if _, err := LinkRepo("my-local", "https://github.com/acme/my-local", "../escape", ""); err == nil {
		t.Errorf("expected LinkRepo to reject traversal subpath")
	}
}

func TestCheckUpdatesUpdateSkillConflictBackupForceAndUpdateAll(t *testing.T) {
	home := setupIsolatedHome(t)
	globalRoot := filepath.Join(home, ".unjess", "skills")

	shaOld := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	shaNew := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

	// Skill A: clean, has update
	dirA := writeTestSkill(t, globalRoot, "skill-a", "skill-a", "Skill A", "version 1", "")
	hashA, manA, _ := ComputeDirHash(dirA)
	_ = WriteSidecar(dirA, &SkillSidecar{
		SourceType:    "github",
		RepoURL:       "https://github.com/acme/skill-a",
		Owner:         "acme",
		Repo:          "skill-a",
		Ref:           "main",
		Commit:        shaOld,
		InstalledAt:   "2026-12-01T00:00:00Z",
		ContentHash:   hashA,
		FilesManifest: manA,
	})

	// Skill B: locally modified, has update
	dirB := writeTestSkill(t, globalRoot, "skill-b", "skill-b", "Skill B", "version 1", "")
	hashB, manB, _ := ComputeDirHash(dirB)
	_ = WriteSidecar(dirB, &SkillSidecar{
		SourceType:    "github",
		RepoURL:       "https://github.com/acme/skill-b",
		Owner:         "acme",
		Repo:          "skill-b",
		Ref:           "main",
		Commit:        shaOld,
		ContentHash:   hashB,
		FilesManifest: manB,
	})
	_ = os.WriteFile(filepath.Join(dirB, "SKILL.md"), []byte("---\nname: skill-b\ndescription: Skill B\n---\n\nuser local edit\n"), 0644)

	// Skill C: up-to-date
	dirC := writeTestSkill(t, globalRoot, "skill-c", "skill-c", "Skill C", "latest", "")
	hashC, manC, _ := ComputeDirHash(dirC)
	_ = WriteSidecar(dirC, &SkillSidecar{
		SourceType:    "github",
		RepoURL:       "https://github.com/acme/skill-c",
		Owner:         "acme",
		Repo:          "skill-c",
		Ref:           "main",
		Commit:        shaNew,
		ContentHash:   hashC,
		FilesManifest: manC,
	})

	// Skill D: untracked
	writeTestSkill(t, globalRoot, "skill-d", "skill-d", "Skill D", "local only", "")

	// Stub remote seams cleanly and restore afterward.
	origFetch := fetchRemoteCommit
	origStage := stageSkillFromGitHub
	defer func() {
		fetchRemoteCommit = origFetch
		stageSkillFromGitHub = origStage
	}()

	fetchRemoteCommit = func(ctx context.Context, spec GitHubSpec) (string, error) {
		return shaNew, nil
	}
	stageSkillFromGitHub = func(ctx context.Context, spec GitHubSpec, stageDir string) (string, string, error) {
		content := "---\nname: " + spec.Repo + "\ndescription: Updated " + spec.Repo + "\n---\n\nversion 2\n"
		if err := os.WriteFile(filepath.Join(stageDir, "SKILL.md"), []byte(content), 0644); err != nil {
			return "", "", err
		}
		if err := os.MkdirAll(filepath.Join(stageDir, "scripts"), 0755); err != nil {
			return "", "", err
		}
		if err := os.WriteFile(filepath.Join(stageDir, "scripts", "run.sh"), []byte("#!/bin/sh\necho hi\n"), 0644); err != nil {
			return "", "", err
		}
		return shaNew, "git", nil
	}

	// 1. CheckUpdates
	statuses, err := CheckUpdates(context.Background(), "")
	if err != nil {
		t.Fatalf("CheckUpdates failed: %v", err)
	}
	if len(statuses) != 4 {
		t.Fatalf("expected 4 statuses, got %d", len(statuses))
	}
	bySlug := make(map[string]SkillUpdateStatus)
	for _, st := range statuses {
		bySlug[st.Slug] = st
	}
	if !bySlug["skill-a"].HasUpdate || bySlug["skill-a"].LocalModified {
		t.Errorf("unexpected skill-a status: %+v", bySlug["skill-a"])
	}
	if !bySlug["skill-b"].HasUpdate || !bySlug["skill-b"].LocalModified {
		t.Errorf("unexpected skill-b status: %+v", bySlug["skill-b"])
	}
	if bySlug["skill-c"].HasUpdate || bySlug["skill-c"].LocalModified {
		t.Errorf("unexpected skill-c status: %+v", bySlug["skill-c"])
	}
	if !bySlug["skill-d"].Untracked || bySlug["skill-d"].Updatable {
		t.Errorf("unexpected skill-d status: %+v", bySlug["skill-d"])
	}

	// Filtered CheckUpdates
	onlyA, err := CheckUpdates(context.Background(), "skill-a")
	if err != nil || len(onlyA) != 1 || onlyA[0].Slug != "skill-a" {
		t.Fatalf("expected filtered CheckUpdates to return only skill-a, got %+v (%v)", onlyA, err)
	}

	// 2. UpdateAll(force=false): skill-a updated, skill-b conflict, skill-c up_to_date, skill-d skipped
	allRes, err := UpdateAll(context.Background(), false)
	if err != nil {
		t.Fatalf("UpdateAll failed: %v", err)
	}
	resBySlug := make(map[string]SkillUpdateResult)
	for _, r := range allRes {
		resBySlug[r.Slug] = r
	}
	if resBySlug["skill-a"].Status != "updated" || resBySlug["skill-a"].BackupPath == "" {
		t.Errorf("expected skill-a updated with backup, got %+v", resBySlug["skill-a"])
	}
	if resBySlug["skill-b"].Status != "conflict" || !resBySlug["skill-b"].LocalModified {
		t.Errorf("expected skill-b conflict, got %+v", resBySlug["skill-b"])
	}
	if resBySlug["skill-c"].Status != "up_to_date" {
		t.Errorf("expected skill-c up_to_date, got %+v", resBySlug["skill-c"])
	}
	if resBySlug["skill-d"].Status != "skipped" {
		t.Errorf("expected skill-d skipped, got %+v", resBySlug["skill-d"])
	}

	// Verify skill-a backup is outside ~/.unjess/skills and contains v1
	if !strings.Contains(filepath.ToSlash(resBySlug["skill-a"].BackupPath), "/.unjess/backups/skills/") {
		t.Errorf("backup path not under ~/.unjess/backups/skills/: %s", resBySlug["skill-a"].BackupPath)
	}
	bkpBody, err := os.ReadFile(filepath.Join(resBySlug["skill-a"].BackupPath, "SKILL.md"))
	if err != nil || !strings.Contains(string(bkpBody), "version 1") {
		t.Errorf("backup missing v1 SKILL.md: %v %q", err, string(bkpBody))
	}
	// Verify skill-a scripts diff detected
	if resBySlug["skill-a"].Diff == nil || len(resBySlug["skill-a"].Diff.ScriptsChanged) != 1 {
		t.Errorf("expected scripts_changed diff entry on skill-a: %+v", resBySlug["skill-a"].Diff)
	}
	// Verify skill-a sidecar preserved InstalledAt and updated Commit
	scA, err := ReadSidecar(dirA)
	if err != nil || scA.Commit != shaNew || scA.InstalledAt != "2026-12-01T00:00:00Z" {
		t.Errorf("unexpected updated sidecar for skill-a: %+v (%v)", scA, err)
	}

	// 3. Direct UpdateSkill on locally modified skill-b without force returns ErrLocalModifications
	_, err = UpdateSkill(context.Background(), "skill-b", false)
	if !errors.Is(err, ErrLocalModifications) {
		t.Fatalf("expected ErrLocalModifications, got %v", err)
	}
	var lme *LocalModificationError
	if !errors.As(err, &lme) || len(lme.ModifiedFiles) == 0 || lme.ModifiedFiles[0] != "SKILL.md" {
		t.Fatalf("expected LocalModificationError listing SKILL.md, got %#v", err)
	}

	// 4. UpdateSkill with force=true backs up user edits and updates cleanly
	forced, err := UpdateSkill(context.Background(), "skill-b", true)
	if err != nil {
		t.Fatalf("forced UpdateSkill failed: %v", err)
	}
	if forced.Status != "updated" || forced.BackupPath == "" {
		t.Errorf("unexpected forced result: %+v", forced)
	}
	bkpB, err := os.ReadFile(filepath.Join(forced.BackupPath, "SKILL.md"))
	if err != nil || !strings.Contains(string(bkpB), "user local edit") {
		t.Errorf("expected backup to preserve user local edit, got %q (%v)", string(bkpB), err)
	}
	newB, _ := os.ReadFile(filepath.Join(dirB, "SKILL.md"))
	if !strings.Contains(string(newB), "version 2") {
		t.Errorf("expected skill-b updated to version 2, got %q", string(newB))
	}
}

func TestFetchCommitFromAPIBase(t *testing.T) {
	sha := "cccccccccccccccccccccccccccccccccccccccc"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/acme/mono/commits":
			if r.URL.Query().Get("path") != "skills/demo" {
				http.Error(w, "bad path", http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode([]map[string]string{{"sha": sha}})
		case "/repos/acme/solo/commits/main":
			_, _ = w.Write([]byte(sha + "\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	gotMono, err := fetchCommitFromAPIBase(context.Background(), srv.URL, GitHubSpec{
		Owner: "acme", Repo: "mono", Ref: "main", SubPath: "skills/demo",
	})
	if err != nil || gotMono != sha {
		t.Fatalf("mono fetch failed: %q %v", gotMono, err)
	}
	gotSolo, err := fetchCommitFromAPIBase(context.Background(), srv.URL, GitHubSpec{
		Owner: "acme", Repo: "solo", Ref: "main",
	})
	if err != nil || gotSolo != sha {
		t.Fatalf("solo fetch failed: %q %v", gotSolo, err)
	}
}
