package tools

// coreFrontierAndSecurityToolDefinitions returns schemas for tool synthesis, Visual QA, security scanning/duels, speculative execution, and Browser-Use.
func coreFrontierAndSecurityToolDefinitions() []map[string]any {
	return []map[string]any{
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
	}
}
