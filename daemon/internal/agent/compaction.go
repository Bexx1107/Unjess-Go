package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"
	"unjess-daemon/internal/frontier"
	"unjess-daemon/internal/llm"
	"unjess-daemon/internal/modelreg"
)

// CompactionUsageFn records token usage billed during compaction LLM calls.
type CompactionUsageFn func(model, provider string, inputTokens, outputTokens, cacheReadTokens, cacheWriteTokens int)

// CompactionResult captures the outcome and telemetry of a live-loop compaction attempt.
type CompactionResult struct {
	Messages     []llm.Message
	Compacted    bool
	Mode         string // "llm" | "responses_compact" | "fallback_deterministic" | ""
	BeforeTokens int
	AfterTokens  int
	SummaryLen   int
	UsedFallback bool
	Error        error
}

// pruneToolResultHeadTail implements Stage-1 model-free head+tail pruning with reversible disk offload
// so pruned middle bytes can always be re-read from ~/.unjess/logs/.
func pruneToolResultHeadTail(content string, threshold, headChars, tailChars int) (string, bool) {
	return pruneToolResultHeadTailWithLog("tool", content, threshold, headChars, tailChars)
}

func pruneToolResultHeadTailWithLog(toolName, content string, threshold, headChars, tailChars int) (string, bool) {
	if len(content) <= threshold || len(content) <= headChars+tailChars+200 {
		return content, false
	}
	if strings.Contains(content, "[Stage-1 Pruned") || strings.Contains(content, "[Compacted older") {
		return content, false
	}
	if headChars < 0 {
		headChars = 0
	}
	if tailChars < 0 {
		tailChars = 0
	}
	omitted := len(content) - (headChars + tailChars)
	logPath := ""
	if toolName != "" {
		logPath = frontier.SaveToolOutputLog(toolName, content)
	}
	pointer := ""
	if logPath != "" {
		pointer = fmt.Sprintf(" — full output saved to %s", logPath)
	}
	banner := fmt.Sprintf("\n... [Stage-1 Pruned %d middle characters (kept %d head + %d tail chars)%s] ...\n", omitted, headChars, tailChars, pointer)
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

// trimOldUnsignedThinking trims large reasoning traces from older assistant messages
// ONLY when they carry no cryptographic signature / encrypted reasoning blob.
func trimOldUnsignedThinking(messages []llm.Message, keepRecentAssistant int) int {
	if keepRecentAssistant <= 0 {
		keepRecentAssistant = 4
	}
	var assistantIndices []int
	for i := range messages {
		if messages[i].Role == "assistant" {
			assistantIndices = append(assistantIndices, i)
		}
	}
	if len(assistantIndices) <= keepRecentAssistant {
		return 0
	}
	trimmed := 0
	cutoff := len(assistantIndices) - keepRecentAssistant
	for _, idx := range assistantIndices[:cutoff] {
		m := &messages[idx]
		if m.EncryptedReasoning != "" || m.ThoughtSignature != "" || len(m.ReasoningDetails) > 0 {
			continue
		}
		if len(m.Thinking) > 1200 {
			m.Thinking = m.Thinking[:400] + "\n... [older thinking trimmed during watermark compaction]"
			trimmed++
		}
	}
	return trimmed
}

const eightSectionCompactionPrompt = `<compaction-request>
Summarize the conversation so far into a high-fidelity, lossless <summary> checkpoint with these exact 9 sections:
### 1. Primary Request and Intent
(Preserve verbatim goals and EVERY negative constraint such as "do not modify X" or "strictly stay in Y".)
### 2. Key Technical Concepts
(Architecture invariants, API contracts, model/runtime facts, exact symbols and types verified.)
### 3. Files and Code Sections Examined or Modified
(Exact file paths, line ranges, modified vs read-only status, and key changes/diffs.)
### 4. Errors and Fixes
(Exact failing error messages, stack trace lines, root causes, and fixes applied or still open.)
### 5. Problem Solving & Verifications Executed
(Exact commands run, exit statuses, test results, and what remains unverified.)
### 6. All User Messages
(Concise verbatim preservation of every user instruction and constraint.)
### 7. Pending Tasks
(Open todo items, remaining requirements, and blockers.)
### 8. Current Work & Next Step
(Exact state right now and the concrete immediate next tool call/action.)
### 9. Active Constraints & Scratch Paths
(Protected files, approval gates, disk log pointers for offloaded outputs, and temporary files.)

Respond ONLY with the <summary>...</summary> block. Do not call any tools.
</compaction-request>`

const minWarmCompactionMaxTokens = 8192
const warmCompactionTimeout = 120 * time.Second

// buildWarmPrefixCompactionRequest constructs a KV-cache-aligned summarization request that
// replays the exact SystemPrompt, Tools, and Messages prefix from the active agent turn,
// disables tool calls (ToolChoice: "none"), guarantees >= 8192 output tokens so reasoning
// cannot starve <summary>, and preserves ReasoningEffort so caches remain warm.
func buildWarmPrefixCompactionRequest(baseOpts llm.ChatOptions) llm.ChatOptions {
	clonedMsgs := make([]llm.Message, len(baseOpts.Messages), len(baseOpts.Messages)+1)
	copy(clonedMsgs, baseOpts.Messages)
	clonedMsgs = append(clonedMsgs, llm.Message{
		Role:    "user",
		Content: eightSectionCompactionPrompt,
	})
	req := baseOpts
	req.Messages = clonedMsgs
	req.ToolChoice = "none"
	if req.MaxTokens < minWarmCompactionMaxTokens {
		req.MaxTokens = minWarmCompactionMaxTokens
	}
	if req.TimeoutSec < warmCompactionTimeout.Seconds() {
		req.TimeoutSec = warmCompactionTimeout.Seconds()
	}
	return req
}

// computeCompactionBudgetsWithOverrides calculates canonical modelreg-backed compaction budgets
// applying optional context window and auto-compact overrides.
func computeCompactionBudgetsWithOverrides(provider, model string, contextOverride, autoCompactOverride int) (autoCompactTokens int, stage1Chars int, stage2Chars int) {
	resolvedProvider := modelreg.DetectProvider(model, provider)
	spec := modelreg.LookupWithOverrides(resolvedProvider, model, modelreg.Overrides{
		ContextWindowOverride: contextOverride,
		AutoCompactOverride:   autoCompactOverride,
	})
	autoCompactTokens = spec.AutoCompactTokens
	if autoCompactTokens <= 0 {
		autoCompactTokens = modelreg.AutoCompactBudget(resolvedProvider, model, contextOverride)
	}
	stage1Chars = spec.Stage1PruneChars
	stage2Chars = spec.Stage2PruneChars
	if stage1Chars <= 0 {
		stage1Chars = int(float64(autoCompactTokens) * 4.0 * 0.55)
	}
	if stage2Chars <= 0 {
		stage2Chars = int(float64(autoCompactTokens) * 4.0 * 0.80)
	}
	return autoCompactTokens, stage1Chars, stage2Chars
}

// computeCompactionBudgetsForProvider calculates canonical modelreg-backed compaction budgets.
func computeCompactionBudgetsForProvider(provider, model string, contextOverride int) (autoCompactTokens int, stage1Chars int, stage2Chars int) {
	return computeCompactionBudgetsWithOverrides(provider, model, contextOverride, 0)
}

// computeCompactionBudgets calculates modelreg-backed intra-turn pruning thresholds (in chars)
// and per-model auto-compaction trigger ceiling (in tokens).
func computeCompactionBudgets(model string, contextOverride int) (autoCompactTokens int, stage1Chars int, stage2Chars int) {
	return computeCompactionBudgetsForProvider("", model, contextOverride)
}

func extractFilePathArg(args map[string]any) string {
	for _, k := range []string{"path", "file_path", "target_file", "file"} {
		if p, ok := args[k].(string); ok {
			p = strings.TrimSpace(p)
			if p != "" {
				return p
			}
		}
	}
	return ""
}

// estimateConversationUncompactedTokens estimates tokens across conv["turns"][compacted_up_to:]
// plus compacted_summary, attachments, images, tool calls, and shared base overhead.
func estimateConversationUncompactedTokens(conv map[string]any) int {
	tokens := modelreg.DefaultBaseOverheadTokens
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
		if think, _ := tm["thinking"].(string); think != "" {
			tokens += len(think) / 4
		}
		if imgs, ok := tm["images"].([]any); ok && len(imgs) > 0 {
			tokens += len(imgs) * 1024
		}
		if atts, ok := tm["attachments"].([]any); ok && len(atts) > 0 {
			if raw, err := json.Marshal(atts); err == nil {
				tokens += len(raw) / 4
			}
		}
		tcs, ok := tm["toolCalls"].([]any)
		if !ok {
			tcs, _ = tm["tool_calls"].([]any)
		}
		if len(tcs) > 0 {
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
		totalChars += len(messages[i].Content) + len(messages[i].Thinking) + len(messages[i].EncryptedReasoning)
		for _, tc := range messages[i].ToolCalls {
			totalChars += len(tc.Name) + 64
			if len(tc.Arguments) > 0 {
				if raw, err := json.Marshal(tc.Arguments); err == nil {
					totalChars += len(raw)
				}
			}
		}
		imageTokens += len(messages[i].Images) * 1024
	}
	return (totalChars / 4) + imageTokens
}

// estimateFullTurnTokens measures the real full-turn token footprint including systemPrompt,
// unwrapped toolDefs (incl. EagerTools), Thinking, ToolCalls JSON, EncryptedReasoning, and Images.
func estimateFullTurnTokens(systemPrompt string, toolDefs []map[string]any, messages []llm.Message, provider, model string) int {
	charsPerToken := 4.0
	if model != "" {
		spec := modelreg.Lookup(modelreg.DetectProvider(model, provider), model)
		if spec.CharsPerToken > 0 {
			charsPerToken = spec.CharsPerToken
		}
	}
	sysTok := int(float64(len(systemPrompt)) / charsPerToken)
	toolTok := estimateToolDefsTokens(toolDefs, charsPerToken)
	msgChars := 0
	imageTokens := 0
	for i := range messages {
		msgChars += len(messages[i].Content) + len(messages[i].Thinking) + len(messages[i].EncryptedReasoning)
		if len(messages[i].ReasoningDetails) > 0 {
			msgChars += len(messages[i].ReasoningDetails)
		}
		for _, tc := range messages[i].ToolCalls {
			msgChars += len(tc.Name) + 64
			if len(tc.Arguments) > 0 {
				if raw, err := json.Marshal(tc.Arguments); err == nil {
					msgChars += len(raw)
				}
			}
		}
		imageTokens += len(messages[i].Images) * 1024
	}
	return sysTok + toolTok + int(float64(msgChars)/charsPerToken) + imageTokens
}

// estimateMessageRoleBreakdown returns token counts grouped by role/category for unified telemetry.
func estimateMessageRoleBreakdown(messages []llm.Message) (userTok, assistantTok, toolOutTok, attachmentTok int) {
	for i := range messages {
		m := &messages[i]
		switch m.Role {
		case "user":
			userTok += len(m.Content) / 4
			attachmentTok += len(m.Images) * 1024
		case "assistant":
			chars := len(m.Content) + len(m.Thinking) + len(m.EncryptedReasoning)
			for _, tc := range m.ToolCalls {
				chars += len(tc.Name) + 64
				if len(tc.Arguments) > 0 {
					if raw, err := json.Marshal(tc.Arguments); err == nil {
						chars += len(raw)
					}
				}
			}
			assistantTok += chars / 4
		case "tool":
			toolOutTok += len(m.Content) / 4
		}
	}
	return userTok, assistantTok, toolOutTok, attachmentTok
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
		"toomanytokens",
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

// buildDeterministicSummaryFromMessages extracts key decisions, touched files (all arg aliases),
// technical concepts, errors/fixes, commands, todos, negative constraints, and user prompts
// without making an LLM request (used strictly as fallback when LLM compaction fails).
func buildDeterministicSummaryFromMessages(older []llm.Message) string {
	var userMsgs []string
	var constraints []string
	constraintsSeen := make(map[string]bool)
	var concepts []string
	conceptsSeen := make(map[string]bool)
	var filesList []string
	filesSeen := make(map[string]bool)
	var errorsList []string
	var cmds []string
	var pendingTodos []string
	var lastAssistant string

	addConcept := func(c string) {
		if c != "" && !conceptsSeen[c] {
			conceptsSeen[c] = true
			concepts = append(concepts, "- "+c)
		}
	}

	for _, m := range older {
		switch m.Role {
		case "user":
			c := strings.TrimSpace(m.Content)
			if c != "" {
				for _, line := range strings.Split(c, "\n") {
					low := strings.ToLower(strings.TrimSpace(line))
					if strings.Contains(low, "do not ") || strings.Contains(low, "never ") || strings.Contains(low, "must not ") || strings.Contains(low, "don't ") {
						trimmed := truncateStr(strings.TrimSpace(line), 220)
						if trimmed != "" && !constraintsSeen[trimmed] {
							constraintsSeen[trimmed] = true
							constraints = append(constraints, "- "+trimmed)
						}
					}
				}
				if len(c) > 600 {
					c = c[:600] + "..."
				}
				userMsgs = append(userMsgs, "- "+c)
			}
		case "assistant":
			if txt := strings.TrimSpace(m.Content); txt != "" {
				if len(txt) > 900 {
					txt = txt[:900] + "..."
				}
				lastAssistant = txt
			}
			for _, tc := range m.ToolCalls {
				switch tc.Name {
				case "read_file", "edit_file", "write_file", "ast_edit_symbol", "ast_rename_symbol":
					if p := extractFilePathArg(tc.Arguments); p != "" {
						key := p + ":" + tc.Name
						if !filesSeen[key] {
							filesSeen[key] = true
							filesList = append(filesList, fmt.Sprintf("- `%s` (%s)", p, tc.Name))
						}
						if extIdx := strings.LastIndex(p, "."); extIdx != -1 && extIdx < len(p)-1 {
							ext := strings.ToLower(p[extIdx:])
							if len(ext) <= 8 && !strings.ContainsAny(ext, `/\ `) {
								addConcept(fmt.Sprintf("File type touched: `%s`", ext))
							}
						}
					}
				case "run_command":
					if cmd, ok := tc.Arguments["command"].(string); ok && cmd != "" {
						if len(cmd) > 160 {
							cmd = cmd[:160] + "..."
						}
						cmds = append(cmds, "- `"+cmd+"`")
					}
				case "mcp_call":
					srv := strings.TrimSpace(fmt.Sprint(tc.Arguments["server"]))
					tn := strings.TrimSpace(fmt.Sprint(tc.Arguments["tool"]))
					if srv != "" && tn != "" {
						addConcept(fmt.Sprintf("MCP tool used: `%s/%s`", srv, tn))
					}
				case "todo_write":
					if rawTodos, ok := tc.Arguments["todos"].([]any); ok {
						pendingTodos = nil
						for _, item := range rawTodos {
							if im, ok := item.(map[string]any); ok {
								content := strings.TrimSpace(fmt.Sprint(im["content"]))
								st := strings.TrimSpace(fmt.Sprint(im["status"]))
								if content != "" {
									pendingTodos = append(pendingTodos, fmt.Sprintf("- [%s] %s", st, content))
								}
							}
						}
					}
				}
			}
		case "tool":
			c := strings.TrimSpace(m.Content)
			low := strings.ToLower(c)
			if strings.HasPrefix(low, "error") || strings.Contains(low, "fail:") || strings.Contains(low, "failed") ||
				strings.Contains(low, "exception") || strings.Contains(low, "panic:") || strings.Contains(low, "syntaxerror") ||
				strings.Contains(low, "exit status") || strings.Contains(low, "assertionerror") {
				snippet := truncateStr(strings.ReplaceAll(c, "\n", " | "), 260)
				errorsList = append(errorsList, fmt.Sprintf("- `%s`: %s", m.ToolName, snippet))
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
	sb.WriteString("### 2. Key Technical Concepts\n")
	if len(concepts) > 0 {
		if len(concepts) > 15 {
			concepts = concepts[len(concepts)-15:]
		}
		sb.WriteString(strings.Join(concepts, "\n") + "\n\n")
	} else {
		sb.WriteString("- Active workspace engineering session.\n\n")
	}
	sb.WriteString("### 3. Files and Code Sections Examined or Modified\n")
	if len(filesList) > 0 {
		if len(filesList) > 40 {
			filesList = filesList[len(filesList)-40:]
		}
		sb.WriteString(strings.Join(filesList, "\n") + "\n\n")
	} else {
		sb.WriteString("- (None recorded in older turns)\n\n")
	}
	sb.WriteString("### 4. Errors and Fixes\n")
	if len(errorsList) > 0 {
		if len(errorsList) > 12 {
			errorsList = errorsList[len(errorsList)-12:]
		}
		sb.WriteString(strings.Join(errorsList, "\n") + "\n\n")
	} else {
		sb.WriteString("- (No errors captured in older turns)\n\n")
	}
	sb.WriteString("### 5. Problem Solving & Verifications Executed\n")
	if len(cmds) > 0 {
		if len(cmds) > 20 {
			cmds = cmds[len(cmds)-20:]
		}
		sb.WriteString(strings.Join(cmds, "\n") + "\n\n")
	} else {
		sb.WriteString("- (None recorded in older turns)\n\n")
	}
	sb.WriteString("### 6. All User Messages\n")
	if len(userMsgs) > 0 {
		if len(userMsgs) > 20 {
			userMsgs = userMsgs[len(userMsgs)-20:]
		}
		sb.WriteString(strings.Join(userMsgs, "\n") + "\n\n")
	} else {
		sb.WriteString("- (None)\n\n")
	}
	sb.WriteString("### 7. Pending Tasks\n")
	if len(pendingTodos) > 0 {
		sb.WriteString(strings.Join(pendingTodos, "\n") + "\n\n")
	} else {
		sb.WriteString("- Check preserved recent messages and PLAN.md for remaining items.\n\n")
	}
	sb.WriteString("### 8. Current Work & Next Step\n")
	if lastAssistant != "" {
		sb.WriteString(lastAssistant + "\n\n")
	} else {
		sb.WriteString("- Continue from preserved recent messages.\n\n")
	}
	sb.WriteString("### 9. Active Constraints & Scratch Paths\n")
	if len(constraints) > 0 {
		if len(constraints) > 12 {
			constraints = constraints[len(constraints)-12:]
		}
		sb.WriteString(strings.Join(constraints, "\n") + "\n")
	} else {
		sb.WriteString("- Preserve existing workspace constraints and verify modified files before concluding.\n")
	}
	sb.WriteString("</summary>")
	return sb.String()
}

func extractSummaryBlock(raw string) string {
	cand := strings.TrimSpace(raw)
	if startIdx := strings.Index(cand, "<summary>"); startIdx != -1 {
		if endIdx := strings.Index(cand[startIdx:], "</summary>"); endIdx != -1 {
			cand = cand[startIdx : startIdx+endIdx+len("</summary>")]
		}
	}
	return strings.TrimSpace(cand)
}

func extractTextFromResponsesOutput(output []map[string]any) string {
	var parts []string
	for _, item := range output {
		if typ, _ := item["type"].(string); typ == "message" {
			if content, ok := item["content"].([]any); ok {
				for _, c := range content {
					if cm, ok := c.(map[string]any); ok {
						if t, _ := cm["text"].(string); strings.TrimSpace(t) != "" {
							parts = append(parts, strings.TrimSpace(t))
						}
					}
				}
			}
		}
	}
	return strings.Join(parts, "\n")
}

// compactLiveLoopMessages preserves the legacy 4-value return contract while routing through compactLiveLoopMessagesDetailed.
func compactLiveLoopMessages(ctx context.Context, baseOpts llm.ChatOptions, messages []llm.Message, systemPrompt string, emergencyDeterministicOnly bool) ([]llm.Message, bool, int, int) {
	res := compactLiveLoopMessagesDetailed(ctx, baseOpts, messages, systemPrompt, nil, emergencyDeterministicOnly, nil)
	return res.Messages, res.Compacted, res.BeforeTokens, res.AfterTokens
}

// compactLiveLoopMessagesDetailed compacts older loop messages into a structured checkpoint while preserving
// the original user prompt and recent coherent tool-call/result pairs.
// When emergencyDeterministicOnly is false:
//  1. On WireModeResponses, attempts OpenAI server-side CompactResponses first (falling back locally if unsupported).
//  2. Runs warm-prefix LLM summarization (MaxTokens >= 8192, ToolChoice: "none", 120s timeout, preserving ReasoningEffort) with 1 retry.
//  3. Bills EVERY LLM / Responses compaction call through recordUsage.
//  4. Falls back to deterministic extraction ONLY if LLM fails after retry, marking Mode="fallback_deterministic".
func compactLiveLoopMessagesDetailed(
	ctx context.Context,
	baseOpts llm.ChatOptions,
	messages []llm.Message,
	systemPrompt string,
	toolDefs []map[string]any,
	emergencyDeterministicOnly bool,
	recordUsage CompactionUsageFn,
) CompactionResult {
	minKeepTail := 6
	if emergencyDeterministicOnly {
		minKeepTail = 2
	}
	if len(messages) <= minKeepTail+1 {
		return CompactionResult{Messages: messages, Compacted: false}
	}

	beforeTokens := estimateFullTurnTokens(systemPrompt, toolDefs, messages, baseOpts.Provider, baseOpts.Model)
	tailStart := findSafeTailStart(messages, minKeepTail)
	if tailStart <= 1 {
		return CompactionResult{Messages: messages, Compacted: false, BeforeTokens: beforeTokens, AfterTokens: beforeTokens}
	}

	older := messages[:tailStart]
	tail := messages[tailStart:]

	initialTask := strings.TrimSpace(messages[0].Content)
	if len(initialTask) > 4000 {
		initialTask = initialTask[:4000] + "\n... [truncated]"
	}

	mode := ""
	summaryText := ""
	usedFallback := false
	var lastErr error

	// Path 1: Optional OpenAI Responses server-side compaction (WireModeResponses)
	if !emergencyDeterministicOnly && modelreg.ProviderWireMode(baseOpts.Provider) == modelreg.WireModeResponses &&
		len(baseOpts.APIKeys) > 0 && strings.TrimSpace(baseOpts.APIKeys[strings.ToLower(baseOpts.Provider)]) != "" {
		respOpts := baseOpts
		respOpts.Messages = append([]llm.Message(nil), older...)
		respOpts.SystemPrompt = systemPrompt
		compactCtx, cancel := context.WithTimeout(ctx, warmCompactionTimeout)
		cRes, cErr := llm.CompactResponses(compactCtx, respOpts)
		cancel()
		if cErr == nil && cRes != nil && len(cRes.Output) > 0 {
			if recordUsage != nil && (cRes.InputTokens > 0 || cRes.OutputTokens > 0) {
				recordUsage(baseOpts.Model, baseOpts.Provider, cRes.InputTokens, cRes.OutputTokens, 0, 0)
			}
			extractedText := extractTextFromResponsesOutput(cRes.Output)
			if extractedText == "" {
				extractedText = "[Server-compacted conversation checkpoint preserving encrypted reasoning state.]"
			}
			compacted := make([]llm.Message, 0, len(tail)+2)
			compacted = append(compacted, llm.Message{
				Role:    "user",
				Content: fmt.Sprintf("[Initial User Task]:\n%s", initialTask),
			})
			compacted = append(compacted, llm.Message{
				Role:       "assistant",
				Content:    extractedText,
				RawParts:   cRes.Output,
				ResponseID: cRes.ID,
			})
			if len(tail) > 0 && tail[0].Role == "assistant" {
				compacted = append(compacted, llm.Message{
					Role:    "user",
					Content: "Continue from the server-compacted checkpoint and preserved recent messages.",
				})
			}
			compacted = append(compacted, tail...)
			afterTokens := estimateFullTurnTokens(systemPrompt, toolDefs, compacted, baseOpts.Provider, baseOpts.Model)
			return CompactionResult{
				Messages:     compacted,
				Compacted:    true,
				Mode:         "responses_compact",
				BeforeTokens: beforeTokens,
				AfterTokens:  afterTokens,
				SummaryLen:   len(extractedText),
				UsedFallback: false,
			}
		}
		if cErr != nil {
			log.Printf("[compaction] CompactResponses unavailable for %s/%s, falling back to warm-prefix LLM summary: %v", baseOpts.Provider, baseOpts.Model, cErr)
		}
	}

	// Path 2: Warm-prefix LLM summarization with ToolChoice: "none", MaxTokens >= 8192, 120s timeout, and 1 retry.
	if !emergencyDeterministicOnly {
		warmBase := baseOpts
		if len(warmBase.Messages) == 0 {
			warmBase.Messages = older
		}
		warmReq := buildWarmPrefixCompactionRequest(warmBase)
		if warmReq.SystemPrompt == "" {
			warmReq.SystemPrompt = systemPrompt
		}

		for attempt := 0; attempt < 2; attempt++ {
			if ctx.Err() != nil {
				lastErr = ctx.Err()
				break
			}
			warmCtx, cancel := context.WithTimeout(ctx, warmCompactionTimeout)
			res, err := llm.ChatStream(warmCtx, warmReq, llm.StreamCallbacks{})
			cancel()
			if res != nil && recordUsage != nil && (res.InputTokens > 0 || res.OutputTokens > 0 || res.CacheReadTokens > 0 || res.CacheWriteTokens > 0) {
				recordUsage(warmReq.Model, warmReq.Provider, res.InputTokens, res.OutputTokens, res.CacheReadTokens, res.CacheWriteTokens)
			}
			if err != nil {
				lastErr = err
				log.Printf("[compaction] warm-prefix LLM summary attempt %d/2 failed (%s/%s): %v", attempt+1, warmReq.Provider, warmReq.Model, err)
				continue
			}
			if res == nil {
				lastErr = fmt.Errorf("empty compaction response")
				continue
			}
			if len(res.ToolCalls) > 0 && strings.TrimSpace(res.Content) == "" {
				lastErr = fmt.Errorf("model returned tool calls during compaction despite tool_choice=none")
				continue
			}
			cand := extractSummaryBlock(res.Content)
			if len(cand) > 40 {
				summaryText = cand
				mode = "llm"
				break
			}
			lastErr = fmt.Errorf("compaction summary too short (%d chars)", len(cand))
			log.Printf("[compaction] warm-prefix LLM summary attempt %d/2 produced short output (%d chars), retrying", attempt+1, len(cand))
		}
	}

	// Path 3: Deterministic fallback (ONLY when emergencyDeterministicOnly==true or LLM failed after retry).
	if summaryText == "" {
		summaryText = buildDeterministicSummaryFromMessages(older)
		mode = "fallback_deterministic"
		usedFallback = true
		if !emergencyDeterministicOnly && lastErr != nil {
			log.Printf("[compaction] WARNING: fell back to deterministic summary after LLM compaction failed: %v", lastErr)
		}
	}

	checkpointContent := fmt.Sprintf("[Initial User Task]:\n%s\n\n[Auto-Compacted Context Summary (%s) — earlier turns compressed to preserve working memory]:\n%s", initialTask, mode, summaryText)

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
		for i := range tail {
			if tail[i].Role == "tool" && len(tail[i].Content) > 40000 {
				if pruned, changed := pruneToolResultHeadTailWithLog(tail[i].ToolName, tail[i].Content, 40000, 16000, 8000); changed {
					tail[i].Content = pruned
				}
			}
		}
	}
	compacted = append(compacted, tail...)

	afterTokens := estimateFullTurnTokens(systemPrompt, toolDefs, compacted, baseOpts.Provider, baseOpts.Model)
	return CompactionResult{
		Messages:     compacted,
		Compacted:    true,
		Mode:         mode,
		BeforeTokens: beforeTokens,
		AfterTokens:  afterTokens,
		SummaryLen:   len(summaryText),
		UsedFallback: usedFallback,
		Error:        lastErr,
	}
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
			if pruned, ok := pruneToolResultHeadTailWithLog(messages[i].ToolName, messages[i].Content, maxSingleToolChars, 80000, 20000); ok {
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
					if pruned, ok := pruneToolResultHeadTailWithLog(messages[i].ToolName, messages[i].Content, p.threshold, p.head, p.tail); ok {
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
				if pruned, ok := pruneToolResultHeadTailWithLog(messages[i].Role, messages[i].Content, maxMsgChars, head, tail); ok {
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

func totalMessagePayloadChars(messages []llm.Message) int {
	total := 0
	for i := range messages {
		total += len(messages[i].Content) + len(messages[i].Thinking) + len(messages[i].EncryptedReasoning)
		for _, tc := range messages[i].ToolCalls {
			total += len(tc.Name) + 64
			if len(tc.Arguments) > 0 {
				if raw, err := json.Marshal(tc.Arguments); err == nil {
					total += len(raw)
				}
			}
		}
	}
	return total
}

// compactMessagesSmartlyWithThresholds performs batch watermark intra-turn context management:
//  0. Multimodal Image Offload: Offloads base64 image payloads from older messages beyond the last 2 image turns.
//  1. Superseded File-Read Micro-Compaction: Compacts an older read_file output only if the exact same file range header appears in a newer read_file.
//  2. Unsigned Thinking Trim: Trims large unsigned thinking traces from older assistant messages beyond the last 4.
//  3. Stage-1 Model-Free Tool-Result Pruner: Offloads full output to disk and prunes older outputs > 8192 chars (keeping newest 12 tool results untouched!).
//  4. Stage-2 Fallback Compaction: Calls frontier.CompactOldToolOutput (honoring maxLen, preserving errors, saving full output to disk) when still above stage2CharThreshold.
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

	totalChars := totalMessagePayloadChars(messages)

	// Stage 1: Model-Free Tool-Result Pruner + unsigned old thinking trim
	if stage1CharThreshold <= 0 {
		stage1CharThreshold = 100000
	}
	if totalChars > stage1CharThreshold {
		trimOldUnsignedThinking(messages, 4)
		const keepRecentStage1 = 12
		if len(toolIndices) > keepRecentStage1 {
			stage1Older := toolIndices[:len(toolIndices)-keepRecentStage1]
			for _, idx := range stage1Older {
				tn := messages[idx].ToolName
				if tn == "" {
					tn = "tool"
				}
				if pruned, changed := pruneToolResultHeadTailWithLog(tn, messages[idx].Content, 8192, 4096, 1024); changed {
					messages[idx].Content = pruned
				}
			}
		}
		totalChars = totalMessagePayloadChars(messages)
	}

	// Stage 2: Aggressive compaction (only if Stage 1 did not reclaim enough budget)
	if stage2CharThreshold <= 0 {
		stage2CharThreshold = 160000
	}
	const keepRecentStage2 = 14
	if totalChars <= stage2CharThreshold || len(toolIndices) <= keepRecentStage2 {
		return
	}

	olderIndices := toolIndices[:len(toolIndices)-keepRecentStage2]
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
