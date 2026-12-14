package tools

import (
	"strings"
	"unjess-daemon/internal/frontier"
)

// CoreToolDefinitions returns JSON Schema definitions for all core tools.
func CoreToolDefinitions() []map[string]any {
	defs := []map[string]any{
		{
			"type":        "function",
			"name":        "read_file",
			"description": "Read text file contents from the workspace sandbox with optional 1-indexed line ranges, or view an image file (.png, .jpg, .jpeg, .webp, .gif). Do NOT re-read a file you just edited with edit_file or write_file to verify — the edit tool would have returned an error if the change failed.",
			"function": map[string]any{
				"name":        "read_file",
				"description": "Read text file contents from the workspace sandbox with optional 1-indexed line ranges, or view an image file (.png, .jpg, .jpeg, .webp, .gif). Do NOT re-read a file you just edited with edit_file or write_file to verify — the edit tool would have returned an error if the change failed.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"path": map[string]any{
							"type":        "string",
							"description": "Path to the file relative to the workspace root (or image file path).",
						},
						"start_line": map[string]any{
							"type":        "integer",
							"description": "Optional 1-indexed start line (inclusive).",
						},
						"end_line": map[string]any{
							"type":        "integer",
							"description": "Optional 1-indexed end line (inclusive).",
						},
					},
					"required": []string{"path"},
				},
			},
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path": map[string]any{
						"type":        "string",
						"description": "Path to the file relative to the workspace root (or image file path).",
					},
					"start_line": map[string]any{
						"type":        "integer",
						"description": "Optional 1-indexed start line (inclusive).",
					},
					"end_line": map[string]any{
						"type":        "integer",
						"description": "Optional 1-indexed end line (inclusive).",
					},
				},
				"required": []string{"path"},
			},
		},
		{
			"type":        "function",
			"name":        "view_image",
			"description": "View and inspect one or more local image files (.jpg, .jpeg, .png, .webp, .gif, .bmp) on disk using your multimodal Vision input. Pass 'path' for a single image or 'paths' (array of file paths) to inspect up to 6 images in a single turn.",
			"function": map[string]any{
				"name":        "view_image",
				"description": "View and inspect one or more local image files (.jpg, .jpeg, .png, .webp, .gif, .bmp) on disk using your multimodal Vision input. Pass 'path' for a single image or 'paths' (array of file paths) to inspect up to 6 images in a single turn.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"path": map[string]any{
							"type":        "string",
							"description": "Path to an image file (relative to workspace root or absolute path on disk).",
						},
						"paths": map[string]any{
							"type":        "array",
							"description": "Optional array of multiple image file paths to view and compare simultaneously (up to 6 images).",
							"items": map[string]any{
								"type": "string",
							},
						},
					},
				},
			},
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path": map[string]any{
						"type":        "string",
						"description": "Path to an image file (relative to workspace root or absolute path on disk).",
					},
					"paths": map[string]any{
						"type":        "array",
						"description": "Optional array of multiple image file paths to view and compare simultaneously (up to 6 images).",
						"items": map[string]any{
							"type": "string",
						},
					},
				},
			},
		},
		{
			"type":        "function",
			"name":        "write_file",
			"description": "Create a new file or completely overwrite an existing file inside the workspace. ALWAYS prefer edit_file for modifying existing files. You must read an existing file with read_file before overwriting it.",
			"function": map[string]any{
				"name":        "write_file",
				"description": "Create a new file or completely overwrite an existing file inside the workspace. ALWAYS prefer edit_file for modifying existing files. You must read an existing file with read_file before overwriting it.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"path": map[string]any{
							"type":        "string",
							"description": "Path to the file relative to the workspace root.",
						},
						"content": map[string]any{
							"type":        "string",
							"description": "Full UTF-8 content to write into the file.",
						},
					},
					"required": []string{"path", "content"},
				},
			},
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path": map[string]any{
						"type":        "string",
						"description": "Path to the file relative to the workspace root.",
					},
					"content": map[string]any{
						"type":        "string",
						"description": "Full UTF-8 content to write into the file.",
					},
				},
				"required": []string{"path", "content"},
			},
		},
		{
			"type":        "function",
			"name":        "edit_file",
			"description": "Performs exact string replacement in a file. You must read the file with read_file in this conversation before editing. Keep old_string minimal (usually 1-4 lines, only enough surrounding context to be unique in the file). Never include the read_file line-number prefix (e.g. '12: ') in old_string or new_string. Use replace_all: true to replace every occurrence.",
			"function": map[string]any{
				"name":        "edit_file",
				"description": "Performs exact string replacement in a file. You must read the file with read_file in this conversation before editing. Keep old_string minimal (usually 1-4 lines, only enough surrounding context to be unique in the file). Never include the read_file line-number prefix (e.g. '12: ') in old_string or new_string. Use replace_all: true to replace every occurrence.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"path": map[string]any{
							"type":        "string",
							"description": "Path to the file relative to the workspace root.",
						},
						"old_string": map[string]any{
							"type":        "string",
							"description": "Exact target string or code block to find and replace (without read_file line-number prefixes).",
						},
						"new_string": map[string]any{
							"type":        "string",
							"description": "Replacement string or code block (must be different from old_string).",
						},
						"replace_all": map[string]any{
							"type":        "boolean",
							"description": "Optional: replace all occurrences of old_string in the file (default false).",
						},
					},
					"required": []string{"path", "old_string", "new_string"},
				},
			},
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path": map[string]any{
						"type":        "string",
						"description": "Path to the file relative to the workspace root.",
					},
					"old_string": map[string]any{
						"type":        "string",
						"description": "Exact target string or code block to find and replace (without read_file line-number prefixes).",
					},
					"new_string": map[string]any{
						"type":        "string",
						"description": "Replacement string or code block (must be different from old_string).",
					},
					"replace_all": map[string]any{
						"type":        "boolean",
						"description": "Optional: replace all occurrences of old_string in the file (default false).",
					},
				},
				"required": []string{"path", "old_string", "new_string"},
			},
		},
		{
			"type":        "function",
			"name":        "list_dir",
			"description": "List directory contents including file sizes and subdirectories.",
			"function": map[string]any{
				"name":        "list_dir",
				"description": "List directory contents including file sizes and subdirectories.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"path": map[string]any{
							"type":        "string",
							"description": "Relative directory path (defaults to '.' for workspace root).",
						},
					},
				},
			},
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path": map[string]any{
						"type":        "string",
						"description": "Relative directory path (defaults to '.' for workspace root).",
					},
				},
			},
		},
		{
			"type":        "function",
			"name":        "grep_search",
			"description": "Search for a text pattern or regex across workspace files.",
			"function": map[string]any{
				"name":        "grep_search",
				"description": "Search for a text pattern or regex across workspace files.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"pattern": map[string]any{
							"type":        "string",
							"description": "Search pattern or regex to search for.",
						},
						"path": map[string]any{
							"type":        "string",
							"description": "Optional subdirectory or file to restrict search to.",
						},
					},
					"required": []string{"pattern"},
				},
			},
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"pattern": map[string]any{
						"type":        "string",
						"description": "Search pattern or regex to search for.",
					},
					"path": map[string]any{
						"type":        "string",
						"description": "Optional subdirectory or file to restrict search to.",
					},
				},
				"required": []string{"pattern"},
			},
		},
		{
			"type":        "function",
			"name":        "find_by_name",
			"description": "Find files matching a glob pattern (e.g. '*.go', 'config.*') in the workspace.",
			"function": map[string]any{
				"name":        "find_by_name",
				"description": "Find files matching a glob pattern (e.g. '*.go', 'config.*') in the workspace.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"pattern": map[string]any{
							"type":        "string",
							"description": "File name pattern or glob to find.",
						},
					},
					"required": []string{"pattern"},
				},
			},
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"pattern": map[string]any{
						"type":        "string",
						"description": "File name pattern or glob to find.",
					},
				},
				"required": []string{"pattern"},
			},
		},
		{
			"type":        "function",
			"name":        "run_command",
			"description": "Execute a shell command inside the workspace directory. Commands are cheap to run and their errors are informative: run the straightforward command rather than perfecting it mentally first, and adjust from what it prints. Do not use run_command for file reading/editing/searching when read_file, edit_file, write_file, grep_search, or find_by_name can do the job. Do not sleep between commands or poll in a sleep loop — diagnose the root cause.",
			"function": map[string]any{
				"name":        "run_command",
				"description": "Execute a shell command inside the workspace directory. Commands are cheap to run and their errors are informative: run the straightforward command rather than perfecting it mentally first, and adjust from what it prints. Do not use run_command for file reading/editing/searching when read_file, edit_file, write_file, grep_search, or find_by_name can do the job. Do not sleep between commands or poll in a sleep loop — diagnose the root cause.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"command": map[string]any{
							"type":        "string",
							"description": "The command string to execute.",
						},
						"cwd": map[string]any{
							"type":        "string",
							"description": "Optional relative working directory within the workspace.",
						},
						"timeout_seconds": map[string]any{
							"type":        "integer",
							"description": "Optional timeout in seconds for long builds/tests (default 120s, up to 1800s).",
						},
						"is_background": map[string]any{
							"type":        "boolean",
							"description": "Optional. If true, runs asynchronously in background and returns task_id immediately.",
						},
					},
					"required": []string{"command"},
				},
			},
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"command": map[string]any{
						"type":        "string",
						"description": "The command string to execute.",
					},
					"cwd": map[string]any{
						"type":        "string",
						"description": "Optional relative working directory within the workspace.",
					},
					"timeout_seconds": map[string]any{
						"type":        "integer",
						"description": "Optional timeout in seconds for long builds/tests (default 120s, up to 1800s).",
					},
					"is_background": map[string]any{
						"type":        "boolean",
						"description": "Optional. If true, runs asynchronously in background and returns task_id immediately.",
					},
				},
				"required": []string{"command"},
			},
		},
		{
			"type":        "function",
			"name":        "start_task",
			"description": "Start a long-running process in the background (asynchronous execution) and return immediately with a task_id.",
			"function": map[string]any{
				"name":        "start_task",
				"description": "Start a long-running process in the background (asynchronous execution) and return immediately with a task_id.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"command": map[string]any{
							"type":        "string",
							"description": "The command string to execute in the background.",
						},
						"cwd": map[string]any{
							"type":        "string",
							"description": "Optional relative working directory within the workspace.",
						},
					},
					"required": []string{"command"},
				},
			},
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"command": map[string]any{
						"type":        "string",
						"description": "The command string to execute in the background.",
					},
					"cwd": map[string]any{
						"type":        "string",
						"description": "Optional relative working directory within the workspace.",
					},
				},
				"required": []string{"command"},
			},
		},
		{
			"type":        "function",
			"name":        "poll_task",
			"description": "Check the status, running state, exit code, and recent log output of a background task.",
			"function": map[string]any{
				"name":        "poll_task",
				"description": "Check the status, running state, exit code, and recent log output of a background task.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"task_id": map[string]any{
							"type":        "string",
							"description": "The task_id returned by start_task or run_command (with is_background: true).",
						},
					},
					"required": []string{"task_id"},
				},
			},
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"task_id": map[string]any{
						"type":        "string",
						"description": "The task_id returned by start_task or run_command (with is_background: true).",
					},
				},
				"required": []string{"task_id"},
			},
		},
		{
			"type":        "function",
			"name":        "cancel_task",
			"description": "Terminate a running background task process.",
			"function": map[string]any{
				"name":        "cancel_task",
				"description": "Terminate a running background task process.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"task_id": map[string]any{
							"type":        "string",
							"description": "The task_id to terminate.",
						},
					},
					"required": []string{"task_id"},
				},
			},
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"task_id": map[string]any{
						"type":        "string",
						"description": "The task_id to terminate.",
					},
				},
				"required": []string{"task_id"},
			},
		},
		{
			"type":        "function",
			"name":        "git_status",
			"description": "Check current git branch, dirty status, and changed files.",
			"function": map[string]any{
				"name":        "git_status",
				"description": "Check current git branch, dirty status, and changed files.",
				"parameters": map[string]any{
					"type":       "object",
					"properties": map[string]any{},
				},
			},
			"parameters": map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			"type":        "function",
			"name":        "git_diff",
			"description": "Show uncommitted git diff against HEAD in the workspace.",
			"function": map[string]any{
				"name":        "git_diff",
				"description": "Show uncommitted git diff against HEAD in the workspace.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"path": map[string]any{
							"type":        "string",
							"description": "Optional specific file path to inspect.",
						},
					},
				},
			},
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path": map[string]any{
						"type":        "string",
						"description": "Optional specific file path to inspect.",
					},
				},
			},
		},
		{
			"type":        "function",
			"name":        "invoke_subagent",
			"description": "Spawn one or more specialized subagents concurrently in parallel goroutines ('research' for fast read-only codebase exploration, 'coder' for targeted implementation, 'tester' for independent test/build verification). Subagents cannot see your conversation — make every subagent prompt self-contained with exact file paths, line numbers, and what 'done' looks like.",
			"function": map[string]any{
				"name":        "invoke_subagent",
				"description": "Spawn one or more specialized subagents concurrently in parallel goroutines ('research' for fast read-only codebase exploration, 'coder' for targeted implementation, 'tester' for independent test/build verification). Subagents cannot see your conversation — make every subagent prompt self-contained with exact file paths, line numbers, and what 'done' looks like.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"subagents": map[string]any{
							"type":        "array",
							"description": "List of specialized subagents to spawn concurrently.",
							"items": map[string]any{
								"type": "object",
								"properties": map[string]any{
									"role": map[string]any{
										"type":        "string",
										"description": "A 2-5 word description of the subagent's role, e.g. 'Go HTTP API Server Engineer', 'Frontend UI Engineer', 'Database Debugger'.",
									},
									"prompt": map[string]any{
										"type":        "string",
										"description": "A clear, actionable task description for the subagent. Be specific about what files to inspect/edit and what to return.",
									},
									"model": map[string]any{
										"type":        "string",
										"description": "Optional model override or 'inherit' (default uses the active model).",
									},
									"type_name": map[string]any{
										"type":        "string",
										"description": "Subagent type ('self', 'research', 'coder', 'tester'). Defaults to 'self'.",
									},
									"max_turns": map[string]any{
										"type":        "integer",
										"description": "Optional maximum turns/iterations allocated to this subagent (defaults to 300). Set higher for complex building/refactoring tasks.",
									},
								},
								"required": []string{"role", "prompt"},
							},
						},
						"ask_user": map[string]any{
							"type":        "boolean",
							"description": "Set to true when the user asks to choose/approve the model(s) for the subagents before spawning, or when you want the user to pick models in the UI.",
						},
					},
					"required": []string{"subagents"},
				},
			},
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"subagents": map[string]any{
						"type":        "array",
						"description": "List of specialized subagents to spawn concurrently.",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"role": map[string]any{
									"type":        "string",
									"description": "A 2-5 word description of the subagent's role, e.g. 'Go HTTP API Server Engineer', 'Frontend UI Engineer', 'Database Debugger'.",
								},
								"prompt": map[string]any{
									"type":        "string",
									"description": "A clear, actionable task description for the subagent. Be specific about what files to inspect/edit and what to return.",
								},
								"model": map[string]any{
									"type":        "string",
									"description": "Optional model override or 'inherit' (default uses the active model).",
								},
								"type_name": map[string]any{
									"type":        "string",
									"description": "Subagent type ('self', 'research', 'coder', 'tester'). Defaults to 'self'.",
								},
								"max_turns": map[string]any{
									"type":        "integer",
									"description": "Optional maximum turns/iterations allocated to this subagent (defaults to 300). Set higher for complex building/refactoring tasks.",
								},
							},
							"required": []string{"role", "prompt"},
						},
					},
					"ask_user": map[string]any{
						"type":        "boolean",
						"description": "Set to true when the user asks to choose/approve the model(s) for the subagents before spawning, or when you want the user to pick models in the UI.",
					},
				},
				"required": []string{"subagents"},
			},
		},
		{
			"type":        "function",
			"name":        "memory_save",
			"description": "Save a persistent memory (user preferences, project architecture, important facts, or decisions) to ~/.unjess/memory/memories.json. Defaults to the active workspace so project notes stay isolated; pass scope='global' only for user-wide preferences.",
			"function": map[string]any{
				"name":        "memory_save",
				"description": "Save a persistent memory (user preferences, project architecture, important facts, or decisions) to ~/.unjess/memory/memories.json. Defaults to the active workspace so project notes stay isolated; pass scope='global' only for user-wide preferences.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"key": map[string]any{
							"type":        "string",
							"description": "Short identifier or topic key for this memory (e.g. user_stack_preference, project_architecture_notes).",
						},
						"content": map[string]any{
							"type":        "string",
							"description": "Full information or fact to remember across sessions.",
						},
						"category": map[string]any{
							"type":        "string",
							"description": "Category for this memory: 'preference', 'project', 'fact', 'decision', 'architecture'.",
						},
						"scope": map[string]any{
							"type":        "string",
							"description": "Memory scope: 'workspace' (tied strictly to current workspace) or 'global' (applies to all workspaces, use only for user-wide preferences). Default is 'workspace'.",
						},
					},
					"required": []string{"key", "content"},
				},
			},
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"key": map[string]any{
						"type":        "string",
						"description": "Short identifier or topic key for this memory (e.g. user_stack_preference, project_architecture_notes).",
					},
					"content": map[string]any{
						"type":        "string",
						"description": "Full information or fact to remember across sessions.",
					},
					"category": map[string]any{
						"type":        "string",
						"description": "Category for this memory: 'preference', 'project', 'fact', 'decision', 'architecture'.",
					},
					"scope": map[string]any{
						"type":        "string",
						"description": "Memory scope: 'workspace' (tied strictly to current workspace) or 'global' (applies to all workspaces, use only for user-wide preferences). Default is 'workspace'.",
					},
				},
				"required": []string{"key", "content"},
			},
		},
		{
			"type":        "function",
			"name":        "memory_recall",
			"description": "Search and recall persistent cross-session memories from ~/.unjess/memory/memories.json across all past sessions.",
			"function": map[string]any{
				"name":        "memory_recall",
				"description": "Search and recall persistent cross-session memories from ~/.unjess/memory/memories.json across all past sessions.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"query": map[string]any{
							"type":        "string",
							"description": "Search query to filter memories by key, content, category, or tags. Leave empty to list all memories.",
						},
						"category": map[string]any{
							"type":        "string",
							"description": "Optional category filter: 'preference', 'project', 'fact', 'decision', 'architecture'.",
						},
					},
				},
			},
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{
						"type":        "string",
						"description": "Search query to filter memories by key, content, category, or tags. Leave empty to list all memories.",
					},
					"category": map[string]any{
						"type":        "string",
						"description": "Optional category filter: 'preference', 'project', 'fact', 'decision', 'architecture'.",
					},
				},
			},
		},
		{
			"type":        "function",
			"name":        "memory_delete",
			"description": "Delete a persistent memory entry by key or ID.",
			"function": map[string]any{
				"name":        "memory_delete",
				"description": "Delete a persistent memory entry by key or ID.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"key": map[string]any{
							"type":        "string",
							"description": "The key or ID of the memory entry to delete.",
						},
					},
					"required": []string{"key"},
				},
			},
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"key": map[string]any{
						"type":        "string",
						"description": "The key or ID of the memory entry to delete.",
					},
				},
				"required": []string{"key"},
			},
		},
		{
			"type":        "function",
			"name":        "web_search",
			"description": "Search the live web (via DuckDuckGo) for up-to-date information, documentation, libraries, or answers. Returns titles, URLs, and text snippets.",
			"function": map[string]any{
				"name":        "web_search",
				"description": "Search the live web (via DuckDuckGo) for up-to-date information, documentation, libraries, or answers. Returns titles, URLs, and text snippets.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"query": map[string]any{
							"type":        "string",
							"description": "The search query string.",
						},
						"max_results": map[string]any{
							"type":        "integer",
							"description": "Maximum number of search results to return (default: 6).",
						},
					},
					"required": []string{"query"},
				},
			},
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{
						"type":        "string",
						"description": "The search query string.",
					},
					"max_results": map[string]any{
						"type":        "integer",
						"description": "Maximum number of search results to return (default: 6).",
					},
				},
				"required": []string{"query"},
			},
		},
		{
			"type":        "function",
			"name":        "read_url",
			"description": "Fetch and read the text/markdown content of any public web URL (HTTP/HTTPS documentation, articles, APIs, GitHub pages).",
			"function": map[string]any{
				"name":        "read_url",
				"description": "Fetch and read the text/markdown content of any public web URL (HTTP/HTTPS documentation, articles, APIs, GitHub pages).",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"url": map[string]any{
							"type":        "string",
							"description": "The public HTTP or HTTPS web URL to fetch and parse.",
						},
					},
					"required": []string{"url"},
				},
			},
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"url": map[string]any{
						"type":        "string",
						"description": "The public HTTP or HTTPS web URL to fetch and parse.",
					},
				},
				"required": []string{"url"},
			},
		},
		{
			"type":        "function",
			"name":        "mcp_status",
			"description": "Check the live connection status, configured servers, and available tools of all Model Context Protocol (MCP) servers (e.g. rea, filesystem, github, fetch).",
			"function": map[string]any{
				"name":        "mcp_status",
				"description": "Check the live connection status, configured servers, and available tools of all Model Context Protocol (MCP) servers (e.g. rea, filesystem, github, fetch).",
				"parameters": map[string]any{
					"type":       "object",
					"properties": map[string]any{},
				},
			},
			"parameters": map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			"type":        "function",
			"name":        "ask_question",
			"description": "Ask the user one or more interactive multiple-choice questions with optional custom text input to clarify requirements, select implementation choices, or resolve ambiguities before taking action.",
			"function": map[string]any{
				"name":        "ask_question",
				"description": "Ask the user one or more interactive multiple-choice questions with optional custom text input to clarify requirements, select implementation choices, or resolve ambiguities before taking action.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"questions": map[string]any{
							"type":        "array",
							"description": "List of interactive questions to present to the user.",
							"items": map[string]any{
								"type": "object",
								"properties": map[string]any{
									"question": map[string]any{
										"type":        "string",
										"description": "The question prompt to display to the user.",
									},
									"options": map[string]any{
										"type":        "array",
										"description": "Selectable choices for the user (at least 2 choices).",
										"items": map[string]any{
											"type": "string",
										},
									},
									"is_multi_select": map[string]any{
										"type":        "boolean",
										"description": "Set to true to allow multiple choices to be selected.",
									},
								},
								"required": []string{"question", "options"},
							},
						},
					},
					"required": []string{"questions"},
				},
			},
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"questions": map[string]any{
						"type":        "array",
						"description": "List of interactive questions to present to the user.",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"question": map[string]any{
									"type":        "string",
									"description": "The question prompt to display to the user.",
								},
								"options": map[string]any{
									"type":        "array",
									"description": "Selectable choices for the user (at least 2 choices).",
									"items": map[string]any{
										"type": "string",
									},
								},
								"is_multi_select": map[string]any{
									"type":        "boolean",
									"description": "Set to true to allow multiple choices to be selected.",
								},
							},
							"required": []string{"question", "options"},
						},
					},
				},
				"required": []string{"questions"},
			},
		},
		{
			"type":        "function",
			"name":        "propose_plan",
			"description": "Propose an architectural or implementation plan to the user for formal approval before making code modifications or in Plan mode. Automatically generates or updates PLAN.md in the workspace and pauses until approved or given feedback.",
			"function": map[string]any{
				"name":        "propose_plan",
				"description": "Propose an architectural or implementation plan to the user for formal approval before making code modifications or in Plan mode. Automatically generates or updates PLAN.md in the workspace and pauses until approved or given feedback.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"title": map[string]any{
							"type":        "string",
							"description": "Descriptive title for the implementation plan.",
						},
						"summary": map[string]any{
							"type":        "string",
							"description": "Executive summary of the proposed solution and architecture.",
						},
						"steps": map[string]any{
							"type":        "array",
							"description": "Numbered or sequenced action steps to be executed.",
							"items": map[string]any{
								"type": "string",
							},
						},
						"open_questions": map[string]any{
							"type":        "array",
							"description": "Optional open questions or risks for the user's attention.",
							"items": map[string]any{
								"type": "string",
							},
						},
					},
					"required": []string{"title", "summary", "steps"},
				},
			},
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"title": map[string]any{
						"type":        "string",
						"description": "Descriptive title for the implementation plan.",
					},
					"summary": map[string]any{
						"type":        "string",
						"description": "Executive summary of the proposed solution and architecture.",
					},
					"steps": map[string]any{
						"type":        "array",
						"description": "Numbered or sequenced action steps to be executed.",
						"items": map[string]any{
							"type": "string",
						},
					},
					"open_questions": map[string]any{
						"type":        "array",
						"description": "Optional open questions or risks for the user's attention.",
						"items": map[string]any{
							"type": "string",
						},
					},
				},
				"required": []string{"title", "summary", "steps"},
			},
		},
		{
			"type":        "function",
			"name":        "render_ui_widget",
			"description": "Render an interactive HTML/CSS/SVG/JS visual widget or rich formatted UI card directly inside the chat feed (tables, dashboards, charts, comparisons, diagrams, or styled documents). Rendered safely inside a sandboxed dark-theme iframe.",
			"function": map[string]any{
				"name":        "render_ui_widget",
				"description": "Render an interactive HTML/CSS/SVG/JS visual widget or rich formatted UI card directly inside the chat feed (tables, dashboards, charts, comparisons, diagrams, or styled documents). Rendered safely inside a sandboxed dark-theme iframe.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"title": map[string]any{
							"type":        "string",
							"description": "Short title displayed in the widget card header.",
						},
						"html": map[string]any{
							"type":        "string",
							"description": "Self-contained HTML/CSS/SVG/JS fragment or document to render inside the sandboxed dark-theme widget container.",
						},
						"height": map[string]any{
							"type":        "integer",
							"description": "Optional initial height in pixels (default 320, auto-resizes to fit content).",
						},
					},
					"required": []string{"title", "html"},
				},
			},
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"title": map[string]any{
						"type":        "string",
						"description": "Short title displayed in the widget card header.",
					},
					"html": map[string]any{
						"type":        "string",
						"description": "Self-contained HTML/CSS/SVG/JS fragment or document to render inside the sandboxed dark-theme widget container.",
					},
					"height": map[string]any{
						"type":        "integer",
						"description": "Optional initial height in pixels (default 320, auto-resizes to fit content).",
					},
				},
				"required": []string{"title", "html"},
			},
		},
		{
			"type":        "function",
			"name":        "ast_outline",
			"description": "Extract the structural AST outline (functions, methods, classes, structs, interfaces, and exact start-end line numbers) of a file without reading the entire file.",
			"function": map[string]any{
				"name":        "ast_outline",
				"description": "Extract the structural AST outline (functions, methods, classes, structs, interfaces, and exact start-end line numbers) of a file without reading the entire file.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"path": map[string]any{
							"type":        "string",
							"description": "Path to the source file relative to workspace root.",
						},
					},
					"required": []string{"path"},
				},
			},
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path": map[string]any{
						"type":        "string",
						"description": "Path to the source file relative to workspace root.",
					},
				},
				"required": []string{"path"},
			},
		},
		{
			"type":        "function",
			"name":        "ast_find_callers",
			"description": "Find all definitions and cross-repository call/reference sites of a function, method, struct, or symbol across the workspace.",
			"function": map[string]any{
				"name":        "ast_find_callers",
				"description": "Find all definitions and cross-repository call/reference sites of a function, method, struct, or symbol across the workspace.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"symbol": map[string]any{
							"type":        "string",
							"description": "Symbol name, function name, method name, or identifier to find across the workspace.",
						},
					},
					"required": []string{"symbol"},
				},
			},
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"symbol": map[string]any{
						"type":        "string",
						"description": "Symbol name, function name, method name, or identifier to find across the workspace.",
					},
				},
				"required": []string{"symbol"},
			},
		},
		{
			"type":        "function",
			"name":        "ast_edit_symbol",
			"description": "AST-native refactoring: replace an entire function, method, struct, or class by its symbol name (immune to whitespace or line-number shifts) and automatically check cross-repo callers and linter status.",
			"function": map[string]any{
				"name":        "ast_edit_symbol",
				"description": "AST-native refactoring: replace an entire function, method, struct, or class by its symbol name (immune to whitespace or line-number shifts) and automatically check cross-repo callers and linter status.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"path": map[string]any{
							"type":        "string",
							"description": "Path to the source file relative to workspace root.",
						},
						"symbol": map[string]any{
							"type":        "string",
							"description": "Symbol name of the function, method, class, or struct to replace.",
						},
						"new_code": map[string]any{
							"type":        "string",
							"description": "New replacement code block for the target symbol.",
						},
					},
					"required": []string{"path", "symbol", "new_code"},
				},
			},
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path": map[string]any{
						"type":        "string",
						"description": "Path to the source file relative to workspace root.",
					},
					"symbol": map[string]any{
						"type":        "string",
						"description": "Symbol name of the function, method, class, or struct to replace.",
					},
					"new_code": map[string]any{
						"type":        "string",
						"description": "New replacement code block for the target symbol.",
					},
				},
				"required": []string{"path", "symbol", "new_code"},
			},
		},
		{
			"type":        "function",
			"name":        "ast_rename_symbol",
			"description": "Rename a function, type, or identifier across all source files in the repository using word-boundary token matching.",
			"function": map[string]any{
				"name":        "ast_rename_symbol",
				"description": "Rename a function, type, or identifier across all source files in the repository using word-boundary token matching.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"old_name": map[string]any{
							"type":        "string",
							"description": "Current identifier/symbol name to replace.",
						},
						"new_name": map[string]any{
							"type":        "string",
							"description": "New identifier/symbol name.",
						},
					},
					"required": []string{"old_name", "new_name"},
				},
			},
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"old_name": map[string]any{
						"type":        "string",
						"description": "Current identifier/symbol name to replace.",
					},
					"new_name": map[string]any{
						"type":        "string",
						"description": "New identifier/symbol name.",
					},
				},
				"required": []string{"old_name", "new_name"},
			},
		},
		{
			"type":        "function",
			"name":        "git_archeology",
			"description": "GraphRAG & Git Archeology: inspect git blame and historical commit messages/diffs for a file line range or symbol to understand WHY code was written.",
			"function": map[string]any{
				"name":        "git_archeology",
				"description": "GraphRAG & Git Archeology: inspect git blame and historical commit messages/diffs for a file line range or symbol to understand WHY code was written.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"path": map[string]any{
							"type":        "string",
							"description": "Path to file relative to workspace root.",
						},
						"query": map[string]any{
							"type":        "string",
							"description": "Optional symbol or commit message search query.",
						},
						"start_line": map[string]any{
							"type":        "integer",
							"description": "Optional start line number.",
						},
						"end_line": map[string]any{
							"type":        "integer",
							"description": "Optional end line number.",
						},
					},
				},
			},
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path": map[string]any{
						"type":        "string",
						"description": "Path to file relative to workspace root.",
					},
					"query": map[string]any{
						"type":        "string",
						"description": "Optional symbol or commit message search query.",
					},
					"start_line": map[string]any{
						"type":        "integer",
						"description": "Optional start line number.",
					},
					"end_line": map[string]any{
						"type":        "integer",
						"description": "Optional end line number.",
					},
				},
			},
		},
		{
			"type":        "function",
			"name":        "debug_trace",
			"description": "Time-Travel / Post-Mortem Debugger: run a failing command or test and capture the full crash stack frames, 15-line source windows, and local variable state at the crash point.",
			"function": map[string]any{
				"name":        "debug_trace",
				"description": "Time-Travel / Post-Mortem Debugger: run a failing command or test and capture the full crash stack frames, 15-line source windows, and local variable state at the crash point.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"command": map[string]any{
							"type":        "string",
							"description": "Command line to execute and inspect for panics, tracebacks, or crashes.",
						},
					},
					"required": []string{"command"},
				},
			},
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"command": map[string]any{
						"type":        "string",
						"description": "Command line to execute and inspect for panics, tracebacks, or crashes.",
					},
				},
				"required": []string{"command"},
			},
		},
		{
			"type":        "function",
			"name":        "synthesize_tool",
			"description": "Self-Evolving Tool Synthesis: write, compile/validate, and dynamically register a new reusable tool (in python, powershell, node, or go) into ~/.unjess/custom_tools/ so you can call it immediately and in future sessions.",
			"function": map[string]any{
				"name":        "synthesize_tool",
				"description": "Self-Evolving Tool Synthesis: write, compile/validate, and dynamically register a new reusable tool (in python, powershell, node, or go) into ~/.unjess/custom_tools/ so you can call it immediately and in future sessions.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"name": map[string]any{
							"type":        "string",
							"description": "Tool identifier name (e.g. generate_proto, docker_health).",
						},
						"description": map[string]any{
							"type":        "string",
							"description": "Description explaining what the tool does and its parameters.",
						},
						"language": map[string]any{
							"type":        "string",
							"description": "Implementation language ('python', 'powershell', 'node', or 'go').",
						},
						"code": map[string]any{
							"type":        "string",
							"description": "Complete source code of the tool script.",
						},
						"parameters": map[string]any{
							"type":        "object",
							"description": "Optional JSON schema describing the tool parameters.",
						},
					},
					"required": []string{"name", "description", "language", "code"},
				},
			},
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name": map[string]any{
						"type":        "string",
						"description": "Tool identifier name (e.g. generate_proto, docker_health).",
					},
					"description": map[string]any{
						"type":        "string",
						"description": "Description explaining what the tool does and its parameters.",
					},
					"language": map[string]any{
						"type":        "string",
						"description": "Implementation language ('python', 'powershell', 'node', or 'go').",
					},
					"code": map[string]any{
						"type":        "string",
						"description": "Complete source code of the tool script.",
					},
					"parameters": map[string]any{
						"type":        "object",
						"description": "Optional JSON schema describing the tool parameters.",
					},
				},
				"required": []string{"name", "description", "language", "code"},
			},
		},
		{
			"type":        "function",
			"name":        "visual_qa_screenshot",
			"description": "Multimodal Visual QA & Image Inspection: render a local HTML file or live URL in headless Chrome/Edge and capture a screenshot, OR load a local image file (.jpg, .jpeg, .png, .webp, .gif) from disk, and attach it to your Vision input.",
			"function": map[string]any{
				"name":        "visual_qa_screenshot",
				"description": "Multimodal Visual QA & Image Inspection: render a local HTML file or live URL in headless Chrome/Edge and capture a screenshot, OR load a local image file (.jpg, .jpeg, .png, .webp, .gif) from disk, and attach it to your Vision input.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"target": map[string]any{
							"type":        "string",
							"description": "Local image file path (.jpg, .png, .webp, .gif), local HTML file path, or HTTP/HTTPS/file URL to render/inspect.",
						},
						"width": map[string]any{
							"type":        "integer",
							"description": "Browser viewport width in pixels (default: 1280).",
						},
						"height": map[string]any{
							"type":        "integer",
							"description": "Browser viewport height in pixels (default: 800).",
						},
					},
					"required": []string{"target"},
				},
			},
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"target": map[string]any{
						"type":        "string",
						"description": "Local image file path (.jpg, .png, .webp, .gif), local HTML file path, or HTTP/HTTPS/file URL to render/inspect.",
					},
					"width": map[string]any{
						"type":        "integer",
						"description": "Browser viewport width in pixels (default: 1280).",
					},
					"height": map[string]any{
						"type":        "integer",
						"description": "Browser viewport height in pixels (default: 800).",
					},
				},
				"required": []string{"target"},
			},
		},
		{
			"type":        "function",
			"name":        "sec_attack_surface",
			"description": "Shadow API & Route Discovery: scan the workspace for all HTTP routes, handlers, middleware, missing auth, CORS wildcards, and spoofable header bypasses.",
			"function": map[string]any{
				"name":        "sec_attack_surface",
				"description": "Shadow API & Route Discovery: scan the workspace for all HTTP routes, handlers, middleware, missing auth, CORS wildcards, and spoofable header bypasses.",
				"parameters": map[string]any{
					"type":       "object",
					"properties": map[string]any{},
				},
			},
			"parameters": map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			"type":        "function",
			"name":        "sec_taint_scan",
			"description": "AST & Data-Flow Taint Analysis: trace untrusted user inputs (req.body, query params, headers) to dangerous sinks (SQLi, Command Injection, Path Traversal, SSRF, XSS).",
			"function": map[string]any{
				"name":        "sec_taint_scan",
				"description": "AST & Data-Flow Taint Analysis: trace untrusted user inputs (req.body, query params, headers) to dangerous sinks (SQLi, Command Injection, Path Traversal, SSRF, XSS).",
				"parameters": map[string]any{
					"type":       "object",
					"properties": map[string]any{},
				},
			},
			"parameters": map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			"type":        "function",
			"name":        "sec_smart_fuzz",
			"description": "LLM-Guided Smart Fuzzer & Microsecond Concurrency Race Tester: fire synchronized microsecond request bursts and adversarial payloads against a target URL to detect race conditions (TOCTOU) and injection flaws.",
			"function": map[string]any{
				"name":        "sec_smart_fuzz",
				"description": "LLM-Guided Smart Fuzzer & Microsecond Concurrency Race Tester: fire synchronized microsecond request bursts and adversarial payloads against a target URL to detect race conditions (TOCTOU) and injection flaws.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"url": map[string]any{
							"type":        "string",
							"description": "Target HTTP/HTTPS URL endpoint to fuzz.",
						},
						"method": map[string]any{
							"type":        "string",
							"description": "HTTP method (e.g. GET, POST, PUT, DELETE). Default: GET.",
						},
						"concurrency": map[string]any{
							"type":        "integer",
							"description": "Number of concurrent synchronized requests (default: 25).",
						},
					},
					"required": []string{"url"},
				},
			},
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"url": map[string]any{
						"type":        "string",
						"description": "Target HTTP/HTTPS URL endpoint to fuzz.",
					},
					"method": map[string]any{
						"type":        "string",
						"description": "HTTP method (e.g. GET, POST, PUT, DELETE). Default: GET.",
					},
					"concurrency": map[string]any{
						"type":        "integer",
						"description": "Number of concurrent synchronized requests (default: 25).",
					},
				},
				"required": []string{"url"},
			},
		},
		{
			"type":        "function",
			"name":        "sec_supply_chain_audit",
			"description": "Supply-Chain & Malicious Dependency Hunter: scan package.json, build.rs, setup.py, go.mod, and scripts for obfuscated base64 payloads, suspicious outbound IPs, and env-var exfiltration.",
			"function": map[string]any{
				"name":        "sec_supply_chain_audit",
				"description": "Supply-Chain & Malicious Dependency Hunter: scan package.json, build.rs, setup.py, go.mod, and scripts for obfuscated base64 payloads, suspicious outbound IPs, and env-var exfiltration.",
				"parameters": map[string]any{
					"type":       "object",
					"properties": map[string]any{},
				},
			},
			"parameters": map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			"type":        "function",
			"name":        "run_security_duel",
			"description": "Execute 'The Duel' (Red Team vs. White Team Security Arena): run a full attack-surface, taint, supply-chain, Red Team PoC exploit & White Team patch/regression-test verification audit.",
			"function": map[string]any{
				"name":        "run_security_duel",
				"description": "Execute 'The Duel' (Red Team vs. White Team Security Arena): run a full attack-surface, taint, supply-chain, Red Team PoC exploit & White Team patch/regression-test verification audit.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"target_url": map[string]any{
							"type":        "string",
							"description": "Optional live target URL for active fuzzing and PoC exploit testing.",
						},
					},
				},
			},
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"target_url": map[string]any{
						"type":        "string",
						"description": "Optional live target URL for active fuzzing and PoC exploit testing.",
					},
				},
			},
		},
		{
			"type":        "function",
			"name":        "speculative_execute",
			"description": "Speculative Multi-Branch Execution: run 2 or more competing implementation strategies concurrently in isolated Shadow Git Worktrees, verify build/tests on each branch, automatically promote the winning branch to the workspace, and discard losing branches.",
			"function": map[string]any{
				"name":        "speculative_execute",
				"description": "Speculative Multi-Branch Execution: run 2 or more competing implementation strategies concurrently in isolated Shadow Git Worktrees, verify build/tests on each branch, automatically promote the winning branch to the workspace, and discard losing branches.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"strategies": map[string]any{
							"type":        "array",
							"description": "List of competing implementation strategies to run concurrently in isolated shadow worktrees.",
							"items": map[string]any{
								"type": "object",
								"properties": map[string]any{
									"name": map[string]any{
										"type":        "string",
										"description": "Name of the strategy.",
									},
									"prompt": map[string]any{
										"type":        "string",
										"description": "Detailed prompt describing the implementation strategy for the shadow worker.",
									},
									"model": map[string]any{
										"type":        "string",
										"description": "Model ID to execute this strategy or 'inherit'.",
									},
								},
								"required": []string{"name", "prompt"},
							},
						},
					},
					"required": []string{"strategies"},
				},
			},
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"strategies": map[string]any{
						"type":        "array",
						"description": "List of competing implementation strategies to run concurrently in isolated shadow worktrees.",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"name": map[string]any{
									"type":        "string",
									"description": "Name of the strategy.",
								},
								"prompt": map[string]any{
									"type":        "string",
									"description": "Detailed prompt describing the implementation strategy for the shadow worker.",
								},
								"model": map[string]any{
									"type":        "string",
									"description": "Model ID to execute this strategy or 'inherit'.",
								},
							},
							"required": []string{"name", "prompt"},
						},
					},
				},
				"required": []string{"strategies"},
			},
		},
		{
			"type":        "function",
			"name":        "browser_use",
			"description": "Interactive AI browser automation via Unjess's persistent Native Sidebar Browser (WebView2) or fallback Chromium CDP. Opens right beside the chat with real user cookies/sessions and zero headless bot flags. Navigate websites, inspect numbered interactive DOM elements ([1], [2], [3]...), click buttons/links by index, type into React/HTML inputs, scroll, go back/forward/reload, execute JS, and capture annotated Set-of-Mark Vision screenshots after every step.",
			"function": map[string]any{
				"name":        "browser_use",
				"description": "Interactive AI browser automation via Unjess's persistent Native Sidebar Browser (WebView2) or fallback Chromium CDP. Opens right beside the chat with real user cookies/sessions and zero headless bot flags. Navigate websites, inspect numbered interactive DOM elements ([1], [2], [3]...), click buttons/links by index, type into React/HTML inputs, scroll, go back/forward/reload, execute JS, and capture annotated Set-of-Mark Vision screenshots after every step.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"action": map[string]any{
							"type":        "string",
							"enum":        []string{"navigate", "click", "type", "scroll", "press_key", "evaluate", "extract", "screenshot", "back", "forward", "reload", "clear_data", "close"},
							"description": "Browser action: navigate (load URL), click (click element by index or selector), type (fill text into element), scroll (scroll page), press_key (send keyboard key), evaluate (run JS), extract/screenshot (refresh DOM and capture annotated Set-of-Mark screenshot), back/forward/reload (history navigation), clear_data (clear cookies/storage), close (terminate standalone browser session).",
						},
						"url": map[string]any{
							"type":        "string",
							"description": "Target URL to open (supports https://..., http://localhost:..., or local file path) when action is 'navigate'.",
						},
						"index": map[string]any{
							"type":        "integer",
							"description": "1-based element number [1], [2], etc. from the Interactive Elements list and Set-of-Mark screenshot badges (for 'click' and 'type').",
						},
						"selector": map[string]any{
							"type":        "string",
							"description": "Optional CSS selector fallback (e.g. '#search-btn', 'button[type=submit]') if index is not used.",
						},
						"text": map[string]any{
							"type":        "string",
							"description": "Text to enter into the input/textarea when action is 'type', or CLI arguments for 'cli'.",
						},
						"press_enter": map[string]any{
							"type":        "boolean",
							"description": "Whether to press Enter/submit form after typing when action is 'type' (default: false).",
						},
						"direction": map[string]any{
							"type":        "string",
							"enum":        []string{"down", "up"},
							"description": "Scroll direction ('down' or 'up') when action is 'scroll' (default: 'down').",
						},
						"amount": map[string]any{
							"type":        "integer",
							"description": "Scroll distance in pixels when action is 'scroll' (default: 550).",
						},
						"key": map[string]any{
							"type":        "string",
							"description": "Key name to press when action is 'press_key' (e.g. 'Enter', 'Escape', 'Tab', 'ArrowDown').",
						},
						"script": map[string]any{
							"type":        "string",
							"description": "JavaScript code or expression to run when action is 'evaluate'.",
						},
						"headless": map[string]any{
							"type":        "boolean",
							"description": "Whether to run browser headless (default: true). Set false to display a visible Chrome/Edge browser window on screen.",
						},
					},
					"required": []string{"action"},
				},
			},
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action": map[string]any{
						"type":        "string",
						"enum":        []string{"navigate", "click", "type", "scroll", "press_key", "evaluate", "extract", "screenshot", "close"},
						"description": "Browser action: navigate (load URL), click (click element by index or selector), type (fill text into element), scroll (scroll page), press_key (send keyboard key), evaluate (run JS), extract/screenshot (refresh DOM and capture annotated Set-of-Mark screenshot), close (terminate browser session).",
					},
					"url": map[string]any{
						"type":        "string",
						"description": "Target URL to open (supports https://..., http://localhost:..., or local file path) when action is 'navigate'.",
					},
					"index": map[string]any{
						"type":        "integer",
						"description": "1-based element number [1], [2], etc. from the Interactive Elements list and Set-of-Mark screenshot badges (for 'click' and 'type').",
					},
					"selector": map[string]any{
						"type":        "string",
						"description": "Optional CSS selector fallback (e.g. '#search-btn', 'button[type=submit]') if index is not used.",
					},
					"text": map[string]any{
						"type":        "string",
						"description": "Text to enter into the input/textarea when action is 'type', or CLI arguments for 'cli'.",
					},
					"press_enter": map[string]any{
						"type":        "boolean",
						"description": "Whether to press Enter/submit form after typing when action is 'type' (default: false).",
					},
					"direction": map[string]any{
						"type":        "string",
						"enum":        []string{"down", "up"},
						"description": "Scroll direction ('down' or 'up') when action is 'scroll' (default: 'down').",
					},
					"amount": map[string]any{
						"type":        "integer",
						"description": "Scroll distance in pixels when action is 'scroll' (default: 550).",
					},
					"key": map[string]any{
						"type":        "string",
						"description": "Key name to press when action is 'press_key' (e.g. 'Enter', 'Escape', 'Tab', 'ArrowDown').",
					},
					"script": map[string]any{
						"type":        "string",
						"description": "JavaScript code or expression to run when action is 'evaluate'.",
					},
					"headless": map[string]any{
						"type":        "boolean",
						"description": "Whether to run browser headless (default: true). Set false to display a visible Chrome/Edge browser window on screen.",
					},
				},
				"required": []string{"action"},
			},
		},
		{
			"type":        "function",
			"name":        "manage_unjess",
			"description": "Live Self-Customization of Unjess (Desktop & CLI) without recompiling: add/remove/list Custom AI API Providers (any OpenAI-compatible API endpoint with base_url, api_key, and models), add/remove MCP Servers, and create/install/delete Skills.",
			"function": map[string]any{
				"name":        "manage_unjess",
				"description": "Live Self-Customization of Unjess (Desktop & CLI) without recompiling: add/remove/list Custom AI API Providers (any OpenAI-compatible API endpoint with base_url, api_key, and models), add/remove MCP Servers, and create/install/delete Skills.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"action": map[string]any{
							"type":        "string",
							"enum":        []string{"add_provider", "remove_provider", "list_providers", "add_mcp", "remove_mcp", "save_skill", "install_skill_github", "delete_skill"},
							"description": "Self-customization action to execute.",
						},
						"id": map[string]any{
							"type":        "string",
							"description": "Provider slug ID (e.g. 'deepseek', 'together', 'fireworks', 'perplexity', 'sambanova') for add_provider / remove_provider.",
						},
						"name": map[string]any{
							"type":        "string",
							"description": "Display name for provider, MCP server name, or Skill name.",
						},
						"base_url": map[string]any{
							"type":        "string",
							"description": "OpenAI-compatible API base URL (e.g. 'https://api.deepseek.com/v1', 'https://api.together.xyz/v1') for add_provider.",
						},
						"api_key": map[string]any{
							"type":        "string",
							"description": "Optional API key for add_provider (persisted to ~/.unjess/custom_providers.json and ~/.unjess/keys.yaml).",
						},
						"models": map[string]any{
							"type":        "array",
							"items":       map[string]any{"type": "string"},
							"description": "List of model IDs served by the custom provider (e.g. ['deepseek-chat', 'deepseek-reasoner']).",
						},
						"command": map[string]any{
							"type":        "string",
							"description": "Executable command (e.g. 'npx', 'uvx', 'python', 'node') for add_mcp.",
						},
						"args": map[string]any{
							"type":        "array",
							"items":       map[string]any{"type": "string"},
							"description": "Command arguments array for add_mcp.",
						},
						"url": map[string]any{
							"type":        "string",
							"description": "Remote MCP HTTP/SSE URL (for add_mcp) or GitHub repository URL (for install_skill_github).",
						},
						"env": map[string]any{
							"type":        "object",
							"description": "Optional environment variables map for add_mcp.",
						},
						"description": map[string]any{
							"type":        "string",
							"description": "Description for add_mcp or save_skill.",
						},
						"triggers": map[string]any{
							"type":        "array",
							"items":       map[string]any{"type": "string"},
							"description": "Trigger keywords array for save_skill.",
						},
						"instructions": map[string]any{
							"type":        "string",
							"description": "Full Markdown instructions body for save_skill.",
						},
						"scope": map[string]any{
							"type":        "string",
							"enum":        []string{"global", "workspace"},
							"description": "Skill scope ('global' saves to ~/.unjess/skills, 'workspace' saves to .agents/skills). Default: 'global'.",
						},
					},
					"required": []string{"action"},
				},
			},
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action": map[string]any{
						"type":        "string",
						"enum":        []string{"add_provider", "remove_provider", "list_providers", "add_mcp", "remove_mcp", "save_skill", "install_skill_github", "delete_skill"},
						"description": "Self-customization action to execute.",
					},
					"id": map[string]any{
						"type":        "string",
						"description": "Provider slug ID (e.g. 'deepseek', 'together', 'fireworks', 'perplexity', 'sambanova') for add_provider / remove_provider.",
					},
					"name": map[string]any{
						"type":        "string",
						"description": "Display name for provider, MCP server name, or Skill name.",
					},
					"base_url": map[string]any{
						"type":        "string",
						"description": "OpenAI-compatible API base URL (e.g. 'https://api.deepseek.com/v1', 'https://api.together.xyz/v1') for add_provider.",
					},
					"api_key": map[string]any{
						"type":        "string",
						"description": "Optional API key for add_provider (persisted to ~/.unjess/custom_providers.json and ~/.unjess/keys.yaml).",
					},
					"models": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "List of model IDs served by the custom provider (e.g. ['deepseek-chat', 'deepseek-reasoner']).",
					},
					"command": map[string]any{
						"type":        "string",
						"description": "Executable command (e.g. 'npx', 'uvx', 'python', 'node') for add_mcp.",
					},
					"args": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "Command arguments array for add_mcp.",
					},
					"url": map[string]any{
						"type":        "string",
						"description": "Remote MCP HTTP/SSE URL (for add_mcp) or GitHub repository URL (for install_skill_github).",
					},
					"env": map[string]any{
						"type":        "object",
						"description": "Optional environment variables map for add_mcp.",
					},
					"description": map[string]any{
						"type":        "string",
						"description": "Description for add_mcp or save_skill.",
					},
					"triggers": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "Trigger keywords array for save_skill.",
					},
					"instructions": map[string]any{
						"type":        "string",
						"description": "Full Markdown instructions body for save_skill.",
					},
					"scope": map[string]any{
						"type":        "string",
						"enum":        []string{"global", "workspace"},
						"description": "Skill scope ('global' saves to ~/.unjess/skills, 'workspace' saves to .agents/skills). Default: 'global'.",
					},
				},
				"required": []string{"action"},
			},
		},
		{
			"type":        "function",
			"name":        "todo_write",
			"description": "Create or update a structured task checklist for complex multi-step tasks (3+ steps). Skip for single straightforward tasks. Keep only ONE item in_progress at a time and mark items completed immediately when verified.",
			"function": map[string]any{
				"name":        "todo_write",
				"description": "Create or update a structured task checklist for complex multi-step tasks (3+ steps). Skip for single straightforward tasks. Keep only ONE item in_progress at a time and mark items completed immediately when verified.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"todos": map[string]any{
							"type":        "array",
							"description": "Updated list of todo checklist items.",
							"items": map[string]any{
								"type": "object",
								"properties": map[string]any{
									"id": map[string]any{
										"type":        "string",
										"description": "Short identifier for the task item (e.g. '1', '2').",
									},
									"content": map[string]any{
										"type":        "string",
										"description": "Concise description of the step.",
									},
									"status": map[string]any{
										"type":        "string",
										"enum":        []string{"pending", "in_progress", "completed"},
										"description": "Current status of the task item.",
									},
								},
								"required": []string{"content", "status"},
							},
						},
					},
					"required": []string{"todos"},
				},
			},
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"todos": map[string]any{
						"type":        "array",
						"description": "Updated list of todo checklist items.",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"id": map[string]any{
									"type":        "string",
									"description": "Short identifier for the task item (e.g. '1', '2').",
								},
								"content": map[string]any{
									"type":        "string",
									"description": "Concise description of the step.",
								},
								"status": map[string]any{
									"type":        "string",
									"enum":        []string{"pending", "in_progress", "completed"},
									"description": "Current status of the task item.",
								},
							},
							"required": []string{"content", "status"},
						},
					},
				},
				"required": []string{"todos"},
			},
		},
		{
			"type":        "function",
			"name":        "tool_search",
			"description": "Search for and unlock specialized deferred tools (e.g. AST symbol editing, security auditing/fuzzing, browser automation, web search, memory, custom tools) by keyword or name.",
			"function": map[string]any{
				"name":        "tool_search",
				"description": "Search for and unlock specialized deferred tools (e.g. AST symbol editing, security auditing/fuzzing, browser automation, web search, memory, custom tools) by keyword or name.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"query": map[string]any{
							"type":        "string",
							"description": "Keyword or tool name to search for (or 'all' to list all available specialized tools).",
						},
					},
					"required": []string{"query"},
				},
			},
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{
						"type":        "string",
						"description": "Keyword or tool name to search for (or 'all' to list all available specialized tools).",
					},
				},
				"required": []string{"query"},
			},
		},
	}

	customs := frontier.CustomToolDefinitions()
	if len(customs) > 0 {
		defs = append(defs, customs...)
	}
	return defs
}

// coreListedToolNames defines the lean default "listed" tool surface (Claude Code enginePlacement="listed" parity).
// Keeping the active tool surface compact (~12 core tools) prevents schema token bloat and tool-selection confusion on Flash models.
var coreListedToolNames = map[string]bool{
	"read_file":        true,
	"write_file":       true,
	"edit_file":        true,
	"list_dir":         true,
	"grep_search":      true,
	"find_by_name":     true,
	"run_command":      true,
	"git_status":       true,
	"git_diff":         true,
	"todo_write":       true,
	"invoke_subagent":  true,
	"tool_search":      true,
	"render_ui_widget": true,
}

// ListedToolDefinitions returns the lean active tool definitions for a turn, dynamically including deferred tools
// only when relevant to turnMode, prompt keywords, attached images, or explicitly unlocked via tool_search.
func ListedToolDefinitions(turnMode string, prompt string, hasImages bool, unlocked map[string]bool) []map[string]any {
	allDefs := CoreToolDefinitions()
	lowerPrompt := strings.ToLower(prompt)
	modeLower := strings.ToLower(strings.TrimSpace(turnMode))

	if modeLower == "chat" {
		chatAllow := map[string]bool{
			"web_search":       true,
			"read_url":         true,
			"browser_use":      true,
			"view_image":       true,
			"memory_save":      true,
			"memory_recall":    true,
			"render_ui_widget": true,
		}
		listed := make([]map[string]any, 0, len(chatAllow))
		for _, d := range allDefs {
			name, _ := d["name"].(string)
			if chatAllow[name] {
				listed = append(listed, d)
			}
		}
		return listed
	}

	allow := make(map[string]bool, len(coreListedToolNames)+8)
	for k, v := range coreListedToolNames {
		allow[k] = v
	}
	for k, v := range unlocked {
		if v {
			allow[k] = true
		}
	}

	if modeLower == "plan" || modeLower == "coding" || modeLower == "autonomous" || modeLower == "" {
		allow["propose_plan"] = true
		allow["ask_question"] = true
		allow["browser_use"] = true
	}
	if modeLower == "duel" || strings.Contains(lowerPrompt, "security") || strings.Contains(lowerPrompt, "vulnerab") ||
		strings.Contains(lowerPrompt, "pentest") || strings.Contains(lowerPrompt, "exploit") || strings.Contains(lowerPrompt, "fuzz") ||
		strings.Contains(lowerPrompt, "taint") || strings.Contains(lowerPrompt, "owasp") {
		allow["sec_attack_surface"] = true
		allow["sec_taint_scan"] = true
		allow["sec_smart_fuzz"] = true
		allow["sec_supply_chain_audit"] = true
		allow["run_security_duel"] = true
	}
	if hasImages || strings.Contains(lowerPrompt, ".png") || strings.Contains(lowerPrompt, ".jpg") ||
		strings.Contains(lowerPrompt, ".jpeg") || strings.Contains(lowerPrompt, ".webp") ||
		strings.Contains(lowerPrompt, "screenshot") || strings.Contains(lowerPrompt, "image") ||
		strings.Contains(lowerPrompt, "visual") {
		allow["view_image"] = true
		allow["visual_qa_screenshot"] = true
	}
	if strings.Contains(lowerPrompt, "http://") || strings.Contains(lowerPrompt, "https://") ||
		strings.Contains(lowerPrompt, "browser") || strings.Contains(lowerPrompt, "web search") ||
		strings.Contains(lowerPrompt, "search the web") || strings.Contains(lowerPrompt, "website") {
		allow["web_search"] = true
		allow["read_url"] = true
		allow["browser_use"] = true
	}
	if strings.Contains(lowerPrompt, "background") || strings.Contains(lowerPrompt, "daemon") || strings.Contains(lowerPrompt, "async task") {
		allow["start_task"] = true
		allow["poll_task"] = true
		allow["cancel_task"] = true
	}
	if strings.Contains(lowerPrompt, "memory") || strings.Contains(lowerPrompt, "remember") || strings.Contains(lowerPrompt, "recall") {
		allow["memory_save"] = true
		allow["memory_recall"] = true
		allow["memory_delete"] = true
	}
	if strings.Contains(lowerPrompt, "mcp") || strings.Contains(lowerPrompt, "provider") ||
		strings.Contains(lowerPrompt, "skill") || strings.Contains(lowerPrompt, "unjess") ||
		strings.Contains(lowerPrompt, "synthesize") || strings.Contains(lowerPrompt, "custom tool") {
		allow["manage_unjess"] = true
		allow["mcp_status"] = true
		allow["synthesize_tool"] = true
	}
	if strings.Contains(lowerPrompt, "ast_") || strings.Contains(lowerPrompt, "callers") || strings.Contains(lowerPrompt, "speculative") {
		allow["ast_outline"] = true
		allow["ast_find_callers"] = true
		allow["ast_edit_symbol"] = true
		allow["ast_rename_symbol"] = true
		allow["speculative_execute"] = true
	}

	listed := make([]map[string]any, 0, len(allow))
	for _, d := range allDefs {
		name, _ := d["name"].(string)
		if allow[name] || isCustomToolName(name) {
			listed = append(listed, d)
		}
	}
	return listed
}

// SubagentToolDefinitions returns JSON Schema definitions for tools available to subagents (excluding invoke_subagent, ask_question, propose_plan, speculative_execute).
func SubagentToolDefinitions() []map[string]any {
	defs := CoreToolDefinitions()
	subDefs := make([]map[string]any, 0, len(defs))
	for _, d := range defs {
		name, _ := d["name"].(string)
		if name != "invoke_subagent" && name != "ask_question" && name != "propose_plan" && name != "speculative_execute" {
			subDefs = append(subDefs, d)
		}
	}
	return subDefs
}

// ReadOnlySubagentToolDefinitions returns JSON Schema definitions for tools available to read-only research subagents
// (filtering out write/execution tools and synthesized tools).
func ReadOnlySubagentToolDefinitions() []map[string]any {
	defs := CoreToolDefinitions()
	subDefs := make([]map[string]any, 0, len(defs))
	for _, d := range defs {
		name, _ := d["name"].(string)
		if name != "invoke_subagent" && name != "ask_question" && name != "propose_plan" &&
			name != "write_file" && name != "edit_file" && name != "run_command" &&
			name != "ast_edit_symbol" && name != "ast_rename_symbol" && name != "synthesize_tool" &&
			name != "debug_trace" && name != "sec_smart_fuzz" && name != "run_security_duel" &&
			name != "speculative_execute" && name != "browser_use" && name != "manage_unjess" && !isCustomToolName(name) {
			subDefs = append(subDefs, d)
		}
	}
	return subDefs
}

func isCustomToolName(name string) bool {
	for _, ct := range frontier.CustomToolDefinitions() {
		if n, _ := ct["name"].(string); n == name {
			return true
		}
	}
	return false
}
