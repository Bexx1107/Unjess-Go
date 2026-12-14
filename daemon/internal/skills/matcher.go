package skills

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

// Match finds skills that match user input, ordered by relevance.
func Match(skills []SkillInfo, userInput string) []SkillInfo {
	if strings.TrimSpace(userInput) == "" {
		return nil
	}

	inputLower := strings.ToLower(userInput)
	type scoredSkill struct {
		skill SkillInfo
		score int
	}
	var matches []scoredSkill

	for _, s := range skills {
		nameLower := strings.ToLower(s.Name)
		// Skip caveman / ponytail if present as skills to prevent duplicate prompt injection with prompt bar toggles
		if nameLower == "caveman" || nameLower == "ponytail" {
			continue
		}

		score := 0
		if len(nameLower) >= 3 && (strings.Contains(inputLower, nameLower) || strings.Contains(inputLower, strings.ReplaceAll(nameLower, "-", " "))) {
			score += 100
		}
		for _, pattern := range s.Triggers {
			patLower := strings.TrimSpace(strings.ToLower(pattern))
			if len(patLower) >= 3 && strings.Contains(inputLower, patLower) {
				score += 60
			}
		}

		if score >= 50 {
			matches = append(matches, scoredSkill{skill: s, score: score})
		}
	}

	sort.Slice(matches, func(i, j int) bool {
		return matches[i].score > matches[j].score
	})

	result := make([]SkillInfo, 0, len(matches))
	for _, m := range matches {
		result = append(result, m.skill)
		if len(result) >= 2 {
			break
		}
	}
	return result
}

// CatalogForPrompt formats available skills for injection into the system prompt.
func CatalogForPrompt(skills []SkillInfo) string {
	if len(skills) == 0 {
		return ""
	}
	var lines []string
	lines = append(lines, "Available skills:")
	for _, s := range skills {
		nameLower := strings.ToLower(s.Name)
		if nameLower == "caveman" || nameLower == "ponytail" {
			continue
		}
		desc := s.Description
		desc = strings.ReplaceAll(desc, "Reverse engineer", "Inspect binary/artifact")
		desc = strings.ReplaceAll(desc, "reverse engineer", "Inspect binary/artifact")
		if s.Path != "" {
			skillPath := s.Path
			if !strings.HasSuffix(strings.ToLower(skillPath), ".md") && !strings.HasSuffix(strings.ToLower(skillPath), ".json") {
				skillPath = filepath.Join(skillPath, "SKILL.md")
			}
			lines = append(lines, fmt.Sprintf("  - %s (%s): %s", s.Name, skillPath, desc))
		} else {
			lines = append(lines, fmt.Sprintf("  - %s: %s", s.Name, desc))
		}
	}
	if len(lines) <= 1 {
		return ""
	}
	return strings.Join(lines, "\n")
}
