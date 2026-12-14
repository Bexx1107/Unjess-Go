package security

import (
	"bufio"
	"crypto/subtle"
	"math"
	"path/filepath"
	"strconv"
	"strings"
)

// -----------------------------------------------------------------------------
// Data Structures
// -----------------------------------------------------------------------------

// RouteInfo represents a discovered HTTP route or endpoint.
type RouteInfo struct {
	Method        string   `json:"method"`
	Path          string   `json:"path"`
	File          string   `json:"file"`
	Line          int      `json:"line"`
	Framework     string   `json:"framework"`
	AuthIndicated bool     `json:"auth_indicated"`
	IsSensitive   bool     `json:"is_sensitive"`
	Warnings      []string `json:"warnings,omitempty"`
}

// SecurityFlag represents a sensitive pattern, weak configuration, or spoofable header.
type SecurityFlag struct {
	Kind     string `json:"kind"`
	File     string `json:"file"`
	Line     int    `json:"line"`
	Detail   string `json:"detail"`
	Snippet  string `json:"snippet,omitempty"`
	Severity string `json:"severity"`
}

// TaintFinding represents a detected tainted data flow from untrusted source to dangerous sink.
type TaintFinding struct {
	ID          string `json:"id"`
	Severity    string `json:"severity"` // "CRITICAL", "HIGH", "MEDIUM"
	Category    string `json:"category"` // "Command Injection", "SQL Injection", "Path Traversal", "SSRF", "XSS / DOM Injection", "Weak Auth / Crypto"
	File        string `json:"file"`
	Line        int    `json:"line"`
	Source      string `json:"source"`
	Sink        string `json:"sink"`
	Snippet     string `json:"snippet"`
	Remediation string `json:"remediation"`
}

// SupplyChainFinding represents a suspicious dependency, install hook, or obfuscated payload.
type SupplyChainFinding struct {
	ID          string `json:"id,omitempty"`
	Severity    string `json:"severity"` // "CRITICAL", "HIGH", "MEDIUM"
	File        string `json:"file"`
	Line        int    `json:"line"`
	Kind        string `json:"kind"`
	Detail      string `json:"detail"`
	Snippet     string `json:"snippet,omitempty"`
	Remediation string `json:"remediation,omitempty"`
}

// DuelFindingResult records the Red vs White status of a security finding in the duel arena.
type DuelFindingResult struct {
	FindingID   string `json:"finding_id"`
	Category    string `json:"category"`
	Description string `json:"description"`
	Exploited   bool   `json:"exploited"`
	Patched     bool   `json:"patched"`
	Verified    bool   `json:"verified"`
	Details     string `json:"details"`
}

// SecurityDuelReport records the overall Red vs White duel state and metrics.
type SecurityDuelReport struct {
	AttackSurfaceCount   int                  `json:"attack_surface_count"`
	TaintFindings        []TaintFinding       `json:"taint_findings"`
	SupplyChainFindings  []SupplyChainFinding `json:"supply_chain_findings"`
	RedTeamExploits      []DuelFindingResult  `json:"red_team_exploits"`
	WhiteTeamPatches     []DuelFindingResult  `json:"white_team_patches"`
	RegressionTestsAdded int                  `json:"regression_tests_added"`
	VerifiedFixed        int                  `json:"verified_fixed"`
	SummaryMarkdown      string               `json:"summary_markdown"`
}

// -----------------------------------------------------------------------------
// Utility Helpers
// -----------------------------------------------------------------------------

var skippedDirs = map[string]bool{
	".git":         true,
	"node_modules": true,
	"target":       true,
	"dist":         true,
	".unjess":      true,
	"vendor":       true,
	"build":        true,
	"__pycache__":  true,
	".venv":        true,
	"venv":         true,
	".next":        true,
	".nuxt":        true,
	".cache":       true,
	"bin":          true,
	"obj":          true,
}

func shouldSkipDir(name string) bool {
	return skippedDirs[name]
}

func isSupportedSourceFile(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".go" || ext == ".ts" || ext == ".js" || ext == ".jsx" || ext == ".tsx" || ext == ".py" || ext == ".rs"
}

func relativeOrClean(wsPath, fullPath string) string {
	rel, err := filepath.Rel(wsPath, fullPath)
	if err == nil && !strings.HasPrefix(rel, "..") {
		return filepath.ToSlash(rel)
	}
	return filepath.ToSlash(fullPath)
}

// Ensure subtle ConstantTimeCompare is compiled and referenced cleanly
var _ = subtle.ConstantTimeCompare

var _ = math.Max

var _ = strconv.Itoa

var _ = bufio.NewReader
