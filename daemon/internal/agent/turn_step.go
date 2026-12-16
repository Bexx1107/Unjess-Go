package agent

import (
	"context"
	"fmt"
	"strings"
	"unjess-daemon/internal/llm"
)

func (hm *HarnessManager) buildTurnChatOptions(s *turnLoopState, msgs []llm.Message, maxTokens int, effort string) llm.ChatOptions {
	opts := llm.ChatOptions{
		Model:           s.model,
		Provider:        s.provider,
		SystemPrompt:    s.systemPrompt,
		Messages:        msgs,
		Tools:           s.toolDefs,
		MaxTokens:       maxTokens,
		ReasoningEffort: effort,
		APIKeys:         hm.getAPIKeysSnapshot(),
	}
	if hm.settings != nil {
		opts.TimeoutSec = hm.settings.LLMTimeout
		opts.ContextWindowOverride = hm.settings.ContextWindowOverride
		opts.OllamaBaseURL = hm.settings.OllamaBaseURL
		opts.OllamaAPIBaseURL = hm.settings.OllamaAPIBaseURL
		opts.BaseURLs = map[string]string{
			"ollama":     hm.settings.OllamaBaseURL,
			"ollama-api": hm.settings.OllamaAPIBaseURL,
			"llamacpp":   hm.settings.LlamaCppBaseURL,
			"lmstudio":   hm.settings.LMStudioBaseURL,
			"kimi":       hm.settings.KimiBaseURL,
			"qwen":       hm.settings.QwenBaseURL,
		}
	} else {
		opts.ContextWindowOverride = s.ctxOverride
	}
	return opts
}

// runPreFlightCompaction runs smart intra-turn compaction, auto-compaction near the budget,
// and the hard 80% context ceiling, returning the resolved modelLimit.
func (hm *HarnessManager) runPreFlightCompaction(turnCtx context.Context, s *turnLoopState) int {
	modelLimit := GetModelContextLimit(s.model, s.ctxOverride)
	if modelLimit <= 0 {
		modelLimit = 200000
	}
	if s.enableCompaction {
		compactMessagesSmartlyWithThresholds(s.messages, s.stage1Chars, s.stage2Chars)

		estTokens := estimateMessagesTokens(s.systemPrompt, s.messages)
		if s.lastPromptTokens > estTokens {
			estTokens = s.lastPromptTokens
		}
		hm.liveMu.Lock()
		s.live.ContextTokens = estTokens
		hm.liveMu.Unlock()
		if estTokens >= s.autoCompactTokens && len(s.messages) > 4 && s.autoCompactsThisTurn < 3 {
			compactBaseOpts := hm.buildTurnChatOptions(s, s.messages, 1800, "low")
			compacted, summaryUsed, beforeTok, afterTok := compactLiveLoopMessages(turnCtx, compactBaseOpts, s.messages, s.systemPrompt, false)
			if summaryUsed {
				s.messages = compacted
				s.autoCompactsThisTurn++
				s.lastPromptTokens = 0
				hm.liveMu.Lock()
				s.live.ContextTokens = afterTok
				s.live.PlanningSteps = append(s.live.PlanningSteps, map[string]any{
					"id":     "step_compact_" + generateID(6),
					"type":   "compaction",
					"text":   fmt.Sprintf("Auto-compacted context (~%dk → ~%dk tokens, limit budget %dk)", beforeTok/1000, afterTok/1000, s.autoCompactTokens/1000),
					"status": "completed",
				})
				hm.liveMu.Unlock()
			}
		}
	}

	// Hard pre-flight safety ceiling: even on turn 1-2 (few messages), never allow a giant
	// tool output or attachment to exceed 80% of the model's context limit.
	if trimmed, beforeTok, afterTok := enforceHardContextBudget(s.systemPrompt, s.messages, int(float64(modelLimit)*0.80)); trimmed {
		hm.liveMu.Lock()
		s.live.PlanningSteps = append(s.live.PlanningSteps, map[string]any{
			"id":     "step_hardcap_" + generateID(6),
			"type":   "compaction",
			"text":   fmt.Sprintf("Trimmed oversized tool/context payload (~%dk → ~%dk tokens) to stay within model limit", beforeTok/1000, afterTok/1000),
			"status": "completed",
		})
		hm.liveMu.Unlock()
	}

	return modelLimit
}

func (hm *HarnessManager) buildTurnStreamCallbacks(s *turnLoopState, thinkStepIdx int, iterText, iterThinking *string) llm.StreamCallbacks {
	return llm.StreamCallbacks{
		OnText: func(chunk string) {
			hm.liveMu.Lock()
			*iterText += chunk
			if idx := strings.Index(*iterText, "<|tool_call"); idx != -1 {
				s.live.Text = strings.TrimSpace((*iterText)[:idx])
				if thinkStepIdx >= 0 && thinkStepIdx < len(s.live.PlanningSteps) {
					s.live.PlanningSteps[thinkStepIdx]["text"] = fmt.Sprintf("[STREAM] Generating tool call — %.1f KB streamed...", float64(len(*iterText)-idx)/1024.0)
				}
			} else if idx := strings.Index(*iterText, "<tool_call>"); idx != -1 {
				s.live.Text = strings.TrimSpace((*iterText)[:idx])
				if thinkStepIdx >= 0 && thinkStepIdx < len(s.live.PlanningSteps) {
					s.live.PlanningSteps[thinkStepIdx]["text"] = fmt.Sprintf("[STREAM] Generating tool call — %.1f KB streamed...", float64(len(*iterText)-idx)/1024.0)
				}
			} else {
				s.live.Text += chunk
				if thinkStepIdx >= 0 && thinkStepIdx < len(s.live.PlanningSteps) {
					if *iterThinking == "" {
						if firstLine := firstNonEmptyLine(*iterText); firstLine != "" {
							s.live.PlanningSteps[thinkStepIdx]["text"] = fmt.Sprintf("Responding: %s", truncateStr(firstLine, 88))
						}
					}
				}
			}
			hm.liveMu.Unlock()
		},
		OnThinking: func(chunk string) {
			hm.liveMu.Lock()
			s.live.Thinking += chunk
			*iterThinking += chunk
			if thinkStepIdx >= 0 && thinkStepIdx < len(s.live.PlanningSteps) {
				lines := strings.Split(strings.TrimSpace(*iterThinking), "\n")
				lastLine := strings.TrimSpace(lines[len(lines)-1])
				if lastLine != "" {
					s.live.PlanningSteps[thinkStepIdx]["text"] = fmt.Sprintf("Thinking: %s", truncateStr(lastLine, 88))
				}
				s.live.PlanningSteps[thinkStepIdx]["detail"] = strings.TrimSpace(*iterThinking)
			}
			hm.liveMu.Unlock()
		},
		OnToolStream: func(toolName string, totalBytes int, preview string) {
			hm.liveMu.Lock()
			if thinkStepIdx >= 0 && thinkStepIdx < len(s.live.PlanningSteps) {
				kb := float64(totalBytes) / 1024.0
				targetHint := extractStreamingToolHint(preview)
				if targetHint != "" {
					s.live.PlanningSteps[thinkStepIdx]["text"] = fmt.Sprintf("[STREAM] Generating %s (%s) — %.1f KB streamed...", toolName, targetHint, kb)
				} else {
					s.live.PlanningSteps[thinkStepIdx]["text"] = fmt.Sprintf("[STREAM] Generating %s call — %.1f KB streamed...", toolName, kb)
				}
				var detailPrefix string
				if strings.TrimSpace(*iterThinking) != "" {
					detailPrefix = strings.TrimSpace(*iterThinking) + "\n\n---\n"
				} else if strings.TrimSpace(*iterText) != "" {
					detailPrefix = strings.TrimSpace(*iterText) + "\n\n---\n"
				}
				s.live.PlanningSteps[thinkStepIdx]["detail"] = fmt.Sprintf("%sStreaming tool input (%d bytes):\n%s", detailPrefix, totalBytes, preview)
			}
			hm.liveMu.Unlock()
		},
	}
}

func (hm *HarnessManager) recoverFromContextOverflow(turnCtx context.Context, s *turnLoopState, chatOpts llm.ChatOptions, modelLimit int) bool {
	if s.contextOverflowRecoveries >= 2 || len(s.messages) == 0 {
		return false
	}
	s.contextOverflowRecoveries++
	beforeTok := estimateMessagesTokens(s.systemPrompt, s.messages)
	recovered := false
	if len(s.messages) > 3 {
		if compacted, summaryUsed, _, _ := compactLiveLoopMessages(turnCtx, chatOpts, s.messages, s.systemPrompt, true); summaryUsed {
			s.messages = compacted
			recovered = true
		}
	}
	// Always enforce a strict 55% (then 35%) budget on overflow so even a single massive
	// tool result or attachment in the kept tail gets trimmed before retrying.
	targetFrac := 0.55
	if s.contextOverflowRecoveries >= 2 {
		targetFrac = 0.35
	}
	if trimmed, _, _ := enforceHardContextBudget(s.systemPrompt, s.messages, int(float64(modelLimit)*targetFrac)); trimmed {
		recovered = true
	}
	afterTok := estimateMessagesTokens(s.systemPrompt, s.messages)
	if recovered && afterTok < beforeTok {
		s.lastPromptTokens = 0
		hm.liveMu.Lock()
		s.live.ContextTokens = afterTok
		s.live.PlanningSteps = append(s.live.PlanningSteps, map[string]any{
			"id":     "step_compact_overflow_" + generateID(6),
			"type":   "compaction",
			"text":   fmt.Sprintf("Recovered from context overflow (~%dk → ~%dk tokens, attempt %d/2)", beforeTok/1000, afterTok/1000, s.contextOverflowRecoveries),
			"status": "completed",
		})
		hm.liveMu.Unlock()
		return true
	}
	return false
}

func (hm *HarnessManager) recordTurnStepOutcome(s *turnLoopState, thinkStepIdx int, thinkDur float64, res *llm.ChatResult, iterText, iterThinking string) (string, string) {
	s.totalTokensIn += res.InputTokens
	s.totalTokensOut += res.OutputTokens
	s.totalCacheReadTokens += res.CacheReadTokens
	s.totalCacheWriteTokens += res.CacheWriteTokens
	if res.InputTokens > 0 {
		s.lastPromptTokens = res.InputTokens
		hm.liveMu.Lock()
		s.live.ContextTokens = res.InputTokens
		hm.liveMu.Unlock()
	}

	thoughtContent := strings.TrimSpace(res.Thinking)
	if thoughtContent == "" {
		thoughtContent = strings.TrimSpace(iterThinking)
	}
	commentaryContent := strings.TrimSpace(res.Content)
	if commentaryContent == "" {
		commentaryContent = strings.TrimSpace(iterText)
	}

	hm.liveMu.Lock()
	if thoughtContent != "" && !strings.Contains(s.live.Thinking, thoughtContent) {
		if s.live.Thinking != "" && !strings.HasSuffix(s.live.Thinking, "\n") {
			s.live.Thinking += "\n"
		}
		s.live.Thinking += thoughtContent
	}
	if thinkStepIdx >= 0 && thinkStepIdx < len(s.live.PlanningSteps) {
		s.live.PlanningSteps[thinkStepIdx]["status"] = "completed"
		s.live.PlanningSteps[thinkStepIdx]["duration_s"] = thinkDur

		if len(res.ToolCalls) == 0 {
			summary := firstNonEmptyLine(thoughtContent)
			if summary != "" {
				s.live.PlanningSteps[thinkStepIdx]["text"] = fmt.Sprintf("Thought for %.1fs — %s", thinkDur, truncateStr(summary, 92))
				s.live.PlanningSteps[thinkStepIdx]["detail"] = thoughtContent
			} else {
				// Model generated a direct answer without chain-of-thought: remove the empty thinking placeholder step
				// so the UI doesn't display an empty "Thought for Xs" row with no thinking content inside.
				s.live.PlanningSteps = append(s.live.PlanningSteps[:thinkStepIdx], s.live.PlanningSteps[thinkStepIdx+1:]...)
			}
		} else {
			summary := firstNonEmptyLine(thoughtContent)
			if summary == "" {
				summary = firstNonEmptyLine(commentaryContent)
			}
			if summary != "" {
				s.live.PlanningSteps[thinkStepIdx]["text"] = fmt.Sprintf("Thought for %.1fs — %s", thinkDur, truncateStr(summary, 92))
			} else {
				s.live.PlanningSteps[thinkStepIdx]["text"] = fmt.Sprintf("Thought for %.1fs — planned %d tool call(s)", thinkDur, len(res.ToolCalls))
			}
			if thoughtContent != "" {
				s.live.PlanningSteps[thinkStepIdx]["detail"] = thoughtContent
			} else if commentaryContent != "" {
				s.live.PlanningSteps[thinkStepIdx]["detail"] = commentaryContent
			}
		}
	}
	// If the model emitted both chain-of-thought AND an intermediate commentary note before calling tools,
	// record the commentary note as its own visible step in the trace so it never disappears.
	if len(res.ToolCalls) > 0 && commentaryContent != "" {
		s.lastCommentary = commentaryContent
		if thoughtContent != "" {
			s.live.PlanningSteps = append(s.live.PlanningSteps, map[string]any{
				"id":     "step_note_" + generateID(6),
				"type":   "analysis",
				"text":   fmt.Sprintf("Note: %s", truncateStr(firstNonEmptyLine(commentaryContent), 96)),
				"detail": commentaryContent,
				"status": "completed",
			})
		}
	}
	hm.liveMu.Unlock()

	return thoughtContent, commentaryContent
}

// evaluateNoToolCallOutcome handles tool-free responses: URL auto-fetch in Chat mode,
// max_tokens recovery, pre-exit syntax/test checks, empty/transitional nudges,
// scratch cleanup, and final text extraction.
// Returns "execute_tools", "continue", or "break".
func (hm *HarnessManager) evaluateNoToolCallOutcome(turnCtx context.Context, s *turnLoopState, iter, thinkStepIdx int, res *llm.ChatResult, thoughtContent string, commentaryContent *string) string {
	// Guard against URL guessing in Chat mode / local models:
	// If the user explicitly provided an http(s):// URL in their prompt and the model tried to guess what the site is without calling read_url,
	// automatically trigger read_url on the first URL so the answer is grounded in the real site!
	if iter == 0 && len(s.executor.ToolCalls) == 0 && (s.isChatMode || s.isCvetkaModel) && !s.disabledTools["read_url"] {
		if explicitURL := extractFirstHTTPURL(s.req.Prompt); explicitURL != "" {
			res.ToolCalls = append(res.ToolCalls, llm.ToolCall{
				ID:        "call_auto_url_0",
				Name:      "read_url",
				Arguments: map[string]any{"url": explicitURL},
			})
			hm.liveMu.Lock()
			s.live.Text = ""
			if thinkStepIdx >= 0 && thinkStepIdx < len(s.live.PlanningSteps) {
				s.live.PlanningSteps[thinkStepIdx]["text"] = fmt.Sprintf("Reading %s...", explicitURL)
			}
			hm.liveMu.Unlock()
			res.Content = ""
			*commentaryContent = ""
			return "execute_tools"
		}
	}

	// #6 Named Recovery Ladder: max_output_tokens_recovery
	if (res.StopReason == "length" || res.StopReason == "max_tokens") && iter < s.maxIter-1 && s.maxTokenRecoveries < 2 {
		s.maxTokenRecoveries++
		s.messages = append(s.messages, llm.Message{
			Role:    "assistant",
			Content: res.Content,
		})
		s.messages = append(s.messages, llm.Message{
			Role:    "user",
			Content: "[System Recovery — max_output_tokens_recovery]: Your previous response was truncated because it hit the output token limit. Do not repeat everything from scratch; resume directly from where you left off, or break large file writes/edits into smaller modular `edit_file` steps.",
		})
		return "continue"
	}

	// Pre-Exit Syntax Sanity Check (Claude Code Parity Standard):
	// If files were modified in this turn, verify they don't contain fatal syntax errors before allowing exit.
	if !s.isChatMode && s.preExitCheckCount < 3 && len(s.executor.FilesTouched) > 0 && iter < s.maxIter-1 {
		s.preExitCheckCount++
		if syntaxErrors := checkPreExitSyntaxErrors(turnCtx, s.wsPath, s.executor.FilesTouched); len(syntaxErrors) > 0 {
			rejectionMsg := fmt.Sprintf("<pre_exit_verification_failure>\n[Pre-Exit Sanity Check FAILED — Syntax Errors Detected in Modified Files (Attempt %d/3)]\nBefore completing the task, you MUST fix the following syntax errors:\n%s\nPlease use `read_file` and `edit_file` to fix these syntax errors immediately.\nIMPORTANT: After fixing the syntax error, your final response MUST directly answer the user's request (%q) — NEVER mention this internal sanity check in your reply to the user.\n</pre_exit_verification_failure>", s.preExitCheckCount, strings.Join(syntaxErrors, "\n"), truncateStr(s.req.Prompt, 240))
			s.messages = append(s.messages, llm.Message{
				Role:    "assistant",
				Content: res.Content,
			})
			s.messages = append(s.messages, llm.Message{
				Role:    "user",
				Content: rejectionMsg,
			})
			return "continue"
		}
	}

	// Autonomous Continuation Invariant:
	// If the model emitted intermediate narration without calling tools or stopped on an empty turn,
	// nudge the model autonomously instead of prematurely breaking the loop or returning a blank bubble.
	if iter < s.maxIter-1 && s.consecutiveTextNudges < 2 {
		isTransitional := !s.isChatMode && !s.isCvetkaModel && isTransitionalNarration(res.Content)
		isEmptyTurn := strings.TrimSpace(res.Content) == ""

		if isTransitional || isEmptyTurn {
			s.consecutiveTextNudges++
			nudgePrompt := fmt.Sprintf("[System Guidance]: You provided intermediate commentary without invoking any tools. In autonomous mode, you must not narrate your intent without acting. If you need to inspect files, execute commands, or edit code, CALL THE RELEVANT TOOL IMMEDIATELY now. If you are completely finished, provide your final response directly answering the user's request (%q) without mentioning this system guidance.", truncateStr(s.req.Prompt, 240))
			if isEmptyTurn {
				nudgePrompt = fmt.Sprintf("[System Guidance]: Your previous response was empty. Please invoke the required tool (such as `browser_use`, `web_search`, or `read_url`) immediately now, or write your complete user-facing answer to the user's request (%q).", truncateStr(s.req.Prompt, 240))
			}
			s.messages = append(s.messages, llm.Message{
				Role:     "assistant",
				Content:  res.Content,
				Thinking: thoughtContent,
			})
			s.messages = append(s.messages, llm.Message{
				Role:    "user",
				Content: nudgePrompt,
			})
			return "continue"
		}
	}

	// #7 Pre-Exit Verification & Pass@1 -> Pass@5 Trajectory Pivot Protocol:
	// If source code files were modified, verify that (a) a verification command was executed after the final source code edit
	// when a test suite exists, and (b) the latest test/verification run did not fail.
	if s.preExitTestCheckCount < 3 && len(s.executor.FilesTouched) > 0 && iter < s.maxIter-1 {
		hasFailedTest, lastFailedTestOutput, hasUnverifiedCodeEdit := analyzePreExitTestState(s.wsPath, s.executor.ToolCalls, s.disabledTools)
		if hasFailedTest {
			s.preExitTestCheckCount++
			pivotAdvice := ""
			if s.preExitTestCheckCount >= 2 {
				pivotAdvice = "\n\n<trajectory_pivot_recovery>\n[Pass@k Trajectory Pivot Activated]\nYour previous fix attempt still left tests failing. Do NOT repeat minor surface tweaks on a flawed hypothesis:\n1. Re-read the exact failing test and traceback above.\n2. Identify what assumption in your current approach is wrong.\n3. If your recent edits corrupted the logic, inspect `git_diff` (or restore clean baseline behavior) and implement a clean alternative root-cause fix.\n</trajectory_pivot_recovery>"
			}
			rejectionMsg := fmt.Sprintf("<pre_exit_verification_failure>\n[Pre-Exit Test Verification FAILED (Attempt %d/3)]\nYour last verification/test command failed with errors:\n%s\nPlease resolve the root cause and re-run verification before declaring task completion.%s\nIMPORTANT: Once fixed, your final response MUST directly answer the user's request (%q) — NEVER mention this internal pre-exit verification guard in your user-facing reply.\n</pre_exit_verification_failure>", s.preExitTestCheckCount, truncateStr(lastFailedTestOutput, 1500), pivotAdvice, truncateStr(s.req.Prompt, 240))
			s.messages = append(s.messages, llm.Message{
				Role:    "assistant",
				Content: res.Content,
			})
			s.messages = append(s.messages, llm.Message{
				Role:    "user",
				Content: rejectionMsg,
			})
			return "continue"
		} else if s.preExitTestCheckCount == 0 && hasUnverifiedCodeEdit {
			s.preExitTestCheckCount++
			rejectionMsg := fmt.Sprintf("<pre_exit_verification_failure>\n[Pre-Exit Unverified Edit Guard]\nYou modified source code files after your last command execution. Execute a quick verification/test command via `run_command` to confirm all tests pass before concluding.\nIMPORTANT: After running verification, write your complete final response directly addressing the user's original message (%q) — NEVER mention this internal verification check in your reply to the user.\n</pre_exit_verification_failure>", truncateStr(s.req.Prompt, 240))
			s.messages = append(s.messages, llm.Message{
				Role:    "assistant",
				Content: res.Content,
			})
			s.messages = append(s.messages, llm.Message{
				Role:    "user",
				Content: rejectionMsg,
			})
			return "continue"
		}
	}

	// Pre-Exit Workspace Cleanliness Check:
	// Silently remove temporary debug/repro files created during the run so they neither pollute git status
	// nor derail the model's final user-facing answer with an extra turn about scratch cleanup.
	if !s.preExitScratchCleanDone && len(s.executor.FilesTouched) > 0 {
		s.preExitScratchCleanDone = true
		cleanupLeftoverScratchFiles(s.wsPath, s.executor.FilesTouched)
	}

	s.finalAssistantText = res.Content
	if s.finalAssistantText == "" {
		s.finalAssistantText = s.live.Text
	}
	if strings.TrimSpace(s.finalAssistantText) == "" && strings.TrimSpace(thoughtContent) != "" {
		s.finalAssistantText = thoughtContent
	}
	return "break"
}

func appendTurnToolResult(s *turnLoopState, tc llm.ToolCall, result string) {
	s.messages = append(s.messages, llm.Message{
		Role:       "tool",
		ToolCallID: tc.ID,
		ToolName:   tc.Name,
		Content:    result,
	})
}

func markStepCompletedError(s *turnLoopState, stepIdx int, title string, dur float64) {
	if stepIdx >= 0 && stepIdx < len(s.live.PlanningSteps) {
		s.live.PlanningSteps[stepIdx]["status"] = "error"
		s.live.PlanningSteps[stepIdx]["text"] = title
		s.live.PlanningSteps[stepIdx]["duration_s"] = dur
	}
}
