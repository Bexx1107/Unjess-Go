package agent

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unjess-daemon/internal/llm"
	"unjess-daemon/internal/modelreg"
)

func (hm *HarnessManager) isLiveTurnAborted(live *LiveTurn) bool {
	if live == nil {
		return false
	}
	hm.liveMu.RLock()
	aborted := live.Aborted
	hm.liveMu.RUnlock()
	return aborted
}

func (hm *HarnessManager) recordCompactionUsage(convID, wsPath string) CompactionUsageFn {
	return func(model, provider string, inputTokens, outputTokens, cacheReadTokens, cacheWriteTokens int) {
		cost, saved, _, _ := EstimateModelCostWithCacheUSD(model, provider, inputTokens, outputTokens, cacheReadTokens, cacheWriteTokens)
		hm.RecordUsage(UsageRecord{
			ID:               "use_cmp_" + generateID(8),
			Timestamp:        time.Now().Unix(),
			ConvID:           convID,
			Workspace:        wsPath,
			Model:            model,
			Provider:         provider,
			InputTokens:      inputTokens,
			OutputTokens:     outputTokens,
			CacheReadTokens:  cacheReadTokens,
			CacheWriteTokens: cacheWriteTokens,
			TotalTokens:      inputTokens + outputTokens,
			CostUSD:          cost,
			CacheSavedUSD:    saved,
		})
	}
}

func (hm *HarnessManager) buildTurnChatOptions(s *turnLoopState, msgs []llm.Message, maxTokens int, effort string) llm.ChatOptions {
	opts := llm.ChatOptions{
		Model:           s.model,
		Provider:        s.provider,
		SystemPrompt:    s.systemPrompt,
		Messages:        msgs,
		Tools:           s.toolDefs,
		PromptCacheKey:  buildPromptCacheKey(s.convID),
		MaxTokens:       maxTokens,
		ReasoningEffort: llm.ResolveProviderEffort(effort, s.model, s.provider),
		APIKeys:         hm.getAPIKeysSnapshot(),
	}
	if strings.EqualFold(s.provider, "anthropic") {
		opts.CacheTTL = "1h"
	}
	if modelreg.IsLocalProvider(s.provider) {
		opts.KeepAlive = "15m"
	}

	hm.mu.RLock()
	settings := hm.settings
	if settings != nil {
		opts.TimeoutSec = settings.LLMTimeout
		opts.ContextWindowOverride = settings.ContextWindowOverride
		opts.OllamaBaseURL = settings.OllamaBaseURL
		opts.OllamaAPIBaseURL = settings.OllamaAPIBaseURL
		opts.BaseURLs = map[string]string{
			"ollama":     settings.OllamaBaseURL,
			"ollama-api": settings.OllamaAPIBaseURL,
			"llamacpp":   settings.LlamaCppBaseURL,
			"lmstudio":   settings.LMStudioBaseURL,
			"kimi":       settings.KimiBaseURL,
			"qwen":       settings.QwenBaseURL,
		}
	} else {
		opts.ContextWindowOverride = s.ctxOverride
	}
	hm.mu.RUnlock()
	return opts
}

// runPreFlightCompaction runs batch watermark pruning (cache-friendly!), progress-based
// auto-compaction near the modelreg budget (no hard <3 cap!), and the 80% safety ceiling.
func (hm *HarnessManager) runPreFlightCompaction(turnCtx context.Context, s *turnLoopState) int {
	modelLimit := modelreg.ContextWindow(s.provider, s.model, s.ctxOverride)
	if modelLimit <= 0 {
		modelLimit = modelreg.DefaultContextLimit
	}
	if s.enableCompaction {
		estTokens := estimateFullTurnTokens(s.systemPrompt, s.toolDefs, s.messages, s.provider, s.model)
		if s.lastPromptTokens > estTokens {
			estTokens = s.lastPromptTokens
		}

		// Batch watermark compaction: keep messages 100% append-only/immutable until the watermark crosses!
		watermarkStep := s.autoCompactTokens / 5
		if watermarkStep < 16000 {
			watermarkStep = 16000
		}
		if s.stage1TriggerTokens > 0 && estTokens >= s.stage1TriggerTokens &&
			(s.lastWatermarkTokens == 0 || estTokens >= s.lastWatermarkTokens+watermarkStep) {
			compactMessagesSmartlyWithThresholds(s.messages, s.stage1Chars, s.stage2Chars)
			estTokens = estimateFullTurnTokens(s.systemPrompt, s.toolDefs, s.messages, s.provider, s.model)
			s.lastWatermarkTokens = estTokens
		}

		userTok, asstTok, toolOutTok, attTok := estimateMessageRoleBreakdown(s.messages)
		hm.liveMu.Lock()
		s.live.ContextTokens = estTokens
		s.live.ContextLimit = modelLimit
		s.live.AutoCompactBudget = s.autoCompactTokens
		s.live.CliffTokens = s.cliffTokens
		s.live.UserTokens = userTok
		s.live.AssistantTokens = asstTok
		s.live.ToolOutputTokens = toolOutTok
		s.live.AttachmentTokens = attTok
		hm.liveMu.Unlock()

		// Progress-based loop guard (NO hard <3 cap that lets context drift to 800k!):
		// Compact whenever over budget, unless the previous compaction just ran without meaningful growth.
		cooldownOK := s.lastAutoCompactIter < 0 || (s.iter-s.lastAutoCompactIter >= 2) || (estTokens >= s.lastAutoCompactAfterTok+watermarkStep)
		notStalled := s.lastAutoCompactFailedAtTok == 0 || estTokens >= s.lastAutoCompactFailedAtTok+16000
		sameMsgStall := s.lastAutoCompactIter >= 0 && s.lastAutoCompactMsgCount == len(s.messages) && (s.iter-s.lastAutoCompactIter < 3)

		if estTokens >= s.autoCompactTokens && len(s.messages) > 4 && cooldownOK && notStalled && !sameMsgStall {
			// Keep active ReasoningEffort (do NOT silently drop to "low") and pass >= 8192 MaxTokens + ToolChoice: "none".
			compactBaseOpts := hm.buildTurnChatOptions(s, s.messages, minWarmCompactionMaxTokens, s.activeEffort)
			compactBaseOpts.ToolChoice = "none"
			compactBaseOpts.TimeoutSec = warmCompactionTimeout.Seconds()

			cRes := compactLiveLoopMessagesDetailed(
				turnCtx,
				compactBaseOpts,
				s.messages,
				s.systemPrompt,
				s.toolDefs,
				false,
				hm.recordCompactionUsage(s.convID, s.wsPath),
			)
			if cRes.Compacted {
				s.lastAutoCompactIter = s.iter
				s.lastAutoCompactMsgCount = len(cRes.Messages)
				s.lastCompactionMode = cRes.Mode
				s.lastCompactionFallback = cRes.UsedFallback
				reduced := cRes.AfterTokens < int(float64(cRes.BeforeTokens)*0.95)
				if reduced {
					s.messages = cRes.Messages
					s.autoCompactsThisTurn++
					s.lastPromptTokens = 0
					s.lastWatermarkTokens = cRes.AfterTokens
					s.lastAutoCompactAfterTok = cRes.AfterTokens
					s.lastAutoCompactFailedAtTok = 0
					uTok, aTok, tTok, imTok := estimateMessageRoleBreakdown(s.messages)
					stepText := fmt.Sprintf("Auto-compacted context (~%dk -> ~%dk tokens, budget %dk, mode: %s)", cRes.BeforeTokens/1000, cRes.AfterTokens/1000, s.autoCompactTokens/1000, cRes.Mode)
					if cRes.UsedFallback {
						stepText = fmt.Sprintf("Auto-compacted context with deterministic fallback (~%dk -> ~%dk tokens, budget %dk — LLM summary failed)", cRes.BeforeTokens/1000, cRes.AfterTokens/1000, s.autoCompactTokens/1000)
					}
					hm.liveMu.Lock()
					s.live.ContextTokens = cRes.AfterTokens
					s.live.UserTokens = uTok
					s.live.AssistantTokens = aTok
					s.live.ToolOutputTokens = tTok
					s.live.AttachmentTokens = imTok
					s.live.CompactionMode = cRes.Mode
					s.live.CompactionFallback = cRes.UsedFallback
					s.live.AutoCompactCount = s.autoCompactsThisTurn
					s.live.PlanningSteps = append(s.live.PlanningSteps, map[string]any{
						"id":     "step_compact_" + generateID(6),
						"type":   "compaction",
						"text":   stepText,
						"status": "completed",
					})
					hm.liveMu.Unlock()
				} else {
					s.lastAutoCompactFailedAtTok = estTokens
				}
			}
		}
	}

	// Hard pre-flight safety ceiling: even on turn 1-2 (few messages), never allow a giant
	// tool output or attachment to exceed 80% of the model's context limit.
	if trimmed, beforeTok, afterTok := enforceHardContextBudget(s.systemPrompt, s.messages, int(float64(modelLimit)*0.80)); trimmed {
		s.lastPromptTokens = 0
		hm.liveMu.Lock()
		s.live.ContextTokens = afterTok
		s.live.PlanningSteps = append(s.live.PlanningSteps, map[string]any{
			"id":     "step_hardcap_" + generateID(6),
			"type":   "compaction",
			"text":   fmt.Sprintf("Trimmed oversized tool/context payload (~%dk -> ~%dk tokens) to stay within model limit", beforeTok/1000, afterTok/1000),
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
	if res.ResponseID != "" {
		s.lastResponseID = res.ResponseID
		hm.liveMu.Lock()
		s.live.LastResponseID = res.ResponseID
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
	if (res.StopReason == "length" || res.StopReason == "max_tokens" || res.IncompleteReason == "max_output_tokens") && iter < s.maxIter-1 && s.maxTokenRecoveries < 2 {
		s.maxTokenRecoveries++
		s.messages = append(s.messages, llm.Message{
			Role:               "assistant",
			Content:            res.Content,
			Thinking:           thoughtContent,
			ThoughtSignature:   res.ThoughtSignature,
			EncryptedReasoning: res.EncryptedReasoning,
			ReasoningDetails:   res.ReasoningDetails,
			RawParts:           res.RawParts,
			ResponseID:         res.ResponseID,
		})
		s.messages = append(s.messages, llm.Message{
			Role:    "user",
			Content: "[System Recovery — max_output_tokens_recovery]: Your previous response was truncated because it hit the output token limit. Do not repeat everything from scratch; resume directly from where you left off, or break large file writes/edits into smaller modular `edit_file` steps.",
		})
		return "continue"
	}

	// Pre-Exit Syntax Sanity Check (Claude Code Parity Standard):
	// If files were modified in this turn, verify they don't contain fatal syntax errors before allowing exit.
	_, filesTouchedSnap, _ := s.executor.Snapshot()
	if !s.isChatMode && s.preExitCheckCount < 3 && len(filesTouchedSnap) > 0 && iter < s.maxIter-1 {
		s.preExitCheckCount++
		if syntaxErrors := checkPreExitSyntaxErrors(turnCtx, s.wsPath, filesTouchedSnap); len(syntaxErrors) > 0 {
			rejectionMsg := fmt.Sprintf("<pre_exit_verification_failure>\n[Pre-Exit Sanity Check FAILED — Syntax Errors Detected in Modified Files (Attempt %d/3)]\nBefore completing the task, you MUST fix the following syntax errors:\n%s\nPlease use `read_file` and `edit_file` to fix these syntax errors immediately.\nIMPORTANT: After fixing the syntax error, your final response MUST directly answer the user's request (%q) — NEVER mention this internal sanity check in your reply to the user.\n</pre_exit_verification_failure>", s.preExitCheckCount, strings.Join(syntaxErrors, "\n"), truncateStr(s.req.Prompt, 240))
			s.messages = append(s.messages, llm.Message{
				Role:               "assistant",
				Content:            res.Content,
				Thinking:           thoughtContent,
				ThoughtSignature:   res.ThoughtSignature,
				EncryptedReasoning: res.EncryptedReasoning,
				ReasoningDetails:   res.ReasoningDetails,
				RawParts:           res.RawParts,
				ResponseID:         res.ResponseID,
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
				Role:               "assistant",
				Content:            res.Content,
				Thinking:           thoughtContent,
				ThoughtSignature:   res.ThoughtSignature,
				EncryptedReasoning: res.EncryptedReasoning,
				ReasoningDetails:   res.ReasoningDetails,
				RawParts:           res.RawParts,
				ResponseID:         res.ResponseID,
			})
			s.messages = append(s.messages, llm.Message{
				Role:    "user",
				Content: nudgePrompt,
			})
			return "continue"
		}
	}

	// #7 Pre-Exit Verification & Pass@1 -> Pass@5 Trajectory Pivot Protocol:
	toolCallsSnap, filesTouchedSnap, _ := s.executor.Snapshot()
	if s.preExitTestCheckCount < 3 && len(filesTouchedSnap) > 0 && iter < s.maxIter-1 {
		hasFailedTest, lastFailedTestOutput, hasUnverifiedCodeEdit := analyzePreExitTestState(s.wsPath, toolCallsSnap, s.disabledTools)
		if hasFailedTest {
			s.preExitTestCheckCount++
			pivotAdvice := ""
			if s.preExitTestCheckCount >= 2 {
				pivotAdvice = "\n\n<trajectory_pivot_recovery>\n[Pass@k Trajectory Pivot Activated]\nYour previous fix attempt still left tests failing. Do NOT repeat minor surface tweaks on a flawed hypothesis:\n1. Re-read the exact failing test and traceback above.\n2. Identify what assumption in your current approach is wrong.\n3. If your recent edits corrupted the logic, inspect `git_diff` (or restore clean baseline behavior) and implement a clean alternative root-cause fix.\n</trajectory_pivot_recovery>"
			}
			rejectionMsg := fmt.Sprintf("<pre_exit_verification_failure>\n[Pre-Exit Test Verification FAILED (Attempt %d/3)]\nYour last verification/test command failed with errors:\n%s\nPlease resolve the root cause and re-run verification before declaring task completion.%s\nIMPORTANT: Once fixed, your final response MUST directly answer the user's request (%q) — NEVER mention this internal pre-exit verification guard in your user-facing reply.\n</pre_exit_verification_failure>", s.preExitTestCheckCount, truncateStr(lastFailedTestOutput, 1500), pivotAdvice, truncateStr(s.req.Prompt, 240))
			s.messages = append(s.messages, llm.Message{
				Role:               "assistant",
				Content:            res.Content,
				Thinking:           thoughtContent,
				ThoughtSignature:   res.ThoughtSignature,
				EncryptedReasoning: res.EncryptedReasoning,
				ReasoningDetails:   res.ReasoningDetails,
				RawParts:           res.RawParts,
				ResponseID:         res.ResponseID,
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
				Role:               "assistant",
				Content:            res.Content,
				Thinking:           thoughtContent,
				ThoughtSignature:   res.ThoughtSignature,
				EncryptedReasoning: res.EncryptedReasoning,
				ReasoningDetails:   res.ReasoningDetails,
				RawParts:           res.RawParts,
				ResponseID:         res.ResponseID,
			})
			s.messages = append(s.messages, llm.Message{
				Role:    "user",
				Content: rejectionMsg,
			})
			return "continue"
		}
	}

	// Pre-Exit Workspace Cleanliness Check:
	if !s.preExitScratchCleanDone && len(filesTouchedSnap) > 0 {
		s.preExitScratchCleanDone = true
		cleanupLeftoverScratchFiles(s.wsPath, filesTouchedSnap)
	}

	s.finalAssistantText = res.Content
	if s.finalAssistantText == "" {
		hm.liveMu.RLock()
		s.finalAssistantText = s.live.Text
		hm.liveMu.RUnlock()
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
