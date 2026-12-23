package tools

// coreAgentAndWebToolDefinitions returns schemas for subagents, memory, web/MCP, interactive UX, and widgets.
func coreAgentAndWebToolDefinitions() []map[string]any {
	return []map[string]any{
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
			"description": "Search the live web (via DuckDuckGo) for up-to-date information, documentation, libraries, or answers. Returns titles, URLs, and short snippets — follow up with read_url on the most relevant URL(s) whenever the snippets alone do not contain the actual facts.",
			"function": map[string]any{
				"name":        "web_search",
				"description": "Search the live web (via DuckDuckGo) for up-to-date information, documentation, libraries, or answers. Returns titles, URLs, and short snippets — follow up with read_url on the most relevant URL(s) whenever the snippets alone do not contain the actual facts.",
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
			"description": "Check the live connection status, configured servers, and available tools of all configured Model Context Protocol (MCP) servers.",
			"function": map[string]any{
				"name":        "mcp_status",
				"description": "Check the live connection status, configured servers, and available tools of all configured Model Context Protocol (MCP) servers.",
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
			"name":        "mcp_search",
			"description": "Search connected Model Context Protocol (MCP) servers lazily by keyword or server name, returning matching tool names, descriptions, and full JSON parameter schemas so you can invoke them with mcp_call.",
			"function": map[string]any{
				"name":        "mcp_search",
				"description": "Search connected Model Context Protocol (MCP) servers lazily by keyword or server name, returning matching tool names, descriptions, and full JSON parameter schemas so you can invoke them with mcp_call.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"query": map[string]any{
							"type":        "string",
							"description": "Keyword or tool name to search for across connected MCP tools (use '*' or 'all' to list all tools).",
						},
						"server": map[string]any{
							"type":        "string",
							"description": "Optional MCP server name to restrict the search to.",
						},
						"limit": map[string]any{
							"type":        "integer",
							"description": "Maximum number of matching tools to return (default: 10).",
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
						"description": "Keyword or tool name to search for across connected MCP tools (use '*' or 'all' to list all tools).",
					},
					"server": map[string]any{
						"type":        "string",
						"description": "Optional MCP server name to restrict the search to.",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "Maximum number of matching tools to return (default: 10).",
					},
				},
				"required": []string{"query"},
			},
		},
		{
			"type":        "function",
			"name":        "mcp_call",
			"description": "Execute a connected Model Context Protocol (MCP) tool discovered via mcp_search.",
			"function": map[string]any{
				"name":        "mcp_call",
				"description": "Execute a connected Model Context Protocol (MCP) tool discovered via mcp_search.",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"server": map[string]any{
							"type":        "string",
							"description": "Connected MCP server name hosting the tool.",
						},
						"tool": map[string]any{
							"type":        "string",
							"description": "Tool name on that MCP server (without server prefix, or full prefixed name).",
						},
						"arguments": map[string]any{
							"type":        "object",
							"description": "Optional JSON object of arguments matching the tool's parameter schema from mcp_search.",
						},
					},
					"required": []string{"server", "tool"},
				},
			},
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"server": map[string]any{
						"type":        "string",
						"description": "Connected MCP server name hosting the tool.",
					},
					"tool": map[string]any{
						"type":        "string",
						"description": "Tool name on that MCP server (without server prefix, or full prefixed name).",
					},
					"arguments": map[string]any{
						"type":        "object",
						"description": "Optional JSON object of arguments matching the tool's parameter schema from mcp_search.",
					},
				},
				"required": []string{"server", "tool"},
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
	}
}

// coreManagementToolDefinitions returns schemas for self-customization, todo tracking, and deferred tool discovery.
func coreManagementToolDefinitions() []map[string]any {
	return []map[string]any{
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
}
