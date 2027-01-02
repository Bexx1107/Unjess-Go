package cli

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"unjess-daemon/internal/config"
	"unjess-daemon/internal/skills"
)

// CommandSpec is the single source of truth for a CLI slash command:
// name, aliases, usage, category, description, arg completion, and handler.
type CommandSpec struct {
	Name         string
	Aliases      []string
	Usage        string
	Category     string
	Description  string
	TakesArg     bool
	ArgCompleter func(sess *CommandSession, argPrefix string) []CompletionItem
	Handler      func(ctx context.Context, sess *CommandSession, args string) (shouldExit bool, promptToRun string)
}

var categoryOrder = []string{
	"Core & Session Management",
	"Model & Execution Controls",
	"Workspace & Environment",
	"Workflows & Automation",
	"Integrations, Memory & Security",
	"Diagnostics & System",
}

// commandSpecs defines every supported slash command exactly once.
// Dispatch, /help output, fuzzy unknown-command suggestions, and interactive
// autocomplete all read directly from this registry.
var commandSpecs []CommandSpec

func init() {
	commandSpecs = buildCommandSpecs()
}

// CommandSpecs returns a copy of the registered slash command specifications.
func CommandSpecs() []CommandSpec {
	out := make([]CommandSpec, len(commandSpecs))
	copy(out, commandSpecs)
	return out
}

func buildCommandSpecs() []CommandSpec {
	return []CommandSpec{
		// Core & Session Management
		{
			Name:        "help",
			Aliases:     []string{"?"},
			Usage:       "/help",
			Category:    "Core & Session Management",
			Description: "Show this categorized help guide",
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				printHelp()
				return false, ""
			},
		},
		{
			Name:        "status",
			Usage:       "/status",
			Category:    "Core & Session Management",
			Description: "Show active workspace, git branch, model, and context status",
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handleStatus(sess)
				return false, ""
			},
		},
		{
			Name:        "new",
			Usage:       "/new [title]",
			Category:    "Core & Session Management",
			Description: "Create a new conversation session",
			TakesArg:    true,
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handleNewConv(sess, args)
				return false, ""
			},
		},
		{
			Name:        "conversations",
			Aliases:     []string{"convs"},
			Usage:       "/conversations",
			Category:    "Core & Session Management",
			Description: "List all conversation sessions with turn counts",
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handleConversations(sess)
				return false, ""
			},
		},
		{
			Name:         "switch",
			Usage:        "/switch <conv_id>",
			Category:     "Core & Session Management",
			Description:  "Switch to conversation by ID (or prefix)",
			TakesArg:     true,
			ArgCompleter: completeConversationIDs("switch"),
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handleSwitchConv(sess, args)
				return false, ""
			},
		},
		{
			Name:        "clear",
			Usage:       "/clear",
			Category:    "Core & Session Management",
			Description: "Clear turns in current conversation",
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handleClearConv(sess)
				return false, ""
			},
		},
		{
			Name:         "delete",
			Usage:        "/delete <conv_id>",
			Category:     "Core & Session Management",
			Description:  "Delete a conversation session",
			TakesArg:     true,
			ArgCompleter: completeConversationIDs("delete"),
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handleDeleteConv(sess, args)
				return false, ""
			},
		},
		{
			Name:        "compact",
			Usage:       "/compact",
			Category:    "Core & Session Management",
			Description: "Compact conversation context using rolling memory",
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handleCompact(sess)
				return false, ""
			},
		},
		{
			Name:        "autocompact",
			Usage:       "/autocompact [400k|1m|max|default] [--all]",
			Category:    "Core & Session Management",
			Description: "View or set auto-compaction token threshold (current model or --all)",
			TakesArg:    true,
			ArgCompleter: func(sess *CommandSession, prefix string) []CompletionItem {
				opts := []struct {
					arg  string
					desc string
				}{
					{"default", "Reset current model to default threshold"},
					{"250k", "Set current model to 250K tokens"},
					{"400k", "Set current model to 400K tokens"},
					{"600k", "Set current model to 600K tokens"},
					{"1m", "Set current model to 1M (clamped to 95%)"},
					{"max", "Set current model to 95% of context window"},
					{"400k --all", "Set global threshold for all models to 400K"},
					{"default --all", "Reset global threshold to model defaults"},
				}
				p := strings.ToLower(strings.TrimSpace(prefix))
				var out []CompletionItem
				for _, o := range opts {
					if p == "" || strings.HasPrefix(o.arg, p) {
						out = append(out, CompletionItem{
							Label:      o.arg,
							InsertText: "/autocompact " + o.arg,
							Desc:       o.desc,
						})
					}
				}
				return out
			},
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handleAutoCompact(sess, args)
				return false, ""
			},
		},
		{
			Name:        "undo",
			Usage:       "/undo [turn_index]",
			Category:    "Core & Session Management",
			Description: "Undo last turn (or turn index) and restore files",
			TakesArg:    true,
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handleUndo(sess, args)
				return false, ""
			},
		},
		{
			Name:        "revert",
			Usage:       "/revert <file> [hunk]",
			Category:    "Core & Session Management",
			Description: "Revert a git diff hunk in file",
			TakesArg:    true,
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handleRevert(sess, args)
				return false, ""
			},
		},
		{
			Name:        "exit",
			Aliases:     []string{"quit", "q"},
			Usage:       "/exit",
			Category:    "Core & Session Management",
			Description: "Exit the interactive CLI",
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				return true, ""
			},
		},

		// Model & Execution Controls
		{
			Name:         "model",
			Usage:        "/model [name|--force <name>|star [id]]",
			Category:     "Model & Execution Controls",
			Description:  "Display, validate, or switch active LLM model (updates provider)",
			TakesArg:     true,
			ArgCompleter: completeModels,
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handleModels(sess, args)
				return false, ""
			},
		},
		{
			Name:        "models",
			Usage:       "/models [--refresh]",
			Category:    "Model & Execution Controls",
			Description: "Discover all available cloud & local models",
			TakesArg:    true,
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				if strings.EqualFold(strings.TrimSpace(args), "--refresh") {
					handleModelsList(sess, true)
				} else {
					handleModelsList(sess, false)
				}
				return false, ""
			},
		},
		{
			Name:         "effort",
			Usage:        "/effort [low|medium|high]",
			Category:     "Model & Execution Controls",
			Description:  "Set reasoning effort level",
			TakesArg:     true,
			ArgCompleter: staticArgCompleter("effort", [][2]string{{"low", "Fastest, minimal reasoning"}, {"medium", "Balanced reasoning"}, {"high", "Deepest reasoning"}}),
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handleEffort(sess, args)
				return false, ""
			},
		},
		{
			Name:         "mode",
			Usage:        "/mode [auto|super|plan]",
			Category:     "Model & Execution Controls",
			Description:  "Set execution mode (Autonomous, Supervised, Plan)",
			TakesArg:     true,
			ArgCompleter: staticArgCompleter("mode", [][2]string{{"autonomous", "Auto-confirm tool calls"}, {"supervised", "Prompt before shell commands"}, {"plan", "Read-only planning mode"}}),
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handleMode(sess, args)
				return false, ""
			},
		},
		{
			Name:        "goal",
			Usage:       "/goal <task>",
			Category:    "Model & Execution Controls",
			Description: "Autonomous goal mode: execute and verify until complete",
			TakesArg:    true,
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				task := strings.TrimSpace(args)
				if task == "" {
					task = "Complete the assigned objective autonomously"
				}
				return false, "[MODE: AUTONOMOUS GOAL] You are in autonomous goal mode. Execute all necessary tools, verify results, and do not stop until the goal is fully achieved: " + task
			},
		},
		{
			Name:        "plan",
			Usage:       "/plan <task>",
			Category:    "Model & Execution Controls",
			Description: "Architectural planning mode: step-by-step plan before editing",
			TakesArg:    true,
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				task := strings.TrimSpace(args)
				if task == "" {
					task = "Analyze codebase and plan next steps"
				}
				return false, "[MODE: PLAN ONLY] Create a detailed step-by-step implementation plan for the following task without modifying files yet: " + task
			},
		},
		{
			Name:         "caveman",
			Usage:        "/caveman [on|off]",
			Category:     "Model & Execution Controls",
			Description:  "Toggle ultra-terse caveman prompt modifier",
			TakesArg:     true,
			ArgCompleter: staticArgCompleter("caveman", [][2]string{{"on", "Enable ultra-terse output"}, {"off", "Disable caveman mode"}}),
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handleCaveman(sess, args)
				return false, ""
			},
		},
		{
			Name:         "ponytail",
			Usage:        "/ponytail [on|off]",
			Category:     "Model & Execution Controls",
			Description:  "Toggle Lazy Senior Dev ponytail prompt modifier",
			TakesArg:     true,
			ArgCompleter: staticArgCompleter("ponytail", [][2]string{{"on", "Enable ponytail mode"}, {"off", "Disable ponytail mode"}}),
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handlePonytail(sess, args)
				return false, ""
			},
		},
		{
			Name:         "sandbox",
			Usage:        "/sandbox [on|off]",
			Category:     "Model & Execution Controls",
			Description:  "Toggle Strict Workspace Sandbox isolation (default: off)",
			TakesArg:     true,
			ArgCompleter: staticArgCompleter("sandbox", [][2]string{{"on", "Confine tools to active workspace"}, {"off", "Allow cross-folder access"}}),
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handleSandbox(sess, args)
				return false, ""
			},
		},

		// Workspace & Environment
		{
			Name:        "workspace",
			Aliases:     []string{"ws"},
			Usage:       "/workspace [path]",
			Category:    "Workspace & Environment",
			Description: "Show or switch active workspace directory",
			TakesArg:    true,
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handleWorkspace(sess, args)
				return false, ""
			},
		},
		{
			Name:        "files",
			Usage:       "/files [filter]",
			Category:    "Workspace & Environment",
			Description: "List files in workspace (with optional filter)",
			TakesArg:    true,
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handleFiles(sess, args)
				return false, ""
			},
		},
		{
			Name:        "git",
			Usage:       "/git",
			Category:    "Workspace & Environment",
			Description: "Show detailed git status, branch, and porcelain diff",
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handleGit(sess)
				return false, ""
			},
		},
		{
			Name:        "exec",
			Usage:       "/exec <command>",
			Category:    "Workspace & Environment",
			Description: "Execute shell command in workspace (or use !<cmd>)",
			TakesArg:    true,
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handleExec(ctx, sess, args)
				return false, ""
			},
		},
		{
			Name:        "gui",
			Aliases:     []string{"desktop"},
			Usage:       "/gui",
			Category:    "Workspace & Environment",
			Description: "Launch Unjess Desktop GUI application detached",
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handleGUI(sess)
				return false, ""
			},
		},

		// Workflows & Automation
		{
			Name:        "workflows",
			Usage:       "/workflows",
			Category:    "Workflows & Automation",
			Description: "List saved automation workflows",
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				_, prompt := handleWorkflows(sess, "")
				return false, prompt
			},
		},
		{
			Name:        "workflow",
			Usage:       "/workflow [run <id>|delete <id>]",
			Category:    "Workflows & Automation",
			Description: "Run or delete a saved automation workflow",
			TakesArg:    true,
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				_, prompt := handleWorkflows(sess, args)
				return false, prompt
			},
		},
		{
			Name:        "schedule",
			Aliases:     []string{"schedules"},
			Usage:       "/schedule [list|add|toggle|run|delete]",
			Category:    "Workflows & Automation",
			Description: "Manage persistent background scheduled tasks",
			TakesArg:    true,
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handleSchedule(ctx, sess, args)
				return false, ""
			},
		},
		{
			Name:        "agents",
			Usage:       "/agents",
			Category:    "Workflows & Automation",
			Description: "List custom autonomous agents",
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handleAgents(ctx, sess, "")
				return false, ""
			},
		},
		{
			Name:        "agent",
			Usage:       "/agent [run <id> <task>|delete <id>]",
			Category:    "Workflows & Automation",
			Description: "Run or delete a custom autonomous agent",
			TakesArg:    true,
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handleAgents(ctx, sess, args)
				return false, ""
			},
		},
		{
			Name:        "subagents",
			Usage:       "/subagents",
			Category:    "Workflows & Automation",
			Description: "List parallel subagent runs for active conversation",
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handleSubagents(ctx, sess, "subagents", "")
				return false, ""
			},
		},
		{
			Name:        "spawn",
			Usage:       "/spawn <role>: <prompt>",
			Category:    "Workflows & Automation",
			Description: "Spawn a concurrent parallel subagent",
			TakesArg:    true,
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handleSubagents(ctx, sess, "spawn", args)
				return false, ""
			},
		},
		{
			Name:        "subagent",
			Usage:       "/subagent [msg <id> <msg>|abort <id>]",
			Category:    "Workflows & Automation",
			Description: "Manage parallel subagents (msg/abort/list)",
			TakesArg:    true,
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handleSubagents(ctx, sess, "subagent", args)
				return false, ""
			},
		},

		// Integrations, Memory & Security
		{
			Name:        "mcp",
			Usage:       "/mcp [list|add|remove|refresh]",
			Category:    "Integrations, Memory & Security",
			Description: "List, add, remove, or refresh MCP servers",
			TakesArg:    true,
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handleMCP(sess, args)
				return false, ""
			},
		},
		{
			Name:         "skill",
			Aliases:      []string{"skills"},
			Usage:        "/skill [name|list|install <url>|delete <name>]",
			Category:     "Integrations, Memory & Security",
			Description:  "List, install, delete, or activate skills (alias: /skills)",
			TakesArg:     true,
			ArgCompleter: completeSkills,
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				prompt := handleSkillsOrActivate(sess, args)
				return false, prompt
			},
		},
		{
			Name:        "memory",
			Aliases:     []string{"memories"},
			Usage:       "/memory [query|save <k> <v>|delete <k>]",
			Category:    "Integrations, Memory & Security",
			Description: "Search, save, or delete persistent cross-session memories",
			TakesArg:    true,
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handleMemory(sess, args)
				return false, ""
			},
		},
		{
			Name:        "security",
			Aliases:     []string{"duel"},
			Usage:       "/security [target_url]",
			Category:    "Integrations, Memory & Security",
			Description: "Run Red-Team vs White-Team Security Duel",
			TakesArg:    true,
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handleSecurity(ctx, sess, args)
				return false, ""
			},
		},
		{
			Name:        "watchdog",
			Usage:       "/watchdog",
			Category:    "Integrations, Memory & Security",
			Description: "Run workspace health checks and syntax diagnostics",
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handleWatchdog(ctx, sess)
				return false, ""
			},
		},
		{
			Name:        "tools",
			Usage:       "/tools [delete <name>]",
			Category:    "Integrations, Memory & Security",
			Description: "List or delete synthesized custom tools",
			TakesArg:    true,
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handleTools(sess, args)
				return false, ""
			},
		},
		{
			Name:        "web",
			Usage:       "/web <query>",
			Category:    "Integrations, Memory & Security",
			Description: "Search the live web and analyze online documentation",
			TakesArg:    true,
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				q := strings.TrimSpace(args)
				if q == "" {
					PrintWarn("Usage: /web <query>")
					return false, ""
				}
				return false, "[WEB RESEARCH] Use the web_search and read_url tools to research: " + q
			},
		},
		{
			Name:        "browser",
			Usage:       "/browser <url>",
			Category:    "Integrations, Memory & Security",
			Description: "Navigate URL using headless Chrome & SOM vision",
			TakesArg:    true,
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handleBrowser(ctx, sess, args)
				return false, ""
			},
		},

		// Diagnostics & System
		{
			Name:        "budget",
			Aliases:     []string{"price"},
			Usage:       "/budget",
			Category:    "Diagnostics & System",
			Description: "Display token & USD cost breakdown (alias: /price)",
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handleUsage(sess)
				return false, ""
			},
		},
		{
			Name:        "usage",
			Usage:       "/usage",
			Category:    "Diagnostics & System",
			Description: "Display token ledger and estimated costs",
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handleUsage(sess)
				return false, ""
			},
		},
		{
			Name:        "context",
			Usage:       "/context",
			Category:    "Diagnostics & System",
			Description: "Display context window usage progress bar",
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handleContext(sess)
				return false, ""
			},
		},
		{
			Name:         "trace",
			Usage:        "/trace [expand|toggle]",
			Category:     "Diagnostics & System",
			Description:  "Expand or toggle compact tool execution trace",
			TakesArg:     true,
			ArgCompleter: staticArgCompleter("trace", [][2]string{{"expand", "Show last turn tool trace"}, {"toggle", "Toggle compact vs verbose trace"}}),
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handleTrace(sess, args)
				return false, ""
			},
		},
		{
			Name:        "settings",
			Usage:       "/settings",
			Category:    "Diagnostics & System",
			Description: "Display all runtime configuration settings",
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handleSettings(sess, "settings", "")
				return false, ""
			},
		},
		{
			Name:         "set",
			Usage:        "/set <key> <value>",
			Category:     "Diagnostics & System",
			Description:  "Update a runtime setting value",
			TakesArg:     true,
			ArgCompleter: completeSettingKeys,
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handleSettings(sess, "set", args)
				return false, ""
			},
		},
		{
			Name:         "update",
			Usage:        "/update [check|apply|list|rollback|unpin]",
			Category:     "Diagnostics & System",
			Description:  "Check, apply, list releases, rollback, or unpin Unjess",
			TakesArg:     true,
			ArgCompleter: staticArgCompleter("update", [][2]string{{"check", "Check for newer release"}, {"apply", "Download and apply update"}, {"list", "List available daemon releases"}, {"rollback", "Revert to older version or backup"}, {"unpin", "Clear pinned version"}}),
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handleUpdate(sess, args)
				return false, ""
			},
		},
		{
			Name:         "rollback",
			Usage:        "/rollback [version|--backup|list] [--no-pin]",
			Category:     "Diagnostics & System",
			Description:  "List releases or rollback Unjess via daemon API",
			TakesArg:     true,
			ArgCompleter: staticArgCompleter("rollback", [][2]string{{"list", "List available releases"}, {"--backup", "Restore cached local backup"}, {"--no-pin", "Keep auto-update prompts enabled"}}),
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handleRollback(sess, args)
				return false, ""
			},
		},
		{
			Name:        "attach",
			Usage:       "/attach <filepath>",
			Category:    "Diagnostics & System",
			Description: "Attach file to next agent turn",
			TakesArg:    true,
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handleAttach(sess, false, args)
				return false, ""
			},
		},
		{
			Name:        "image",
			Usage:       "/image <filepath>",
			Category:    "Diagnostics & System",
			Description: "Attach image to next agent turn",
			TakesArg:    true,
			Handler: func(ctx context.Context, sess *CommandSession, args string) (bool, string) {
				handleAttach(sess, true, args)
				return false, ""
			},
		},
	}
}

// LookupCommandSpec resolves a command name or alias (case-insensitive, without leading "/").
func LookupCommandSpec(name string) (*CommandSpec, bool) {
	target := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(name), "/"))
	if target == "" {
		return nil, false
	}
	for i := range commandSpecs {
		spec := &commandSpecs[i]
		if spec.Name == target {
			return spec, true
		}
		for _, alias := range spec.Aliases {
			if alias == target {
				return spec, true
			}
		}
	}
	return nil, false
}

// AllCommandNames returns all canonical command names and aliases with a leading "/".
func AllCommandNames() []string {
	var names []string
	for _, spec := range commandSpecs {
		names = append(names, "/"+spec.Name)
		for _, alias := range spec.Aliases {
			names = append(names, "/"+alias)
		}
	}
	return names
}

// SuggestSlashCommands suggests closest commands when an unknown /command is entered.
func SuggestSlashCommands(cmdName string, maxResults int) []string {
	q := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(cmdName), "/"))
	if q == "" {
		return nil
	}
	var cands []string
	for _, spec := range commandSpecs {
		cands = append(cands, spec.Name)
		cands = append(cands, spec.Aliases...)
	}
	matches := SuggestClosest(q, cands, maxResults)
	out := make([]string, 0, len(matches))
	seen := make(map[string]bool)
	for _, m := range matches {
		if spec, ok := LookupCommandSpec(m.Candidate); ok {
			label := "/" + spec.Name
			if !seen[label] {
				seen[label] = true
				out = append(out, label)
			}
		}
	}
	return out
}

// CompleteInput returns live autocomplete items for an input line starting with "/".
// Before whitespace: matches commandSpecs names/aliases.
// After whitespace: dispatches to the matching CommandSpec's ArgCompleter.
func CompleteInput(sess *CommandSession, line string) []CompletionItem {
	if !strings.HasPrefix(line, "/") {
		return nil
	}
	body := strings.TrimPrefix(line, "/")

	// Argument completion mode once whitespace is present.
	if idx := strings.IndexAny(body, " \t"); idx != -1 {
		cmdName := strings.ToLower(strings.TrimSpace(body[:idx]))
		argPrefix := strings.TrimLeft(body[idx+1:], " \t")
		spec, ok := LookupCommandSpec(cmdName)
		if !ok || spec.ArgCompleter == nil {
			return nil
		}
		return spec.ArgCompleter(sess, argPrefix)
	}

	// Slash command name completion mode.
	query := strings.ToLower(strings.TrimSpace(body))
	type scoredSpec struct {
		spec  CommandSpec
		score int
	}
	var matches []scoredSpec
	for _, spec := range commandSpecs {
		best := 0
		ok := false
		if query == "" {
			best = 1
			ok = true
		} else {
			if s, m := FuzzyScore(query, spec.Name); m {
				best = s + 50
				ok = true
			}
			for _, alias := range spec.Aliases {
				if s, m := FuzzyScore(query, alias); m && s+30 > best {
					best = s + 30
					ok = true
				}
			}
		}
		if ok {
			matches = append(matches, scoredSpec{spec: spec, score: best})
		}
	}

	sort.Slice(matches, func(i, j int) bool {
		if matches[i].score != matches[j].score {
			return matches[i].score > matches[j].score
		}
		return matches[i].spec.Name < matches[j].spec.Name
	})

	items := make([]CompletionItem, 0, len(matches))
	for _, ms := range matches {
		spec := ms.spec
		label := "/" + spec.Name
		if len(spec.Aliases) > 0 {
			label = fmt.Sprintf("/%s (%s)", spec.Name, "/"+strings.Join(spec.Aliases, ", /"))
		}
		insert := "/" + spec.Name
		if spec.TakesArg && spec.ArgCompleter != nil {
			insert += " "
		}
		items = append(items, CompletionItem{
			Label:      label,
			InsertText: insert,
			Desc:       spec.Description,
		})
	}
	return items
}

func completeModels(sess *CommandSession, argPrefix string) []CompletionItem {
	if sess == nil {
		return nil
	}
	cat := sess.ensureCatalog()
	cat.RefreshIfStale(sess.Settings)
	return BuildModelCompletions(cat.Entries(sess.Settings), sess, argPrefix)
}

func completeSkills(sess *CommandSession, argPrefix string) []CompletionItem {
	q := strings.ToLower(strings.TrimSpace(argPrefix))
	var items []CompletionItem
	builtins := [][2]string{
		{"list", "List installed global and workspace skills"},
		{"install", "Install skill package from GitHub URL"},
		{"delete", "Delete an installed skill"},
	}
	for _, b := range builtins {
		if q == "" || strings.HasPrefix(b[0], q) {
			items = append(items, CompletionItem{
				Label:      b[0],
				InsertText: "/skill " + b[0],
				Desc:       b[1],
				Group:      "Subcommands",
			})
		}
	}
	ws := ""
	if sess != nil {
		ws = sess.Workspace
	}
	for _, sk := range skills.DiscoverSkills(ws) {
		if q == "" || func() bool { _, ok := FuzzyScore(q, sk.Name); return ok }() {
			items = append(items, CompletionItem{
				Label:      sk.Name,
				InsertText: "/skill " + sk.Name,
				Desc:       TruncateRunes(sk.Description, 60),
				Group:      "Installed Skills",
			})
		}
	}
	return items
}

func completeConversationIDs(cmd string) func(sess *CommandSession, argPrefix string) []CompletionItem {
	return func(sess *CommandSession, argPrefix string) []CompletionItem {
		if sess == nil || sess.HM == nil {
			return nil
		}
		state := sess.HM.GetFullStatePayload()
		convsRaw, _ := state["conversations"].([]any)
		q := strings.ToLower(strings.TrimSpace(argPrefix))
		var items []CompletionItem
		for _, c := range convsRaw {
			cm, ok := c.(map[string]any)
			if !ok {
				continue
			}
			id := fmt.Sprint(cm["id"])
			title := fmt.Sprint(cm["title"])
			if q == "" || strings.Contains(strings.ToLower(id), q) || strings.Contains(strings.ToLower(title), q) {
				items = append(items, CompletionItem{
					Label:      TruncateRunes(id, 18),
					InsertText: "/" + cmd + " " + id,
					Desc:       TruncateRunes(title, 50),
				})
			}
		}
		return items
	}
}

func completeSettingKeys(sess *CommandSession, argPrefix string) []CompletionItem {
	var s *config.Settings
	if sess != nil {
		s = sess.Settings
	}
	if s == nil {
		s = config.NewDefaultSettings()
	}
	dict := config.SerializeSettingsDict(s)
	keys := make([]string, 0, len(dict))
	for k := range dict {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	q := strings.ToLower(strings.TrimSpace(argPrefix))
	var items []CompletionItem
	for _, k := range keys {
		if q == "" || strings.Contains(strings.ToLower(k), q) {
			items = append(items, CompletionItem{
				Label:      k,
				InsertText: "/set " + k + " ",
				Desc:       "Setting key",
			})
		}
	}
	return items
}

func staticArgCompleter(cmd string, opts [][2]string) func(sess *CommandSession, argPrefix string) []CompletionItem {
	return func(sess *CommandSession, argPrefix string) []CompletionItem {
		q := strings.ToLower(strings.TrimSpace(argPrefix))
		var items []CompletionItem
		for _, opt := range opts {
			if q == "" || strings.HasPrefix(strings.ToLower(opt[0]), q) || strings.Contains(strings.ToLower(opt[0]), q) {
				items = append(items, CompletionItem{
					Label:      opt[0],
					InsertText: "/" + cmd + " " + opt[0],
					Desc:       opt[1],
				})
			}
		}
		return items
	}
}

func printHelp() {
	fmt.Println()
	fmt.Printf("%s%sUnjess Go CLI - Slash Commands & Shortcuts%s\n", ColorBold, ColorAccent, ColorReset)

	byCat := make(map[string][]CommandSpec)
	for _, spec := range commandSpecs {
		byCat[spec.Category] = append(byCat[spec.Category], spec)
	}

	for _, cat := range categoryOrder {
		specs := byCat[cat]
		if len(specs) == 0 {
			continue
		}
		fmt.Printf("\n%s%s%s:%s\n", ColorBold, ColorWhite, cat, ColorReset)
		for _, spec := range specs {
			label := spec.Usage
			if len(spec.Aliases) > 0 && !strings.Contains(label, spec.Aliases[0]) {
				label = fmt.Sprintf("%s (/%s)", label, strings.Join(spec.Aliases, ", /"))
			}
			pad := maxInt(1, 34-DisplayWidth(label))
			fmt.Printf("  %s%s%s%s%s %s\n", ColorBold, ColorCyanBright, label, ColorReset, strings.Repeat(" ", pad), spec.Description)
		}
	}

	fmt.Printf("\n%s%sKeyboard Shortcuts:%s\n", ColorBold, ColorWhite, ColorReset)
	fmt.Printf("  %s/%s                            Open instant slash command autocomplete popup\n", ColorCyanBright, ColorReset)
	fmt.Printf("  %s/model <query>%s               Live model autocomplete (starred & provider groups)\n", ColorCyanBright, ColorReset)
	fmt.Printf("  %sTab / Shift+Tab / ↑↓%s         Cycle suggestions or browse command history\n", ColorCyanBright, ColorReset)
	fmt.Printf("  %sCtrl+A/E, Ctrl+W/U/K%s         Jump line start/end, delete word/line\n", ColorCyanBright, ColorReset)
	fmt.Printf("  %sEnter%s                        Send prompt turn (multiline paste supported)\n", ColorCyanBright, ColorReset)
	fmt.Printf("  %s\\ at line end%s                Continue typing multiline prompt\n", ColorCyanBright, ColorReset)
	fmt.Printf("  %s!<command>%s                   Fast shell command escape (e.g. !git diff)\n", ColorCyanBright, ColorReset)
	fmt.Printf("  %sCtrl+O%s                       Immediately toggle/expand compact execution trace\n", ColorCyanBright, ColorReset)
	fmt.Printf("  %sCtrl+C%s                       Abort active turn / press twice to quit\n", ColorCyanBright, ColorReset)
	fmt.Println()
}
