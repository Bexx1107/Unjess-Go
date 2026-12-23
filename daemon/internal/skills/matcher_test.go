package skills

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCatalogForPromptDeterminismAndRuneTruncation(t *testing.T) {
	longUTF8 := "Optimizacija čšžćđ — " + strings.Repeat("čšž ", 45)
	s1 := SkillInfo{Name: "zeta-skill", Description: "Last alphabetically", Path: `C:\Users\alice\.unjess\skills\zeta-skill\SKILL.md`, Scope: "global"}
	s2 := SkillInfo{Name: "alpha-skill", Description: longUTF8, Path: `C:\Users\alice\.unjess\skills\alpha-skill\SKILL.md`, Scope: "global"}
	s3 := SkillInfo{Name: "mid-skill", Description: "Workspace\n  multiline\tdesc", Path: `C:\ws\.agents\skills\mid-skill\SKILL.md`, Scope: "workspace"}
	s4 := SkillInfo{Name: "caveman", Description: "Should be skipped"}

	catA := CatalogForPrompt([]SkillInfo{s1, s2, s3, s4})
	catB := CatalogForPrompt([]SkillInfo{s3, s4, s2, s1})
	if catA != catB {
		t.Fatalf("CatalogForPrompt is not deterministic:\nA:\n%s\nB:\n%s", catA, catB)
	}
	if !utf8.ValidString(catA) {
		t.Fatalf("CatalogForPrompt produced invalid UTF-8: %q", catA)
	}

	lines := strings.Split(catA, "\n")
	if len(lines) != 4 {
		t.Fatalf("expected header + 3 skills (caveman skipped), got %d lines:\n%s", len(lines), catA)
	}
	if lines[0] != "Available skills:" {
		t.Errorf("unexpected header: %q", lines[0])
	}
	if !strings.HasPrefix(lines[1], "- alpha-skill: ") || !strings.HasSuffix(lines[1], "…") {
		t.Errorf("expected truncated alpha-skill first, got %q", lines[1])
	}
	descPart := strings.TrimPrefix(lines[1], "- alpha-skill: ")
	if gotRunes := utf8.RuneCountInString(descPart); gotRunes > maxCatalogDescRunes {
		t.Errorf("expected alpha-skill description <= %d runes, got %d (%q)", maxCatalogDescRunes, gotRunes, descPart)
	}
	if !strings.HasPrefix(lines[2], "- mid-skill [ws]: Workspace multiline desc") {
		t.Errorf("expected collapsed mid-skill line, got %q", lines[2])
	}
	if strings.Contains(catA, `C:\Users\alice\.unjess\skills\`) {
		t.Errorf("expected verbose full paths omitted from compact catalog:\n%s", catA)
	}

	// Verify budget stays compact for 90 skills.
	ninety := make([]SkillInfo, 90)
	for i := range ninety {
		ninety[i] = SkillInfo{
			Name:        fmt.Sprintf("skill-%02d", i),
			Description: strings.Repeat("Detailed skill description for production workflows. ", 10),
			Path:        fmt.Sprintf(`C:\Users\alice\.unjess\skills\skill-%02d\SKILL.md`, i),
			Scope:       "global",
		}
	}
	cat90 := CatalogForPrompt(ninety)
	if len(cat90) > 11000 {
		t.Errorf("expected 90-skill catalog under 11,000 chars (~2.7k tokens), got %d chars", len(cat90))
	}
}

func TestMatcherRejectsFalsePositives(t *testing.T) {
	catalog := []SkillInfo{
		{
			Name:        "reverse-engineer-anything",
			Description: "Inspect binaries",
			Triggers:    []string{"reverse engineer", "rea", "decompile"},
		},
		{
			Name:        "browser-use",
			Description: "Automate browser tasks",
			Triggers:    []string{"browser", "use", "page", "open", "click", "automate browser"},
		},
		{
			Name:        "ui",
			Description: "UI polish guide",
			Triggers:    []string{"ui", "layout"},
		},
		{
			Name:        "git-helper",
			Description: "Git workflows",
			Triggers:    []string{"git rebase", "merge conflict"},
		},
		{
			Name:        "alpha-exact",
			Description: "Exact alpha",
			Triggers:    []string{"quantum widget"},
		},
		{
			Name:        "beta-exact",
			Description: "Exact beta",
			Triggers:    []string{"flux capacitor"},
		},
		{
			Name:        "gamma-exact",
			Description: "Exact gamma",
			Triggers:    []string{"warp manifold"},
		},
	}

	// False positives that previously injected 4-6k tokens into unrelated prompts:
	unrelatedPrompts := []string{
		"Create a function to read files and reason about real streams",
		"Already fixed the thread break in the API handler",
		"Why does my browser use so much memory when I open a page?",
		"Which browser uses the least RAM?",
		"Click the button to update the form state and test the app",
		"Write clean Go code and check the error log",
		"Improve my skill testing workflow",
	}
	for _, prompt := range unrelatedPrompts {
		got := Match(catalog, prompt)
		if len(got) != 0 {
			t.Errorf("expected 0 matches for unrelated prompt %q, got %+v", prompt, got)
		}
	}

	// Positive cases must still match accurately:
	pos := []struct {
		prompt string
		want   string
	}{
		{"Can you help me reverse engineer this binary?", "reverse-engineer-anything"},
		{"Please decompile this native executable", "reverse-engineer-anything"},
		{"Run browser-use to inspect the checkout flow", "browser-use"},
		{"Automate browser login steps with browser-use", "browser-use"},
		{"/skill ui fix button spacing", "ui"},
		{`Use the "ui" skill to refine the header`, "ui"},
		{"Activate and execute skill: ui", "ui"},
		{"Help resolve this git rebase merge conflict", "git-helper"},
	}
	for _, tc := range pos {
		got := Match(catalog, tc.prompt)
		if len(got) == 0 || got[0].Name != tc.want {
			t.Errorf("prompt %q: expected first match %q, got %+v", tc.prompt, tc.want, got)
		}
	}

	// Deterministic tie-breaking & cap at 2
	tiePrompt := "Configure warp manifold, flux capacitor, and quantum widget"
	tieA := Match(catalog, tiePrompt)
	if len(tieA) != 2 {
		t.Fatalf("expected cap of 2 matches, got %d (%+v)", len(tieA), tieA)
	}
	if tieA[0].Name != "alpha-exact" || tieA[1].Name != "beta-exact" {
		t.Errorf("expected deterministic alphabetical tie-break [alpha-exact beta-exact], got [%s %s]", tieA[0].Name, tieA[1].Name)
	}
}
