package agent

import (
	"crypto/rand"
	"encoding/hex"
	"regexp"
	"strings"
	"time"
)

var nonAlphaNumRegex = regexp.MustCompile(`[^a-zA-Z0-9_\-]+`)

func generateID(length int) string {
	b := make([]byte, length/2+1)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)[:length]
}

func toSlug(s string) string {
	slug := nonAlphaNumRegex.ReplaceAllString(strings.ToLower(s), "-")
	slug = strings.Trim(slug, "-")
	return slug
}

func truncateStr(s string, maxLen int) string {
	s = strings.TrimSpace(s)
	if len(s) > maxLen {
		return s[:maxLen] + "..."
	}
	return s
}

func isTextData(data []byte) bool {
	if len(data) == 0 {
		return true
	}
	checkLen := len(data)
	if checkLen > 512 {
		checkLen = 512
	}
	for i := 0; i < checkLen; i++ {
		if data[i] == 0 {
			return false
		}
	}
	return true
}

func defaultWorkflows() []any {
	return []any{
		map[string]any{
			"id":          "wf_1",
			"title":       "Codebase Architecture & Refactor Audit",
			"category":    "Architecture",
			"icon":        "layers",
			"description": "Inspect workspace structure, identify bottlenecks or dead code, and propose or apply modular improvements.",
			"tools":       []any{"list_dir", "find_by_name", "read_file", "grep_search", "edit_file"},
			"steps": []any{
				"Scan project root directory and inspect key configuration & entry-point files",
				"Map module dependencies and identify tightly coupled or duplicated logic",
				"Produce a structured architectural summary and refactor high-priority files",
			},
			"prompt": "Perform a thorough architecture audit of the current workspace:\n1. List the directory structure and read key configuration/entry-point files.\n2. Search for code duplication, oversized modules, or missing error handling.\n3. Provide a clear summary of findings with concrete file paths and apply any safe, immediate cleanups.",
		},
		map[string]any{
			"id":          "wf_2",
			"title":       "Automated Unit Test Generation & Verification",
			"category":    "Testing",
			"icon":        "check-square",
			"description": "Discover untested modules, write unit tests with edge cases, and run pytest/cargo test to verify.",
			"tools":       []any{"find_by_name", "read_file", "write_file", "run_command"},
			"steps": []any{
				"Locate source modules and existing test files in the workspace",
				"Read target source code to identify edge cases and public interfaces",
				"Write unit tests and execute the test runner to confirm all tests pass",
			},
			"prompt": "Analyze the workspace test coverage and strengthen our test suite:\n1. Inspect existing source files and test files in the workspace.\n2. Identify functions or classes lacking unit tests or edge-case coverage.\n3. Write or update unit tests and run the test suite via run_command to verify they pass.",
		},
		map[string]any{
			"id":          "wf_3",
			"title":       "Security, Secrets & Dependency Hardening",
			"category":    "Security",
			"icon":        "shield-check",
			"description": "Scan the workspace for hardcoded secrets, command injection risks, path traversal, and unsafe dependencies.",
			"tools":       []any{"grep_search", "read_file", "edit_file"},
			"steps": []any{
				"Search across all workspace files for hardcoded API keys, tokens, or credentials",
				"Audit file I/O, shell execution, and network endpoints for injection or path traversal",
				"Report findings by severity and patch any vulnerable code paths",
			},
			"prompt": "Run a comprehensive security audit on this workspace:\n1. Use grep_search to scan for any hardcoded secrets, API keys, or unsafe eval/shell patterns.\n2. Inspect file path handling and API/command handlers for boundary and validation issues.\n3. Summarize all security findings and fix any vulnerabilities found.",
		},
		map[string]any{
			"id":          "wf_4",
			"title":       "Deep Bug Hunt, Lint & Typecheck Fixer",
			"category":    "Quality",
			"icon":        "bug",
			"description": "Run compiler/linter checks, diagnose errors or failing tests, and autonomously patch the root causes.",
			"tools":       []any{"run_command", "read_file", "edit_file"},
			"steps": []any{
				"Run linter, typechecker, or test suite in the workspace to capture diagnostics",
				"Read the affected files around each reported error or warning",
				"Apply targeted edits to fix all issues and re-verify until clean",
			},
			"prompt": "Find and fix any bugs, lint warnings, or failing tests in the workspace:\n1. Run diagnostic/test commands to check the current health of the project.\n2. Read any files with errors, warnings, or bugs.\n3. Fix the issues using edit_file and re-verify until clean.",
		},
	}
}

func defaultAgents() []any {
	return []any{
		map[string]any{
			"id":            "agent_architect",
			"name":          "Code Architect",
			"role":          "Full-Stack Implementation & Refactoring Specialist",
			"icon":          "code-2",
			"color":         "emerald",
			"model":         "inherit",
			"status":        "idle",
			"current_task":  "Standing by for coding or refactoring tasks",
			"tools":         []any{"read_file", "write_file", "edit_file", "list_dir", "find_by_name", "grep_search", "run_command"},
			"system_prompt": "You are the Code Architect subagent in Unjess. You specialize in designing clean, modular software architectures, writing production-ready code, and refactoring existing files on disk. Always read existing files before modifying them and verify your changes.",
			"logs": []any{
				map[string]any{
					"time":  time.Now().Format("15:04:05"),
					"event": "Initialized Code Architect subagent with full workspace read/write/exec tools.",
				},
			},
		},
		map[string]any{
			"id":            "agent_coder",
			"name":          "Autonomous Coder",
			"role":          "Feature Development & Bug Fix Specialist",
			"icon":          "code",
			"color":         "cyan",
			"model":         "inherit",
			"status":        "idle",
			"current_task":  "Standing by for feature implementation",
			"tools":         []any{"read_file", "write_file", "edit_file", "list_dir", "find_by_name", "grep_search", "run_command"},
			"system_prompt": "You are the Autonomous Coder subagent in Unjess. You implement new features, fix bugs, and refactor code safely within the workspace. Always verify your changes before completing tasks.",
			"logs": []any{
				map[string]any{
					"time":  time.Now().Format("15:04:05"),
					"event": "Initialized Autonomous Coder subagent with full workspace tools.",
				},
			},
		},
		map[string]any{
			"id":            "agent_tester",
			"name":          "Test & Build Engineer",
			"role":          "Test Suite Runner, Compiler & CI Verification Agent",
			"icon":          "package-check",
			"color":         "zinc",
			"model":         "inherit",
			"status":        "idle",
			"current_task":  "Standing by for test execution and build verification",
			"tools":         []any{"read_file", "write_file", "edit_file", "find_by_name", "grep_search", "run_command"},
			"system_prompt": "You are the Test & Build Engineer subagent in Unjess. You write unit and integration tests, execute test runners and compilers via run_command, analyze failures, and fix broken builds.",
			"logs": []any{
				map[string]any{
					"time":  time.Now().Format("15:04:05"),
					"event": "Initialized Test & Build Engineer subagent.",
				},
			},
		},
		map[string]any{
			"id":            "agent_researcher",
			"name":          "Codebase & Web Researcher",
			"role":          "Deep Code Search, Indexing & Documentation Analyst",
			"icon":          "search",
			"color":         "cyan",
			"model":         "inherit",
			"status":        "idle",
			"current_task":  "Standing by for codebase exploration or web research",
			"tools":         []any{"read_file", "list_dir", "find_by_name", "grep_search"},
			"system_prompt": "You are the Codebase & Web Researcher subagent in Unjess. Your job is to rapidly explore the repository using grep_search, find_by_name, and read_file, to provide accurate technical answers.",
			"logs": []any{
				map[string]any{
					"time":  time.Now().Format("15:04:05"),
					"event": "Initialized Researcher subagent with read-only codebase search tools.",
				},
			},
		},
		map[string]any{
			"id":            "agent_security",
			"name":          "Security & Dependency Auditor",
			"role":          "Vulnerability Scanner & Sandbox Boundary Verifier",
			"icon":          "shield-alert",
			"color":         "zinc",
			"model":         "inherit",
			"status":        "idle",
			"current_task":  "Standing by for security & vulnerability audits",
			"tools":         []any{"read_file", "list_dir", "find_by_name", "grep_search", "run_command"},
			"system_prompt": "You are the Security & Dependency Auditor subagent in Unjess. You inspect codebases for security flaws, path traversal risks, unvalidated inputs, leaked credentials, and dependency issues.",
			"logs": []any{
				map[string]any{
					"time":  time.Now().Format("15:04:05"),
					"event": "Initialized Security Auditor subagent.",
				},
			},
		},
	}
}
