package tools

// coreFilesystemAndExecToolDefinitions returns core filesystem, search, shell, task, and git tool schemas.
func coreFilesystemAndExecToolDefinitions() []map[string]any {
	return []map[string]any{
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
	}
}
