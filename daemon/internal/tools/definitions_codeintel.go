package tools

// coreCodeIntelToolDefinitions returns schemas for AST code intelligence, git archeology, and crash tracing.
func coreCodeIntelToolDefinitions() []map[string]any {
	return []map[string]any{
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
	}
}
