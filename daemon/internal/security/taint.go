package security

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// -----------------------------------------------------------------------------
// Pillar 2: #17 AST & Data-Flow Taint Analysis
// -----------------------------------------------------------------------------

// Regex definitions for untrusted input sources
var sourcePatterns = []*regexp.Regexp{
	// Go
	regexp.MustCompile(`(?i)\b(?:r|req|c|ctx)\.(?:URL\.Query|FormValue|PostFormValue|Form|PostForm|Header\.Get|Body|Query|Param|Bind|ShouldBind|BodyRaw)\b`),
	// JS/TS
	regexp.MustCompile(`(?i)\b(?:req|request|ctx)\.(?:body|query|params|headers|header)\b|\bsearchParams\.get\b`),
	// Python
	regexp.MustCompile(`(?i)\b(?:request|req)\.(?:args|form|json|values|GET|POST|body|data)\b|\bsys\.argv\b`),
	// Rust
	regexp.MustCompile(`(?i)\b(?:web::Query|web::Path|web::Json|req\.headers)\b`),
}

// Dangerous sinks categorized
type sinkRule struct {
	Category    string
	Severity    string
	Regex       *regexp.Regexp
	Remediation string
}

var sinkRules = []sinkRule{
	{
		Category:    "Command Injection",
		Severity:    "CRITICAL",
		Regex:       regexp.MustCompile(`(?i)\b(?:exec\.Command|exec\.CommandContext|os\.system|os\.popen|subprocess\.Popen|subprocess\.run|subprocess\.call|subprocess\.check_output|child_process\.exec|child_process\.execSync|execSync|spawn|Command::new)\b`),
		Remediation: "Avoid executing shell commands with user inputs. If required, use parameterized execution without an intervening shell interpreter and strictly whitelist arguments.",
	},
	{
		Category:    "SQL Injection",
		Severity:    "HIGH",
		Regex:       regexp.MustCompile(`(?i)(?:\b(?:db|conn|cursor|client|pool|sqlx)\.(?:Query|QueryRow|Exec|execute|query)\b|(?:\bfmt\.Sprintf\(|f["']|` + "`" + `)[^"'\n]*(?:SELECT|INSERT|UPDATE|DELETE|DROP|ALTER|UNION)\b|["'][^"'\n]*(?:SELECT|INSERT|UPDATE|DELETE|DROP|ALTER|UNION)\b[^"'\n]*["']\s*\+)`),
		Remediation: "Use parameterized queries or prepared statements with placeholder parameters ($1, ?, :param) instead of string formatting or concatenation.",
	},
	{
		Category:    "Path Traversal",
		Severity:    "HIGH",
		Regex:       regexp.MustCompile(`(?i)\b(?:os|ioutil|fs)\.(?:ReadFile|Open|Create|WriteFile|readFileSync|readFile|createReadStream|writeFileSync)\s*\(|(?:\bopen\s*\(|\bFile::open\s*\()`),
		Remediation: "Sanitize user paths with filepath.Clean, and verify that the target path strictly resides within the safe workspace directory using a containment check.",
	},
	{
		Category:    "SSRF",
		Severity:    "HIGH",
		Regex:       regexp.MustCompile(`(?i)\b(?:http\.Get|http\.Post|http\.NewRequest|client\.Do|requests\.get|requests\.post|urllib\.request\.urlopen|httpx\.get|fetch|axios\.get|axios\.post)\b`),
		Remediation: "Enforce a strict domain and IP whitelist. Disallow requests to loopback (127.0.0.1, localhost), link-local, and private RFC-1918 addresses.",
	},
	{
		Category:    "XSS / DOM Injection",
		Severity:    "MEDIUM",
		Regex:       regexp.MustCompile(`(?i)(\.innerHTML\s*=|dangerouslySetInnerHTML|\beval\s*\(|document\.write\s*\(|template\.HTML\()`),
		Remediation: "Avoid raw innerHTML or eval with untrusted content. Utilize safe textContent manipulation or templates with context-aware auto-escaping.",
	},
	{
		Category:    "Weak Auth / Crypto",
		Severity:    "HIGH",
		Regex:       regexp.MustCompile(`(?i)(alg\s*:\s*["']none["']|"alg"\s*:\s*"none"|(?:password|apiKey|api_key|token|secret)\s*==\s*["'][^"']+["']|\bmd5\.New\(\)|\bhashlib\.md5\(|crypto\.createHash\(["']md5["']\))`),
		Remediation: "Use subtle.ConstantTimeCompare for secret and token verification to prevent timing attacks. Enforce secure crypto algorithms and reject JWT alg: 'none'.",
	},
}

// Sanitizer regex to verify whether taint was neutralized before reaching sink
var sanitizerRegex = regexp.MustCompile(`(?i)(filepath\.Clean|ResolveSafePath|path\.Clean|strconv\.Atoi|strconv\.Parse|QueryEscape|encodeURIComponent|whitelist|validate|sanitize)`)

// RunTaintAnalysis scans source files for untrusted input sources flowing into dangerous sinks
// within the same function or local block without proper sanitization.
func RunTaintAnalysis(wsPath string) ([]TaintFinding, string, error) {
	var findings []TaintFinding
	findingIdx := 1

	err := filepath.WalkDir(wsPath, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if shouldSkipDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if !isSupportedSourceFile(path) {
			return nil
		}

		contentBytes, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		lines := strings.Split(string(contentBytes), "\n")
		relFile := relativeOrClean(wsPath, path)

		// Track recent untrusted source variables detected in the current block
		type trackedSource struct {
			varName string
			source  string
			line    int
		}
		var recentSources []trackedSource

		// Variable assignment pattern (Go, JS, Python)
		assignRegex := regexp.MustCompile(`(?:\b(?:var|const|let)\s+)?([a-zA-Z0-9_]+)\s*(?::=|=)\s*(.+)`)

		for idx, line := range lines {
			lineNum := idx + 1
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "#") {
				continue
			}

			// Clean expired tracked sources (beyond 35 lines window)
			validSources := recentSources[:0]
			for _, ts := range recentSources {
				if lineNum-ts.line <= 35 {
					validSources = append(validSources, ts)
				}
			}
			recentSources = validSources

			// Check for new untrusted sources on current line
			for _, sp := range sourcePatterns {
				if match := sp.FindString(trimmed); match != "" {
					varName := ""
					if as := assignRegex.FindStringSubmatch(trimmed); len(as) > 2 {
						varName = strings.TrimSpace(as[1])
					}
					recentSources = append(recentSources, trackedSource{
						varName: varName,
						source:  match,
						line:    lineNum,
					})
					break
				}
			}

			// Track secondary variable taint propagation
			if as := assignRegex.FindStringSubmatch(trimmed); len(as) > 2 {
				assignedVar := strings.TrimSpace(as[1])
				assignedExpr := as[2]
				for _, ts := range recentSources {
					if ts.varName != "" {
						varWordRegex := regexp.MustCompile(`\b` + regexp.QuoteMeta(ts.varName) + `\b`)
						if varWordRegex.MatchString(assignedExpr) {
							recentSources = append(recentSources, trackedSource{
								varName: assignedVar,
								source:  ts.source,
								line:    lineNum,
							})
							break
						}
					}
				}
			}

			// Check for dangerous sinks on current line
			for _, rule := range sinkRules {
				sinkMatch := rule.Regex.FindString(trimmed)
				if sinkMatch == "" {
					continue
				}

				// Check if this sink is standalone Weak Auth / Crypto
				if rule.Category == "Weak Auth / Crypto" {
					findings = append(findings, TaintFinding{
						ID:          fmt.Sprintf("TAINT-%s-%03d", strings.ReplaceAll(rule.Category, " ", "-"), findingIdx),
						Severity:    rule.Severity,
						Category:    rule.Category,
						File:        relFile,
						Line:        lineNum,
						Source:      "Hardcoded credential / Insecure Algorithm",
						Sink:        sinkMatch,
						Snippet:     trimmed,
						Remediation: rule.Remediation,
					})
					findingIdx++
					continue
				}

				// Direct inline flow: the sink call line itself directly invokes or contains an untrusted source
				directSource := ""
				for _, sp := range sourcePatterns {
					if sm := sp.FindString(trimmed); sm != "" {
						directSource = sm
						break
					}
				}

				// Variable flow: a tracked untrusted variable flows into this sink
				matchedSource := directSource
				sourceLine := lineNum
				if directSource == "" {
					for _, ts := range recentSources {
						if ts.varName != "" {
							varWordRegex := regexp.MustCompile(`\b` + regexp.QuoteMeta(ts.varName) + `\b`)
							if varWordRegex.MatchString(trimmed) {
								// Check if intermediate sanitization was applied
								sanitized := false
								for k := ts.line; k <= lineNum; k++ {
									idxLine := k - 1
									if idxLine >= 0 && idxLine < len(lines) {
										lineText := lines[idxLine]
										if sanitizerRegex.MatchString(lineText) && strings.Contains(lineText, ts.varName) {
											sanitized = true
											break
										}
									}
								}
								if !sanitized {
									matchedSource = fmt.Sprintf("%s (variable '%s' from line %d)", ts.source, ts.varName, ts.line)
									sourceLine = ts.line
									break
								}
							}
						}
					}
				}

				if matchedSource != "" {
					// Deduplicate if this line already reported this category
					alreadyReported := false
					for _, f := range findings {
						if f.File == relFile && f.Line == lineNum && f.Category == rule.Category {
							alreadyReported = true
							break
						}
					}
					if !alreadyReported {
						findings = append(findings, TaintFinding{
							ID:          fmt.Sprintf("TAINT-%s-%03d", strings.ToUpper(strings.ReplaceAll(rule.Category, " ", "-")), findingIdx),
							Severity:    rule.Severity,
							Category:    rule.Category,
							File:        relFile,
							Line:        lineNum,
							Source:      matchedSource,
							Sink:        sinkMatch,
							Snippet:     trimmed,
							Remediation: rule.Remediation,
						})
						findingIdx++
					}
					_ = sourceLine
				}
			}
		}

		return nil
	})

	if err != nil {
		return nil, "", err
	}

	// Generate Markdown report
	var sb strings.Builder
	sb.WriteString("<taint_analysis_report>\n")
	sb.WriteString("# AST & Data-Flow Taint Analysis Report\n\n")
	sb.WriteString(fmt.Sprintf("- **Workspace:** `%s`\n", wsPath))
	sb.WriteString(fmt.Sprintf("- **Total Taint Findings:** %d\n\n", len(findings)))

	if len(findings) == 0 {
		sb.WriteString("_No unmitigated data-flow taint vulnerabilities identified._\n\n")
	} else {
		criticalCount := 0
		highCount := 0
		mediumCount := 0
		for _, f := range findings {
			switch f.Severity {
			case "CRITICAL":
				criticalCount++
			case "HIGH":
				highCount++
			default:
				mediumCount++
			}
		}

		sb.WriteString(fmt.Sprintf("### Severity Breakdown\n- **CRITICAL:** %d\n- **HIGH:** %d\n- **MEDIUM:** %d\n\n",
			criticalCount, highCount, mediumCount))

		sb.WriteString("## Taint Findings Detail\n\n")
		for _, f := range findings {
			sb.WriteString(fmt.Sprintf("### [%s] %s (%s)\n", f.Severity, f.Category, f.ID))
			sb.WriteString(fmt.Sprintf("- **Location:** `%s:%d`\n", f.File, f.Line))
			sb.WriteString(fmt.Sprintf("- **Untrusted Source:** `%s`\n", f.Source))
			sb.WriteString(fmt.Sprintf("- **Dangerous Sink:** `%s`\n", f.Sink))
			sb.WriteString(fmt.Sprintf("- **Code Snippet:**\n```\n%s\n```\n", f.Snippet))
			sb.WriteString(fmt.Sprintf("- **Remediation:** %s\n\n", f.Remediation))
		}
	}

	sb.WriteString("</taint_analysis_report>")

	return findings, sb.String(), nil
}
