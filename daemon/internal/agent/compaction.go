package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unjess-daemon/internal/frontier"
	"unjess-daemon/internal/llm"
)

// pruneToolResultHeadTail implements Stage-1 model-free head+tail pruning (4096 head + 1024 tail)
// for tool outputs exceeding threshold (8192 chars), matching dsh-compaction-tool-result-pruner.
func pruneToolResultHeadTail(content string, threshold, headChars, tailChars int) (string, bool) {
	if len(content) <= threshold || len(content) <= headChars+tailChars+200 {
		return content, false
	}
	if strings.Contains(content, "[Stage-1 Pruned") || strings.Contains(content, "[Compacted older") {
		return content, false
	}
	omitted := len(content) - (headChars + tailChars)
	banner := fmt.Sprintf("\n... [Stage-1 Pruned %d middle characters (kept %d head + %d tail chars)] ...\n", omitted, headChars, tailChars)
	return content[:headChars] + banner + content[len(content)-tailChars:], true
}

// offloadOlderImages strips binary base64 image payloads from older messages outside the most recent
// 2 image-bearing messages, replacing them with a lightweight text marker so multimodal turns don't blow up context.
func offloadOlderImages(messages []llm.Message) int {
	var imgMsgIndices []int
	totalImages := 0
	for i := range messages {
		if len(messages[i].Images) > 0 {
			imgMsgIndices = append(imgMsgIndices, i)
			totalImages += len(messages[i].Images)
		}
	}
	if len(imgMsgIndices) <= 2 && totalImages <= 4 {
		return 0
	}
	keepFrom := len(imgMsgIndices) - 2
	if keepFrom < 0 {
		keepFrom = 0
	}
	offloadedCount := 0
	for _, msgIdx := range imgMsgIndices[:keepFrom] {
		var names []string
		for _, img := range messages[msgIdx].Images {
			if img.Name != "" {
				names = append(names, img.Name)
			} else {
				names = append(names, "image")
			}
			offloadedCount++
		}
		messages[msgIdx].Images = nil
		marker := fmt.Sprintf("[Offloaded image attachment(s): %s — re-read with read_file/view_image if needed]", strings.Join(names, ", "))
		if !strings.Contains(messages[msgIdx].Content, "[Offloaded image attachment") {
			if strings.TrimSpace(messages[msgIdx].Content) == "" {
				messages[msgIdx].Content = marker
			} else {
				messages[msgIdx].Content += "\n" + marker
			}
		}
	}
	return offloadedCount
}

const eightSectionCompactionPrompt = `<compaction-request>
Summarize the conversation so far into a structured <summary> checkpoint with these exact 8 sections:
### 1. Primary Request and Intent
### 2. Key Technical Concepts
### 3. Files and Code Sections Examined or Modified
### 4. Errors and Fixes
### 5. Problem Solving & Verifications Executed
### 6. All User Messages
### 7. Pending Tasks
### 8. Current Work & Next Step

Respond ONLY with the <summary>...</summary> block. Do not call any tools.
</compaction-request>`

// buildWarmPrefixCompactionRequest constructs a KV-cache-aligned summarization request that
// replays the exact SystemPrompt, Tools, and Messages prefix from the active agent turn
// and appends only the <compaction-request> user message at the tail (100% KV-cache prefix hit).
func buildWarmPrefixCompactionRequest(baseOpts llm.ChatOptions) llm.ChatOptions {
	clonedMsgs := make([]llm.Message, len(baseOpts.Messages), len(baseOpts.Messages)+1)
	copy(clonedMsgs, baseOpts.Messages)
	clonedMsgs = append(clonedMsgs, llm.Message{
		Role:    "user",
		Content: eightSectionCompactionPrompt,
	})
	req := baseOpts
	req.Messages = clonedMsgs
	return req
}

// computeCompactionBudgets calculates model-aware intra-turn pruning thresholds (in chars)
// and full auto-compaction trigger ceiling (in tokens, capped to prevent context rot on 1M+ windows).
func computeCompactionBudgets(model string, contextOverride int) (autoCompactTokens int, stage1Chars int, stage2Chars int) {
	limit := GetModelContextLimit(model, contextOverride)
	if limit <= 0 {
		limit = 32768
	}

	lower := strings.ToLower(model)
	// DeepSeek V4.1 Flash advertises a 1M context window, but starts experiencing context rot
	// and hallucinations well before 250k tokens in long tool-heavy coding sessions.
	// Compact & prune aggressively earlier so it stays sharp and reliable.
	if strings.Contains(lower, "deepseek-v4.1-flash") || strings.Contains(lower, "dsflash") {
		autoCompactTokens = 110000
		if contextOverride > 0 {
			if ov := int(float64(limit) * 0.65); ov < autoCompactTokens {
				autoCompactTokens = ov
			}
		}
		if autoCompactTokens < 16000 {
			autoCompactTokens = 16000
		}
		return autoCompactTokens, 200000, 320000
	}

	autoCompactTokens = int(float64(limit) * 0.65)
	if autoCompactTokens > 250000 {
		autoCompactTokens = 250000
	}
	if autoCompactTokens < 16000 {
		autoCompactTokens = 16000
	}

	// Stage-1 tool pruning: ~30% of window (in chars, ~4 chars/token), clamped [100k, 400k]
	stage1Chars = int(float64(limit) * 4.0 * 0.30)
	if stage1Chars < 100000 {
		stage1Chars = 100000
	}
	if stage1Chars > 400000 {
		stage1Chars = 400000
	}

	// Stage-2 fallback pruning: ~45% of window (in chars, ~4 chars/token), clamped [160k, 600k]
	stage2Chars = int(float64(limit) * 4.0 * 0.45)
	if stage2Chars < 160000 {
		stage2Chars = 160000
	}
	if stage2Chars > 600000 {
		stage2Chars = 600000
	}
	return autoCompactTokens, stage1Chars, stage2Chars
}

// estimateConversationUncompactedTokens mirrors the frontend composer context meter by estimating
// tokens across conv["turns"][compacted_up_to:] (plus compacted_summary and base system overhead).
func estimateConversationUncompactedTokens(conv map[string]any) int {
	tokens := 4780
	if conv == nil {
		return tokens
	}
	turns, _ := conv["turns"].([]any)
	startIdx := 0
	switch v := conv["compacted_up_to"].(type) {
	case int:
		startIdx = v
	case int64:
		startIdx = int(v)
	case float64:
		startIdx = int(v)
	}
	if startIdx < 0 || startIdx > len(turns) {
		startIdx = 0
	}
	if summary, _ := conv["compacted_summary"].(string); summary != "" {
		tokens += len(summary) / 4
	}
	for i := startIdx; i < len(turns); i++ {
		tm, ok := turns[i].(map[string]any)
		if !ok {
			continue
		}
		if txt, _ := tm["text"].(string); txt != "" {
			tokens += len(txt) / 4
		}
		if imgs, ok := tm["images"].([]any); ok && len(imgs) > 0 {
			tokens += len(imgs) * 1024
		}
		if tcs, ok := tm["toolCalls"].([]any); ok && len(tcs) > 0 {
			if raw, err := json.Marshal(tcs); err == nil {
				tokens += len(raw) / 4
			}
		}
	}
	return tokens
}

// estimateMessagesTokens approximates total input tokens for systemPrompt + messages (~4 chars/token + images).
func estimateMessagesTokens(systemPrompt string, messages []llm.Message) int {
	totalChars := len(systemPrompt)
	imageTokens := 0
	for i := range messages {
		totalChars += len(messages[i].Content) + len(messages[i].Thinking)
		for _, tc := range messages[i].ToolCalls {
			totalChars += len(tc.Name) + 64
			for k, v := range tc.Arguments {
				totalChars += len(k) + len(fmt.Sprint(v))
			}
		}
		imageTokens += len(messages[i].Images) * 1024
	}
	return (totalChars / 4) + imageTokens
}

// isContextLengthError detects provider context/prompt-too-long overflow errors across OpenAI, Anthropic, Gemini, and Ollama.
func isContextLengthError(err error) bool {
	if err == nil {
		return false
	}
	low := strings.ToLower(err.Error())
	patterns := []string{
		"context_length_exceeded",
		"exceed_context_size_error",
		"exceeds the available context size",
		"maximum context length",
		"context window",
		"prompt is too long",
		"tooManyTokens",
		"too many tokens",
		"exceeds the maximum",
		"input length",
		"token limit exceeded",
		"request too large",
	}
	for _, pat := range patterns {
		if strings.Contains(low, pat) {
			return true
		}
	}
	return false
}

// findSafeTailStart adjusts a desired tail slice start index backward so we never orphan a tool response
// from its preceding assistant tool_calls message.
func findSafeTailStart(messages []llm.Message, minKeep int) int {
	n := len(messages)
	if n <= minKeep {
		return 0
	}
	start := n - minKeep
	if start < 1 {
		start = 1
	}
	for start > 1 && messages[start].Role == "tool" {
		start--
	}
	return start
}

// buildDeterministicSummaryFromMessages extracts key decisions, touched files, commands, and user prompts
// without making an LLM request (used as overflow/offline fallback).
func buildDeterministicSummaryFromMessages(older []llm.Message) string {
	var userMsgs []string
	var filesList []string
	filesSeen := make(map[string]bool)
	var cmds []string
	var lastAssistant string

	for _, m := range older {
		switch m.Role {
		case "user":
			c := strings.TrimSpace(m.Content)
			if c != "" {
				if len(c) > 350 {
					c = c[:350] + "..."
				}
				userMsgs = append(userMsgs, "- "+c)
			}
		case "assistant":
			if txt := strings.TrimSpace(m.Content); txt != "" {
				if len(txt) > 500 {
					txt = txt[:500] + "..."
				}
				lastAssistant = txt
			}
			for _, tc := range m.ToolCalls {
				if tc.Name == "read_file" || tc.Name == "edit_file" || tc.Name == "write_file" {
					if p, ok := tc.Arguments["path"].(string); ok && p != "" && !filesSeen[p] {
						filesSeen[p] = true
						filesList = append(filesList, fmt.Sprintf("- `%s` (%s)", p, tc.Name))
					}
				} else if tc.Name == "run_command" {
					if cmd, ok := tc.Arguments["command"].(string); ok && cmd != "" {
						if len(cmd) > 120 {
							cmd = cmd[:120] + "..."
						}
						cmds = append(cmds, "- `"+cmd+"`")
					}
				}
			}
		}
	}

	var sb strings.Builder
	sb.WriteString("<summary>\n### 1. Primary Request and Intent\n")
	if len(userMsgs) > 0 {
		sb.WriteString(userMsgs[0] + "\n\n")
	} else {
		sb.WriteString("- Ongoing coding session.\n\n")
	}
	sb.WriteString("### 3. Files and Code Sections Examined or Modified\n")
	if len(filesList) > 0 {
		if len(filesList) > 25 {
			filesList = filesList[len(filesList)-25:]
		}
		sb.WriteString(strings.Join(filesList, "\n") + "\n\n")
	} else {
		sb.WriteString("- (None recorded in older turns)\n\n")
	}
	sb.WriteString("### 5. Problem Solving & Verifications Executed\n")
	if len(cmds) > 0 {
		if len(cmds) > 15 {
			cmds = cmds[len(cmds)-15:]
		}
		sb.WriteString(strings.Join(cmds, "\n") + "\n\n")
	} else {
		sb.WriteString("- (None recorded in older turns)\n\n")
	}
	sb.WriteString("### 6. All User Messages\n")
	if len(userMsgs) > 0 {
		if len(userMsgs) > 12 {
			userMsgs = userMsgs[len(userMsgs)-12:]
		}
		sb.WriteString(strings.Join(userMsgs, "\n") + "\n\n")
	} else {
		sb.WriteString("- (None)\n\n")
	}
	sb.WriteString("### 8. Current Work & Next Step\n")
	if lastAssistant != "" {
		sb.WriteString(lastAssistant + "\n")
	} else {
		sb.WriteString("- Continue from preserved recent messages.\n")
	}
	sb.WriteString("</summary>")
	return sb.String()
}

// compactLiveLoopMessages compacts older loop messages into a structured summary checkpoint while preserving
// the original user prompt and recent coherent tool-call/result pairs. When emergencyDeterministicOnly is false,
// it uses buildWarmPrefixCompactionRequest to generate a semantic LLM summary and falls back to deterministic extraction.
func compactLiveLoopMessages(ctx context.Context, baseOpts llm.ChatOptions, messages []llm.Message, systemPrompt string, emergencyDeterministicOnly bool) ([]llm.Message, bool, int, int) {
	minKeepTail := 6
	if emergencyDeterministicOnly {
		minKeepTail = 2
	}
	if len(messages) <= minKeepTail+1 {
		return messages, false, 0, 0
	}

	beforeTokens := estimateMessagesTokens(systemPrompt, messages)
	tailStart := findSafeTailStart(messages, minKeepTail)
	if tailStart <= 1 {
		return messages, false, beforeTokens, beforeTokens
	}

	older := messages[:tailStart]
	tail := messages[tailStart:]

	summaryText := ""
	if !emergencyDeterministicOnly {
		warmReq := buildWarmPrefixCompactionRequest(baseOpts)
		warmCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
		res, err := llm.ChatStream(warmCtx, warmReq, llm.StreamCallbacks{})
		cancel()
		if err == nil {
			cand := strings.TrimSpace(res.Content)
			if startIdx := strings.Index(cand, "<summary>"); startIdx != -1 {
				if endIdx := strings.Index(cand[startIdx:], "</summary>"); endIdx != -1 {
					cand = cand[startIdx : startIdx+endIdx+len("</summary>")]
				}
			}
			if len(cand) > 40 {
				summaryText = cand
			}
		}
	}

	if summaryText == "" {
		summaryText = buildDeterministicSummaryFromMessages(older)
	}

	// Preserve original task prompt cleanly alongside compacted summary checkpoint
	initialTask := strings.TrimSpace(messages[0].Content)
	if len(initialTask) > 2500 {
		initialTask = initialTask[:2500] + "\n... [truncated]"
	}
	checkpointContent := fmt.Sprintf("[Initial User Task]:\n%s\n\n[Auto-Compacted Context Summary — earlier turns compressed to preserve working memory]:\n%s", initialTask, summaryText)

	compacted := make([]llm.Message, 0, len(tail)+2)
	compacted = append(compacted, llm.Message{
		Role:    "user",
		Content: checkpointContent,
	})
	if len(tail) > 0 && tail[0].Role == "user" {
		compacted = append(compacted, llm.Message{
			Role:    "assistant",
			Content: "Understood. Continuing from the compacted context checkpoint.",
		})
	}
	if emergencyDeterministicOnly {
		// Also cap any oversized tool results inside the kept tail so overflow retries cannot re-send megabytes.
		for i := range tail {
			if tail[i].Role == "tool" && len(tail[i].Content) > 40000 {
				if pruned, changed := pruneToolResultHeadTail(tail[i].Content, 40000, 16000, 8000); changed {
					tail[i].Content = pruned
				}
			}
		}
	}
	compacted = append(compacted, tail...)

	afterTokens := estimateMessagesTokens(systemPrompt, compacted)
	return compacted, true, beforeTokens, afterTokens
}

// enforceHardContextBudget guarantees that no individual tool output or combined message payload
// exceeds targetMaxTokens (even when len(messages) is small, e.g. 1-2 tool calls returning megabytes).
func enforceHardContextBudget(systemPrompt string, messages []llm.Message, targetMaxTokens int) (bool, int, int) {
	if len(messages) == 0 || targetMaxTokens <= 0 {
		return false, 0, 0
	}
	beforeTok := estimateMessagesTokens(systemPrompt, messages)
	changed := false

	// Step 1: Always cap any individual tool message > 160 KB (~40k tokens) regardless of message count.
	const maxSingleToolChars = 160000
	for i := range messages {
		if messages[i].Role == "tool" && len(messages[i].Content) > maxSingleToolChars {
			if pruned, ok := pruneToolResultHeadTail(messages[i].Content, maxSingleToolChars, 80000, 20000); ok {
				messages[i].Content = pruned
				changed = true
			}
		}
	}

	// Step 2: If total estimated tokens still exceed targetMaxTokens, progressively shrink tool results
	// (including recent ones) and then oversized non-system messages until safely within budget.
	if estimateMessagesTokens(systemPrompt, messages) > targetMaxTokens {
		passes := []struct {
			threshold int
			head      int
			tail      int
		}{
			{40000, 16000, 6000},
			{12000, 5000, 2000},
			{4000, 1800, 600},
		}
		for _, p := range passes {
			if estimateMessagesTokens(systemPrompt, messages) <= targetMaxTokens {
				break
			}
			for i := range messages {
				if messages[i].Role == "tool" && len(messages[i].Content) > p.threshold {
					if pruned, ok := pruneToolResultHeadTail(messages[i].Content, p.threshold, p.head, p.tail); ok {
						messages[i].Content = pruned
						changed = true
					}
				}
			}
		}
	}

	// Step 3: Last-resort cap on oversized user/assistant messages (e.g. huge pasted docs/attachments)
	if estimateMessagesTokens(systemPrompt, messages) > targetMaxTokens {
		maxMsgChars := (targetMaxTokens * 3) / len(messages)
		if maxMsgChars < 4000 {
			maxMsgChars = 4000
		}
		for i := range messages {
			if len(messages[i].Content) > maxMsgChars {
				head := maxMsgChars * 2 / 3
				tail := maxMsgChars - head
				if pruned, ok := pruneToolResultHeadTail(messages[i].Content, maxMsgChars, head, tail); ok {
					messages[i].Content = pruned
					changed = true
				}
			}
		}
	}

	afterTok := estimateMessagesTokens(systemPrompt, messages)
	return changed, beforeTok, afterTok
}

// compactMessagesSmartly performs Two-Stage KV-cache-friendly intra-turn context management
// using baseline 100k / 160k character thresholds.
func compactMessagesSmartly(messages []llm.Message) {
	compactMessagesSmartlyWithThresholds(messages, 100000, 160000)
}

// compactMessagesSmartlyWithThresholds performs Two-Stage KV-cache-friendly intra-turn context management:
//  0. Multimodal Image Offload: Offloads base64 image payloads from older messages beyond the last 2 image turns.
//  1. Superseded File-Read Micro-Compaction: Compacts an older read_file output only if the exact same file range header appears in a newer read_file.
//  2. Stage-1 Model-Free Tool-Result Pruner (dsh parity): When total chars > stage1CharThreshold, prunes older tool outputs > 8192 chars to 4096 head + 1024 tail.
//     If Stage-1 brings total chars below the Stage-2 threshold (stage2CharThreshold), Stage-2 aggressive compaction is skipped entirely.
//  3. Stage-2 Fallback Compaction: Only runs if context still exceeds stage2CharThreshold after Stage-1 pruning.
func compactMessagesSmartlyWithThresholds(messages []llm.Message, stage1CharThreshold int, stage2CharThreshold int) {
	// Rule 0: Offload older image attachments beyond the newest 2 image-bearing messages
	offloadOlderImages(messages)

	var toolIndices []int
	readFileHeaderNewestIdx := make(map[string]int)

	for i := range messages {
		if messages[i].Role == "tool" {
			toolIndices = append(toolIndices, i)
			if messages[i].ToolName == "read_file" && strings.HasPrefix(messages[i].Content, "File: ") {
				if nl := strings.IndexByte(messages[i].Content, '\n'); nl > 0 {
					header := strings.TrimSpace(messages[i].Content[:nl])
					readFileHeaderNewestIdx[header] = i
				}
			}
		}
	}

	// Rule 1: Superseded exact read_file range micro-compaction (older than last 4 tool calls)
	if len(toolIndices) > 4 {
		cutoff := toolIndices[len(toolIndices)-4]
		for _, idx := range toolIndices {
			if idx >= cutoff {
				break
			}
			if messages[idx].ToolName == "read_file" && strings.HasPrefix(messages[idx].Content, "File: ") {
				if nl := strings.IndexByte(messages[idx].Content, '\n'); nl > 0 {
					header := strings.TrimSpace(messages[idx].Content[:nl])
					if newestIdx, ok := readFileHeaderNewestIdx[header]; ok && newestIdx > idx && len(messages[idx].Content) > 400 {
						messages[idx].Content = fmt.Sprintf("%s\n[Superseded read_file output compacted — newer read of this exact file range is present at a later step]", header)
					}
				}
			}
		}
	}

	totalChars := 0
	for i := range messages {
		totalChars += len(messages[i].Content)
	}

	// Stage 1: Model-Free Tool-Result Pruner (4096 head + 1024 tail for tool results > 8192 chars older than last 6 tool calls)
	if stage1CharThreshold <= 0 {
		stage1CharThreshold = 100000
	}
	if totalChars > stage1CharThreshold && len(toolIndices) > 6 {
		stage1Older := toolIndices[:len(toolIndices)-6]
		for _, idx := range stage1Older {
			if pruned, changed := pruneToolResultHeadTail(messages[idx].Content, 8192, 4096, 1024); changed {
				messages[idx].Content = pruned
			}
		}
		totalChars = 0
		for i := range messages {
			totalChars += len(messages[i].Content)
		}
	}

	// Stage 2: Aggressive compaction (only if Stage 1 did not reclaim enough budget)
	if stage2CharThreshold <= 0 {
		stage2CharThreshold = 160000
	}
	if totalChars <= stage2CharThreshold || len(toolIndices) <= 8 {
		return
	}

	olderIndices := toolIndices[:len(toolIndices)-8]
	for _, idx := range olderIndices {
		toolName := messages[idx].ToolName
		if toolName == "" {
			toolName = "tool"
		}
		if toolName == "read_file" {
			if len(messages[idx].Content) > 8000 {
				messages[idx].Content = frontier.CompactOldToolOutput(toolName, messages[idx].Content, 6000)
			}
		} else {
			if len(messages[idx].Content) > 3000 {
				messages[idx].Content = frontier.CompactOldToolOutput(toolName, messages[idx].Content, 2400)
			}
		}
	}
}
