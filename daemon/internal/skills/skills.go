// Package skills implements the Unjess Skills engine, discovery, frontmatter parsing,
// and GitHub skill installer.
package skills

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// ---------------------------------------------------------------------------
// Skill Types
// ---------------------------------------------------------------------------

// SkillInfo contains the metadata and instructions of an available skill.
type SkillInfo struct {
	Name         string         `json:"name"`
	Description  string         `json:"description"`
	Triggers     []string       `json:"triggers"`
	Path         string         `json:"path"`
	Scope        string         `json:"scope"` // "preinstalled", "global", "workspace"
	Instructions string         `json:"instructions"`
	RepoURL      string         `json:"repo_url"`
	Folder       string         `json:"folder,omitempty"`
	Metadata     map[string]any `json:"metadata,omitempty"`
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

var nonAlphaRegex = regexp.MustCompile(`[^a-zA-Z0-9_\-]+`)

func toSlug(name string) string {
	slug := nonAlphaRegex.ReplaceAllString(strings.ToLower(name), "-")
	slug = strings.Trim(slug, "-")
	if slug == "" {
		slug = "skill"
	}
	return slug
}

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

func loadSkillMDSkill(dir, skillMDPath string) *SkillInfo {
	data, err := os.ReadFile(skillMDPath)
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
	data, err := os.ReadFile(skillJSONPath)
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
			if cData, err := os.ReadFile(candPath); err == nil {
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
	data, err := os.ReadFile(jsonPath)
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

// DiscoverSkills scans builtin, global (~/.unjess/skills), and workspace (.agents/skills) roots,
// placing reverse-engineer-anything first with scope: "preinstalled" and repo_url: "https://github.com/morluto/rea".
func DiscoverSkills(workspacePath string) []SkillInfo {
	_ = EnsureBuiltinSkillsSeeded()

	home, _ := os.UserHomeDir()
	builtinDir := findBuiltinSkillsDir()

	var roots []string
	if builtinDir != "" {
		roots = append(roots, builtinDir)
	}
	if home != "" {
		globalDir := filepath.Join(home, ".unjess", "skills")
		roots = append(roots, globalDir)
	}
	var wsSkillsDir string
	if workspacePath != "" {
		wsSkillsDir = filepath.Join(workspacePath, ".agents", "skills")
		roots = append(roots, wsSkillsDir)
	}

	skillsByName := make(map[string]SkillInfo)

	for _, root := range roots {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}

		for _, entry := range entries {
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

			pNorm := filepath.ToSlash(strings.ToLower(fullPath))
			bNorm := filepath.ToSlash(strings.ToLower(builtinDir))
			wsNorm := filepath.ToSlash(strings.ToLower(wsSkillsDir))

			if skill.Name == "reverse-engineer-anything" || (bNorm != "" && strings.HasPrefix(pNorm, bNorm)) {
				skill.Scope = "preinstalled"
				if skill.RepoURL == "" {
					skill.RepoURL = "https://github.com/morluto/rea"
				}
			} else if wsNorm != "" && strings.HasPrefix(pNorm, wsNorm) {
				skill.Scope = "workspace"
			} else {
				skill.Scope = "global"
			}

			skillsByName[skill.Name] = *skill
		}
	}

	// Ensure reverse-engineer-anything is always present
	if _, ok := skillsByName["reverse-engineer-anything"]; !ok {
		meta, body := parseYAMLFrontmatter(FallbackREASkillMD)
		skillsByName["reverse-engineer-anything"] = SkillInfo{
			Name:         "reverse-engineer-anything",
			Description:  "Inspect and analyze compiled native, managed, Electron/JavaScript, packaged, firmware, and browser artifacts with REA (morluto/rea).",
			Triggers:     []string{"reverse engineer", "rea", "decompile", "binary analysis"},
			Path:         filepath.Join(home, ".unjess", "skills", "reverse-engineer-anything"),
			Scope:        "preinstalled",
			Instructions: body,
			RepoURL:      "https://github.com/morluto/rea",
			Metadata:     meta,
		}
	}

	// Ensure browser-use is always present
	if _, ok := skillsByName["browser-use"]; !ok {
		meta, body := parseYAMLFrontmatter(FallbackBrowserUseSkillMD)
		skillsByName["browser-use"] = SkillInfo{
			Name:         "browser-use",
			Description:  "Interactive web browsing, DOM element indexing ([1], [2]...), form filling, clicking, scraping, and live Set-of-Mark visual verification using the browser_use tool",
			Triggers:     []string{"auto", "browser", "web", "navigate", "som", "click"},
			Path:         filepath.Join(home, ".unjess", "skills", "browser-use"),
			Scope:        "preinstalled",
			Instructions: body,
			Metadata:     meta,
		}
	}

	result := make([]SkillInfo, 0, len(skillsByName))
	for _, s := range skillsByName {
		result = append(result, s)
	}

	// Sort: reverse-engineer-anything first, then alphabetical by name lower
	sort.Slice(result, func(i, j int) bool {
		iName := result[i].Name
		jName := result[j].Name
		if iName == "reverse-engineer-anything" {
			return true
		}
		if jName == "reverse-engineer-anything" {
			return false
		}
		return strings.ToLower(iName) < strings.ToLower(jName)
	})

	return result
}

// SaveSkill creates or updates a skill file in SKILL.md format.
func SaveSkill(req SkillSaveRequest) (SkillInfo, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return SkillInfo{}, fmt.Errorf("name is required")
	}

	slug := toSlug(name)
	if slug == "" {
		slug = "skill"
	}

	scope := strings.ToLower(req.Scope)
	var targetDir string
	if scope == "workspace" && req.Workspace != "" {
		targetDir = filepath.Join(req.Workspace, ".agents", "skills", slug)
	} else {
		home, err := os.UserHomeDir()
		if err != nil {
			return SkillInfo{}, err
		}
		targetDir = filepath.Join(home, ".unjess", "skills", slug)
		scope = "global"
	}

	if err := os.MkdirAll(targetDir, 0755); err != nil {
		return SkillInfo{}, err
	}

	skillFile := filepath.Join(targetDir, "SKILL.md")

	// Strip any accidental leading frontmatter from Instructions so frontmatter never duplicates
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

	return SkillInfo{
		Name:         name,
		Description:  desc,
		Triggers:     cleanTriggers,
		Path:         targetDir,
		Scope:        scope,
		Instructions: cleanInstructions,
		RepoURL:      repoURL,
		Folder:       folder,
	}, nil
}

// DeleteSkill deletes a skill by path or name from ~/.unjess/skills or workspace.
func DeleteSkill(name, pathParam, workspace string) ([]string, error) {
	var deleted []string

	if pathParam != "" {
		p := filepath.Clean(pathParam)
		if _, err := os.Stat(p); err == nil {
			_ = os.RemoveAll(p)
			deleted = append(deleted, p)
		}
	}

	if name != "" {
		home, _ := os.UserHomeDir()
		candidates := []string{
			filepath.Join(home, ".unjess", "skills", name),
			filepath.Join(home, ".unjess", "skills", name+".json"),
		}
		if workspace != "" {
			candidates = append(candidates,
				filepath.Join(workspace, ".agents", "skills", name),
				filepath.Join(workspace, ".agents", "skills", name+".json"),
			)
		}
		for _, cand := range candidates {
			if _, err := os.Stat(cand); err == nil {
				_ = os.RemoveAll(cand)
				deleted = append(deleted, cand)
			}
		}
	}

	return deleted, nil
}
