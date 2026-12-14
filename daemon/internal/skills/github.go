package skills

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// InstallFromGitHub inspects and installs a skill repo from GitHub into ~/.unjess/skills.
func InstallFromGitHub(repoURL string) (map[string]any, error) {
	rawURL := strings.TrimSpace(repoURL)
	if rawURL == "" {
		return nil, fmt.Errorf("url is required")
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	userSkillsDir := filepath.Join(home, ".unjess", "skills")
	if err := os.MkdirAll(userSkillsDir, 0755); err != nil {
		return nil, err
	}

	// Special fast-path for REA
	if strings.Contains(strings.ToLower(rawURL), "morluto/rea") {
		targetDir := filepath.Join(userSkillsDir, "reverse-engineer-anything")
		targetSkillMD := filepath.Join(targetDir, "SKILL.md")
		_ = os.MkdirAll(targetDir, 0755)

		var instr string
		builtinDir := findBuiltinSkillsDir()
		copied := false
		if builtinDir != "" {
			srcSkillMD := filepath.Join(builtinDir, "reverse-engineer-anything", "SKILL.md")
			if data, err := os.ReadFile(srcSkillMD); err == nil && len(data) > 0 {
				_ = os.WriteFile(targetSkillMD, data, 0644)
				instr = string(data)
				copied = true
			}
		}
		if !copied {
			_ = os.WriteFile(targetSkillMD, []byte(FallbackREASkillMD), 0644)
			instr = FallbackREASkillMD
		}

		return map[string]any{
			"status":    "ok",
			"success":   true,
			"installed": []string{"reverse-engineer-anything"},
			"skill": map[string]any{
				"name": "reverse-engineer-anything",
				"path": targetDir,
			},
			"skills": []map[string]any{
				{
					"name":         "reverse-engineer-anything",
					"description":  "Inspect and analyze compiled native, managed, Electron/JavaScript, packaged, firmware, and browser artifacts with REA (morluto/rea).",
					"triggers":     []string{"reverse engineer", "rea", "decompile", "binary analysis"},
					"path":         targetDir,
					"scope":        "preinstalled",
					"repo_url":     "https://github.com/morluto/rea",
					"instructions": instr,
				},
			},
		}, nil
	}

	// Parse owner/repo and optional /tree/<branch>/<subPath> or /blob/<branch>/<subPath>
	clean := rawURL
	clean = strings.TrimPrefix(clean, "https://")
	clean = strings.TrimPrefix(clean, "http://")
	clean = strings.TrimPrefix(clean, "github.com/")
	clean = strings.Trim(clean, "/")
	clean = strings.TrimSuffix(clean, ".git")

	parts := strings.Split(clean, "/")
	if len(parts) < 2 {
		return nil, fmt.Errorf("invalid GitHub repo format: %s", rawURL)
	}

	owner := parts[0]
	repo := parts[1]
	branchHint := ""
	subPath := ""
	if len(parts) >= 4 && (parts[2] == "tree" || parts[2] == "blob") {
		branchHint = parts[3]
		if len(parts) > 4 {
			subPath = strings.Join(parts[4:], "/")
			subPath = strings.TrimSuffix(subPath, "/SKILL.md")
			subPath = strings.TrimSuffix(subPath, "/skill.md")
			subPath = strings.Trim(subPath, "/")
		}
	}

	fetchText := func(url string, timeout time.Duration) (string, error) {
		client := &http.Client{Timeout: timeout}
		req, err := http.NewRequest("GET", url, nil)
		if err != nil {
			return "", err
		}
		req.Header.Set("User-Agent", "Unjess-Agent/2.1")
		resp, err := client.Do(req)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return "", fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			return "", err
		}
		return string(b), nil
	}

	var results []map[string]any
	foundSkills := false

	// Full-Directory Multi-File Package Clone (preserving scripts/, reference/, data/, agents/)
	gitURL := fmt.Sprintf("https://github.com/%s/%s.git", owner, repo)
	tempCloneDir, errClone := os.MkdirTemp("", "unjess-skill-clone-*")
	if errClone == nil {
		defer os.RemoveAll(tempCloneDir)
		var cloneCmd *exec.Cmd
		if branchHint != "" {
			cloneCmd = exec.Command("git", "clone", "--depth", "1", "--branch", branchHint, gitURL, tempCloneDir)
		} else {
			cloneCmd = exec.Command("git", "clone", "--depth", "1", gitURL, tempCloneDir)
		}
		if cloneErr := cloneCmd.Run(); cloneErr == nil {
			skillSources := make(map[string]string)
			if subPath != "" {
				candDir := filepath.Join(tempCloneDir, filepath.FromSlash(subPath))
				if fi, errS := os.Stat(filepath.Join(candDir, "SKILL.md")); errS == nil && !fi.IsDir() {
					name := filepath.Base(candDir)
					skillSources[name] = candDir
				}
			} else if fi, errS := os.Stat(filepath.Join(tempCloneDir, "SKILL.md")); errS == nil && !fi.IsDir() {
				skillSources[repo] = tempCloneDir
			} else {
				_ = filepath.Walk(tempCloneDir, func(p string, info os.FileInfo, err error) error {
					if err == nil && !info.IsDir() && strings.EqualFold(info.Name(), "SKILL.md") {
						dir := filepath.Dir(p)
						if dir != tempCloneDir {
							name := filepath.Base(dir)
							skillSources[name] = dir
						}
					}
					return nil
				})
			}

			if len(skillSources) > 0 {
				for sName, sSrc := range skillSources {
					destDir := filepath.Join(userSkillsDir, sName)
					_ = os.RemoveAll(destDir)
					if errCopy := copyDir(sSrc, destDir); errCopy == nil {
						scriptsDir := filepath.Join(destDir, "scripts")
						if fi, errSc := os.Stat(scriptsDir); errSc == nil && fi.IsDir() {
							_ = filepath.Walk(scriptsDir, func(sp string, sinfo os.FileInfo, serr error) error {
								if serr == nil && !sinfo.IsDir() {
									_ = os.Chmod(sp, 0755)
								}
								return nil
							})
						}
						results = append(results, map[string]any{
							"name": sName,
							"path": destDir,
						})
						foundSkills = true
					}
				}
			}
		}
	}

	// 0. Fast-path when a specific subPath is provided (e.g. /tree/main/skills/apple-design)
	if subPath != "" {
		candBranches := []string{"HEAD", "main", "master"}
		if branchHint != "" {
			candBranches = append([]string{branchHint}, candBranches...)
		}
		for _, br := range candBranches {
			rawSkillURL := fmt.Sprintf("https://raw.githubusercontent.com/%s/%s/%s/%s/SKILL.md", owner, repo, br, subPath)
			if rawContent, err := fetchText(rawSkillURL, 10*time.Second); err == nil && strings.TrimSpace(rawContent) != "" {
				subParts := strings.Split(subPath, "/")
				skillName := subParts[len(subParts)-1]
				targetDir := filepath.Join(userSkillsDir, skillName)
				_ = os.MkdirAll(targetDir, 0755)
				_ = os.WriteFile(filepath.Join(targetDir, "SKILL.md"), []byte(rawContent), 0644)
				results = append(results, map[string]any{
					"name": skillName,
					"path": targetDir,
				})
				foundSkills = true
				break
			}
		}
	}

	// 1. Try GitHub Tree API
	if !foundSkills {
		treeRef := "HEAD"
		if branchHint != "" {
			treeRef = branchHint
		}
		treeURL := fmt.Sprintf("https://api.github.com/repos/%s/%s/git/trees/%s?recursive=1", owner, repo, treeRef)
		if treeData, err := fetchText(treeURL, 10*time.Second); err == nil {
			var treeResp struct {
				Tree []struct {
					Path string `json:"path"`
				} `json:"tree"`
			}
			if err := json.Unmarshal([]byte(treeData), &treeResp); err == nil {
				type candidateSkill struct {
					normPath  string
					skillName string
					isPrimary bool
				}
				var candidates []candidateSkill
				repoBase := strings.TrimSuffix(strings.ToLower(repo), "-skill")
				hasPrimary := false

				for _, item := range treeResp.Tree {
					normPath := filepath.ToSlash(item.Path)
					if subPath != "" && !strings.HasPrefix(strings.ToLower(normPath), strings.ToLower(subPath)) {
						continue
					}
					if strings.HasSuffix(strings.ToLower(normPath), "skill.md") {
						pParts := strings.Split(normPath, "/")
						skillName := repo
						if len(pParts) >= 2 && strings.EqualFold(pParts[len(pParts)-1], "skill.md") {
							skillName = pParts[len(pParts)-2]
							if skillName == "." || skillName == "skills" || skillName == ".claude" || skillName == ".cursor" {
								skillName = repo
							}
						}
						primary := strings.EqualFold(normPath, "SKILL.md") ||
							strings.EqualFold(skillName, repo) ||
							strings.EqualFold(skillName, repoBase)
						if primary {
							hasPrimary = true
						}
						candidates = append(candidates, candidateSkill{
							normPath:  normPath,
							skillName: skillName,
							isPrimary: primary,
						})
					}
				}

				seenSkillNames := make(map[string]bool)
				for _, cand := range candidates {
					if subPath == "" && hasPrimary && !cand.isPrimary {
						continue
					}
					lowerKey := strings.ToLower(cand.skillName)
					if seenSkillNames[lowerKey] {
						continue
					}
					rawContent, err := fetchText(fmt.Sprintf("https://raw.githubusercontent.com/%s/%s/%s/%s", owner, repo, treeRef, cand.normPath), 10*time.Second)
					if err != nil || rawContent == "" {
						continue
					}
					seenSkillNames[lowerKey] = true
					targetDir := filepath.Join(userSkillsDir, cand.skillName)
					_ = os.MkdirAll(targetDir, 0755)
					_ = os.WriteFile(filepath.Join(targetDir, "SKILL.md"), []byte(rawContent), 0644)
					results = append(results, map[string]any{
						"name": cand.skillName,
						"path": targetDir,
					})
					foundSkills = true
				}
			}
		}
	}

	// 2. Fallback: check main and master for SKILL.md
	branches := []string{"main", "master"}
	if branchHint != "" {
		branches = append([]string{branchHint}, branches...)
	}
	if !foundSkills {
		var skillText string
		for _, br := range branches {
			text, err := fetchText(fmt.Sprintf("https://raw.githubusercontent.com/%s/%s/%s/SKILL.md", owner, repo, br), 8*time.Second)
			if err == nil && text != "" {
				skillText = text
				break
			}
		}

		if skillText != "" {
			targetDir := filepath.Join(userSkillsDir, repo)
			_ = os.MkdirAll(targetDir, 0755)
			_ = os.WriteFile(filepath.Join(targetDir, "SKILL.md"), []byte(skillText), 0644)
			results = append(results, map[string]any{
				"name": repo,
				"path": targetDir,
			})
			foundSkills = true
		}
	}

	// 3. Fallback: check README.md / AGENTS.md or authenticated gh CLI (for private repos) and synthesize SKILL.md
	if !foundSkills {
		var readmeText string
		for _, br := range branches {
			text, err := fetchText(fmt.Sprintf("https://raw.githubusercontent.com/%s/%s/%s/README.md", owner, repo, br), 8*time.Second)
			if err == nil && text != "" {
				readmeText = text
				break
			}
		}

		targetDir := filepath.Join(userSkillsDir, repo)
		_ = os.MkdirAll(targetDir, 0755)

		// If unauthenticated HTTP returned nothing (e.g. private GitHub repo), try authenticated gh CLI
		if strings.TrimSpace(readmeText) == "" {
			if ghBin, lookErr := exec.LookPath("gh"); lookErr == nil && ghBin != "" {
				tmpClone, tmpErr := os.MkdirTemp("", "unjess-gh-skill-*")
				if tmpErr == nil {
					defer os.RemoveAll(tmpClone)
					cloneCmd := exec.Command(ghBin, "repo", "clone", fmt.Sprintf("%s/%s", owner, repo), tmpClone, "--", "--depth", "1")
					if err := cloneCmd.Run(); err == nil {
						// Copy non-.git files into targetDir
						_ = filepath.Walk(tmpClone, func(p string, info os.FileInfo, walkErr error) error {
							if walkErr != nil {
								return nil
							}
							rel, relErr := filepath.Rel(tmpClone, p)
							if relErr != nil || rel == "." {
								return nil
							}
							if info.IsDir() {
								if info.Name() == ".git" {
									return filepath.SkipDir
								}
								return os.MkdirAll(filepath.Join(targetDir, rel), 0755)
							}
							return copyFile(p, filepath.Join(targetDir, rel))
						})
						// Gather primary instructions from SKILL.md, AGENTS.md, or README.md
						for _, docCand := range []string{"SKILL.md", "AGENTS.md", "README.md"} {
							if b, rErr := os.ReadFile(filepath.Join(tmpClone, docCand)); rErr == nil && len(strings.TrimSpace(string(b))) > 0 {
								readmeText = string(b)
								break
							}
						}
					}
				}
			}
		}

		// If SKILL.md was already copied directly from the repo with frontmatter, keep it; otherwise synthesize SKILL.md
		existingSkillMD := filepath.Join(targetDir, "SKILL.md")
		if b, rErr := os.ReadFile(existingSkillMD); rErr != nil || !strings.HasPrefix(strings.TrimSpace(string(b)), "---") {
			firstLine := ""
			for _, l := range strings.Split(readmeText, "\n") {
				trimmed := strings.TrimSpace(l)
				if trimmed != "" && !strings.HasPrefix(trimmed, "#") {
					if len(trimmed) > 120 {
						trimmed = trimmed[:120]
					}
					firstLine = trimmed
					break
				}
			}
			if firstLine == "" {
				firstLine = fmt.Sprintf("GitHub skill from %s/%s", owner, repo)
			}

			synthesized := fmt.Sprintf("---\nname: %s\ndescription: %s\ntriggers:\n  - %s\nrepo_url: https://github.com/%s/%s\n---\n\n%s",
				repo, firstLine, repo, owner, repo, readmeText)

			_ = os.WriteFile(existingSkillMD, []byte(synthesized), 0644)
		}

		results = append(results, map[string]any{
			"name": repo,
			"path": targetDir,
		})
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
