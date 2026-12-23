package skills

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
)

const (
	maxMatchedSkills    = 2
	minMatchScore       = 100
	maxCatalogDescRunes = 96
)

// genericMatchStopwords contains high-frequency words that must never trigger
// skill injection on their own.
var genericMatchStopwords = map[string]bool{
	"a": true, "account": true, "an": true, "analyze": true, "and": true, "any": true, "api": true,
	"app": true, "are": true, "arg": true, "args": true, "as": true, "at": true, "auto": true,
	"backend": true, "bar": true, "be": true, "best": true, "bin": true, "box": true, "browser": true,
	"bug": true, "build": true, "but": true, "by": true,
	"cache": true, "can": true, "card": true, "cfg": true, "chat": true, "check": true, "clean": true,
	"click": true, "cmd": true, "code": true, "col": true, "command": true, "compare": true, "compile": true,
	"config": true, "connect": true, "console": true, "content": true, "control": true, "context": true,
	"convert": true, "cookies": true, "copy": true, "create": true, "ctx": true, "custom": true,
	"data": true, "database": true, "date": true, "day": true, "debug": true, "default": true,
	"delete": true, "desktop": true, "dev": true, "dir": true, "display": true, "do": true, "doc": true,
	"docs": true, "dst": true,
	"edit": true, "end": true, "env": true, "err": true, "error": true, "etc": true, "example": true,
	"execute": true, "explain": true, "extract": true,
	"fast": true, "feature": true, "fetch": true, "file": true, "files": true, "find": true, "fix": true,
	"for": true, "form": true, "from": true, "frontend": true, "full": true,
	"get": true, "git": true, "global": true, "go": true, "good": true, "guide": true,
	"had": true, "handler": true, "has": true, "have": true, "headers": true, "help": true, "here": true,
	"history": true, "how": true,
	"improve": true, "in": true, "info": true, "input": true, "inspect": true, "install": true, "into": true,
	"is": true, "issue": true, "it": true, "its": true,
	"key": true, "keys": true,
	"let": true, "lib": true, "library": true, "line": true, "link": true, "list": true, "load": true,
	"local": true, "log": true, "logs": true,
	"make": true, "manager": true, "map": true, "me": true, "menu": true, "message": true, "mode": true,
	"model": true, "more": true, "move": true, "msg": true, "my": true,
	"name": true, "network": true, "new": true, "no": true, "not": true, "now": true,
	"of": true, "old": true, "on": true, "one": true, "open": true, "opt": true, "options": true,
	"or": true, "our": true, "out": true, "output": true,
	"package": true, "page": true, "panel": true, "part": true, "path": true, "payload": true, "per": true,
	"plan": true, "pro": true, "problem": true, "process": true, "project": true, "prompt": true, "put": true,
	"query": true,
	"raw": true, "read": true, "ref": true, "refresh": true, "remove": true, "replace": true, "repo": true,
	"req": true, "request": true, "res": true, "response": true, "restart": true, "review": true, "route": true,
	"row": true, "run": true, "runtime": true,
	"save": true, "say": true, "search": true, "see": true, "service": true, "session": true, "set": true,
	"setting": true, "show": true, "simple": true, "size": true, "skill": true, "skills": true, "smart": true,
	"so": true, "some": true, "src": true, "start": true, "state": true, "stop": true, "storage": true,
	"store": true, "style": true, "support": true, "sync": true, "sys": true,
	"tab": true, "table": true, "tag": true, "task": true, "terminal": true, "test": true, "tests": true,
	"testing": true, "text": true, "that": true, "the": true, "theme": true, "then": true, "this": true,
	"time": true, "tmp": true, "to": true, "too": true, "tool": true, "tools": true, "top": true,
	"try": true, "two": true, "type": true,
	"update": true, "upgrade": true, "url": true, "use": true, "used": true, "user": true, "using": true,
	"val": true, "var": true, "version": true, "via": true, "view": true,
	"was": true, "way": true, "we": true, "web": true, "webpage": true, "website": true, "what": true,
	"when": true, "who": true, "why": true, "with": true, "word": true, "work": true, "write": true,
	"you": true, "your": true,
}

func normalizeWords(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	lastSpace := true
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			lastSpace = false
		} else if !lastSpace {
			b.WriteByte(' ')
			lastSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}

func containsWholePhrase(normHaystack, normNeedle string) bool {
	if normHaystack == "" || normNeedle == "" {
		return false
	}
	return strings.Contains(" "+normHaystack+" ", " "+normNeedle+" ")
}

func countSignificantTokens(normPhrase string) (total, significant int) {
	if normPhrase == "" {
		return 0, 0
	}
	for _, tok := range strings.Fields(normPhrase) {
		total++
		if !genericMatchStopwords[tok] && len([]rune(tok)) >= 3 {
			significant++
		}
	}
	return total, significant
}

func isExplicitSkillInvocation(inputLower, normInput, nameLower, slug string) bool {
	candidates := []string{nameLower}
	if slug != "" && slug != nameLower {
		candidates = append(candidates, slug)
	}
	nameSpaced := normalizeWords(nameLower)
	if nameSpaced != "" && nameSpaced != nameLower && nameSpaced != slug {
		candidates = append(candidates, nameSpaced)
	}

	for _, c := range candidates {
		if c == "" {
			continue
		}
		// Direct slash command: "/skill <name>"
		if containsExactIdentifier(inputLower, "/skill") && (strings.Contains(inputLower, "/skill "+c)) {
			// Verify token boundary immediately after "/skill <c>".
			afterIdx := strings.Index(inputLower, "/skill "+c)
			end := afterIdx + len("/skill ") + len(c)
			if end == len(inputLower) {
				return true
			}
			nextRunes := []rune(inputLower[end:])
			if !unicode.IsLetter(nextRunes[0]) && !unicode.IsDigit(nextRunes[0]) && nextRunes[0] != '-' && nextRunes[0] != '_' {
				return true
			}
		}
		// Matches UI & plans.js phrasing: "Use the \"<name>\" skill to ...", "Activate and execute skill: <name>"
		phrases := []string{
			"use the " + c + " skill",
			"use " + c + " skill",
			"activate the " + c + " skill",
			"activate " + c + " skill",
			"activate and execute skill " + c,
			"apply the " + c + " skill",
			"apply " + c + " skill",
			"with the " + c + " skill",
			"run the " + c + " skill",
		}
		for _, p := range phrases {
			if containsWholePhrase(normInput, normalizeWords(p)) {
				return true
			}
		}
	}
	return false
}

// containsExactIdentifier checks whether an exact hyphenated/dotted identifier
// (like "browser-use" or "next.js") appears bounded by whitespace/punctuation.
func containsExactIdentifier(inputLower, ident string) bool {
	if ident == "" {
		return false
	}
	isIdentRune := func(r rune) bool {
		return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' || r == '.'
	}
	searchFrom := 0
	for {
		idx := strings.Index(inputLower[searchFrom:], ident)
		if idx < 0 {
			return false
		}
		start := searchFrom + idx
		end := start + len(ident)

		leftOK := start == 0
		if !leftOK {
			prev := []rune(inputLower[:start])
			leftOK = !isIdentRune(prev[len(prev)-1])
		}
		rightOK := end == len(inputLower)
		if !rightOK {
			next := []rune(inputLower[end:])
			rightOK = !isIdentRune(next[0])
		}
		if leftOK && rightOK {
			return true
		}
		searchFrom = start + 1
	}
}

func scoreSkillMatch(s SkillInfo, inputLower, normInput string) int {
	nameLower := strings.ToLower(strings.TrimSpace(s.Name))
	if nameLower == "" || nameLower == "caveman" || nameLower == "ponytail" {
		return 0
	}
	slug := toSlug(s.Name)

	score := 0
	if isExplicitSkillInvocation(inputLower, normInput, nameLower, slug) {
		score += 200
	}

	// Exact hyphenated/underscored skill identifier (e.g. "browser-use", "reverse-engineer-anything").
	if (strings.ContainsAny(nameLower, "-_.") && len([]rune(nameLower)) >= 4 && containsExactIdentifier(inputLower, nameLower)) ||
		(strings.ContainsAny(slug, "-_") && len([]rune(slug)) >= 4 && containsExactIdentifier(inputLower, slug)) {
		score += 120
	} else {
		normName := normalizeWords(nameLower)
		totalTok, sigTok := countSignificantTokens(normName)
		if normName != "" && containsWholePhrase(normInput, normName) {
			if totalTok >= 2 && sigTok >= 2 {
				score += 120
			} else if totalTok == 1 && sigTok == 1 && len([]rune(normName)) >= 5 {
				score += 120
			} else if totalTok >= 2 && sigTok >= 1 {
				// Multi-word name containing stopwords (e.g., "browser use") needs corroboration.
				score += 60
			}
		}
	}

	matchedTriggers := make(map[string]bool)
	for _, pattern := range s.Triggers {
		patLower := strings.TrimSpace(strings.ToLower(pattern))
		if patLower == "" || matchedTriggers[patLower] {
			continue
		}
		// Special identifier trigger containing punctuation (e.g. "next.js", "go.mod", "c++", "browser-use").
		if strings.ContainsAny(patLower, "-_./+") && len([]rune(patLower)) >= 3 {
			if containsExactIdentifier(inputLower, patLower) {
				matchedTriggers[patLower] = true
				score += 100
				continue
			}
		}

		normPat := normalizeWords(patLower)
		if normPat == "" || matchedTriggers[normPat] {
			continue
		}
		if !containsWholePhrase(normInput, normPat) {
			continue
		}

		totalTok, sigTok := countSignificantTokens(normPat)
		if totalTok >= 2 {
			matchedTriggers[normPat] = true
			if sigTok >= 2 {
				score += 100
			} else if sigTok == 1 {
				score += 45
			}
			continue
		}

		// Single-word trigger: skip stopwords and overly short tokens.
		if genericMatchStopwords[normPat] {
			continue
		}
		runeLen := len([]rune(normPat))
		if runeLen < 3 {
			continue
		}
		matchedTriggers[normPat] = true
		switch {
		case runeLen >= 7:
			score += 100
		case runeLen >= 5:
			score += 55
		default:
			score += 40
		}
	}

	return score
}

// Match finds skills that genuinely match user input using word-boundary and
// stopword-aware precision scoring, deterministically ordered and capped at 2.
func Match(skills []SkillInfo, userInput string) []SkillInfo {
	if strings.TrimSpace(userInput) == "" || len(skills) == 0 {
		return nil
	}

	inputLower := strings.ToLower(userInput)
	normInput := normalizeWords(userInput)

	type scoredSkill struct {
		skill SkillInfo
		slug  string
		score int
	}
	var matches []scoredSkill

	for _, s := range skills {
		nameLower := strings.ToLower(strings.TrimSpace(s.Name))
		if nameLower == "caveman" || nameLower == "ponytail" {
			continue
		}
		score := scoreSkillMatch(s, inputLower, normInput)
		if score >= minMatchScore {
			matches = append(matches, scoredSkill{
				skill: s,
				slug:  toSlug(s.Name),
				score: score,
			})
		}
	}

	sort.Slice(matches, func(i, j int) bool {
		if matches[i].score != matches[j].score {
			return matches[i].score > matches[j].score
		}
		if matches[i].slug != matches[j].slug {
			return matches[i].slug < matches[j].slug
		}
		li, lj := strings.ToLower(matches[i].skill.Name), strings.ToLower(matches[j].skill.Name)
		if li != lj {
			return li < lj
		}
		return matches[i].skill.Scope < matches[j].skill.Scope
	})

	limit := len(matches)
	if limit > maxMatchedSkills {
		limit = maxMatchedSkills
	}
	result := make([]SkillInfo, 0, limit)
	for i := 0; i < limit; i++ {
		result = append(result, matches[i].skill)
	}
	return result
}

// truncateRunes collapses whitespace and truncates s cleanly on UTF-8 rune boundaries.
func truncateRunes(s string, maxRunes int) string {
	collapsed := strings.Join(strings.Fields(s), " ")
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(collapsed)
	if len(runes) <= maxRunes {
		return collapsed
	}
	cut := maxRunes - 1
	if cut < 1 {
		cut = 1
	}
	trimmed := strings.TrimRightFunc(string(runes[:cut]), func(r rune) bool {
		return unicode.IsSpace(r) || r == ',' || r == ';' || r == ':' || r == '-'
	})
	return trimmed + "…"
}

// CatalogForPrompt formats available skills into a compact, deterministically sorted,
// rune-safe 1-line-per-skill catalog suitable for KV-cached system prompts.
func CatalogForPrompt(skills []SkillInfo) string {
	if len(skills) == 0 {
		return ""
	}

	ordered := make([]SkillInfo, 0, len(skills))
	for _, s := range skills {
		nameLower := strings.ToLower(strings.TrimSpace(s.Name))
		if nameLower == "" || nameLower == "caveman" || nameLower == "ponytail" {
			continue
		}
		ordered = append(ordered, s)
	}
	if len(ordered) == 0 {
		return ""
	}

	sort.Slice(ordered, func(i, j int) bool {
		si, sj := toSlug(ordered[i].Name), toSlug(ordered[j].Name)
		if si != sj {
			return si < sj
		}
		li, lj := strings.ToLower(ordered[i].Name), strings.ToLower(ordered[j].Name)
		if li != lj {
			return li < lj
		}
		if ordered[i].Scope != ordered[j].Scope {
			return ordered[i].Scope < ordered[j].Scope
		}
		return ordered[i].Path < ordered[j].Path
	})

	lines := make([]string, 0, len(ordered)+1)
	lines = append(lines, "Available skills:")
	for _, s := range ordered {
		desc := strings.ReplaceAll(s.Description, "Reverse engineer", "Inspect binary/artifact")
		desc = strings.ReplaceAll(desc, "reverse engineer", "Inspect binary/artifact")
		desc = truncateRunes(desc, maxCatalogDescRunes)

		label := s.Name
		if s.Scope == "workspace" {
			label += " [ws]"
		}
		if s.Path != "" && strings.HasSuffix(strings.ToLower(s.Path), ".json") {
			label += " (" + filepath.Base(s.Path) + ")"
		}
		if desc != "" {
			lines = append(lines, fmt.Sprintf("- %s: %s", label, desc))
		} else {
			lines = append(lines, fmt.Sprintf("- %s", label))
		}
	}
	return strings.Join(lines, "\n")
}
