package agent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"unjess-daemon/internal/mcp"
	"unjess-daemon/internal/memory"
	"unjess-daemon/internal/modelreg"
	"unjess-daemon/internal/skills"
	"unjess-daemon/internal/tools"
)

// UsageRecord tracks token consumption and estimated cost for an agent or subagent turn.
type UsageRecord struct {
	ID               string  `json:"id"`
	Timestamp        int64   `json:"timestamp"` // Unix seconds
	ConvID           string  `json:"conv_id"`
	Workspace        string  `json:"workspace"`
	Model            string  `json:"model"`
	Provider         string  `json:"provider"`
	InputTokens      int     `json:"input_tokens"`
	OutputTokens     int     `json:"output_tokens"`
	CacheReadTokens  int     `json:"cache_read_tokens,omitempty"`
	CacheWriteTokens int     `json:"cache_write_tokens,omitempty"`
	TotalTokens      int     `json:"total_tokens"`
	CostUSD          float64 `json:"cost_usd"`
	CacheSavedUSD    float64 `json:"cache_saved_usd,omitempty"`
}

var (
	usageLedgerMu       sync.RWMutex
	testUsageLedgerOnce sync.Once
	testUsageLedgerPath string
)

func usageLedgerFilePath() string {
	if override := strings.TrimSpace(os.Getenv("UNJESS_USAGE_LEDGER_PATH")); override != "" {
		return override
	}
	exeName := strings.ToLower(filepath.Base(os.Args[0]))
	if strings.HasSuffix(exeName, ".test.exe") || strings.HasSuffix(exeName, ".test") || strings.Contains(exeName, "_test") {
		testUsageLedgerOnce.Do(func() {
			tmpDir, _ := os.MkdirTemp("", "unjess_test_ledger_*")
			testUsageLedgerPath = filepath.Join(tmpDir, "usage_ledger.json")
		})
		if testUsageLedgerPath != "" {
			return testUsageLedgerPath
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	return filepath.Join(home, ".unjess", "usage", "usage_ledger.json")
}

func loadUsageLedgerLocked() ([]UsageRecord, error) {
	filePath := usageLedgerFilePath()
	data, err := os.ReadFile(filePath)
	if err != nil {
		if os.IsNotExist(err) {
			return make([]UsageRecord, 0), nil
		}
		return nil, err
	}
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	if len(strings.TrimSpace(string(data))) == 0 {
		return make([]UsageRecord, 0), nil
	}
	var records []UsageRecord
	if err := json.Unmarshal(data, &records); err != nil {
		return nil, err
	}
	return records, nil
}

func saveUsageLedgerLocked(records []UsageRecord) error {
	filePath := usageLedgerFilePath()
	dir := filepath.Dir(filePath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(records, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filePath, data, 0644)
}

// EstimateModelCostUSD returns estimated cost in USD along with input and output rates per 1M tokens,
// backed strictly by modelreg (local ollama/llamacpp/lmstudio = $0, DeepSeek, GPT-6 cliff, Claude 5.5/5.6, Gemini 4).
func EstimateModelCostUSD(model, provider string, inputTokens, outputTokens int) (costUSD float64, inputRatePer1M float64, outputRatePer1M float64) {
	resolvedProv := modelreg.DetectProvider(model, provider)
	costUSD, _, inputRatePer1M, outputRatePer1M = modelreg.CalcCost(resolvedProv, model, inputTokens, outputTokens, 0, 0)
	return costUSD, inputRatePer1M, outputRatePer1M
}

// EstimateModelCostWithCacheUSD calculates cache-aware cost and estimated savings from prompt caching
// using modelreg as the single source of truth.
func EstimateModelCostWithCacheUSD(model, provider string, inputTokens, outputTokens, cacheReadTokens, cacheWriteTokens int) (costUSD, savedUSD, inputRatePer1M, outputRatePer1M float64) {
	resolvedProv := modelreg.DetectProvider(model, provider)
	return modelreg.CalcCost(resolvedProv, model, inputTokens, outputTokens, cacheReadTokens, cacheWriteTokens)
}

// GetModelContextLimit determines model context window limit in tokens via modelreg.
func GetModelContextLimit(model string, override int) int {
	return GetModelContextLimitForProvider("", model, override)
}

// GetModelContextLimitForProvider determines model context window limit in tokens with explicit provider hint.
func GetModelContextLimitForProvider(provider, model string, override int) int {
	resolvedProv := modelreg.DetectProvider(model, provider)
	return modelreg.ContextWindow(resolvedProv, model, override)
}

// RecordUsage appends a new usage record to the local usage ledger.
// Lock invariant: callers MUST NOT hold hm.mu when calling RecordUsage.
func (hm *HarnessManager) RecordUsage(rec UsageRecord) {
	usageLedgerMu.Lock()
	defer usageLedgerMu.Unlock()

	records, _ := loadUsageLedgerLocked()
	records = append(records, rec)
	_ = saveUsageLedgerLocked(records)
}

type convBackfillTurn struct {
	Role     string
	TextLen  int
	ThinkLen int
	ToolLen  int
	InTok    int
	OutTok   int
}

type convBackfillSnapshot struct {
	ID        string
	Model     string
	Provider  string
	Workspace string
	Timestamp int64
	Turns     []convBackfillTurn
}

// snapshotConversationsForBackfill reads conversation metadata under hm.mu.RLock()
// BEFORE acquiring usageLedgerMu, permanently eliminating the AB-BA deadlock.
func (hm *HarnessManager) snapshotConversationsForBackfill() ([]convBackfillSnapshot, string) {
	hm.mu.RLock()
	defer hm.mu.RUnlock()

	activeConvID, _ := hm.state["active_conversation_id"].(string)
	defaultModel := modelreg.DefaultModel
	defaultProvider := ""
	if hm.settings != nil {
		if strings.TrimSpace(hm.settings.Model) != "" {
			defaultModel = hm.settings.Model
		}
		defaultProvider = hm.settings.Provider
	}

	convs, _ := hm.state["conversations"].([]any)
	snaps := make([]convBackfillSnapshot, 0, len(convs))
	for _, c := range convs {
		cm, ok := c.(map[string]any)
		if !ok {
			continue
		}
		cID := fmt.Sprint(cm["id"])
		if cID == "" || cID == "<nil>" {
			continue
		}
		cModel := strings.TrimSpace(fmt.Sprint(cm["model"]))
		if cModel == "" || cModel == "<nil>" {
			cModel = defaultModel
		}
		cProvider := modelreg.DetectProvider(cModel, defaultProvider)
		cWS := fmt.Sprint(cm["workspace"])
		if cWS == "<nil>" {
			cWS = ""
		}
		ts := getInt64(cm["updated_at"])
		if ts == 0 {
			ts = getInt64(cm["created_at"])
		}
		if ts == 0 {
			ts = time.Now().Unix()
		}

		turns, _ := cm["turns"].([]any)
		turnSnaps := make([]convBackfillTurn, 0, len(turns))
		for _, t := range turns {
			tm, ok := t.(map[string]any)
			if !ok {
				continue
			}
			role := fmt.Sprint(tm["role"])
			if role != "agent" {
				continue
			}
			text := ""
			if s, ok := tm["text"].(string); ok {
				text = s
			}
			thinking := ""
			if s, ok := tm["thinking"].(string); ok {
				thinking = s
			}
			toolLen := 0
			// Check camelCase "toolCalls" (actual persisted key in turn_finalize.go) first, then legacy "tool_calls".
			if tcs, ok := tm["toolCalls"].([]any); ok {
				for _, tc := range tcs {
					if b, err := json.Marshal(tc); err == nil {
						toolLen += len(b)
					}
				}
			} else if tcsTyped, ok := tm["toolCalls"].([]tools.ToolCallRecord); ok {
				for _, tc := range tcsTyped {
					if b, err := json.Marshal(tc); err == nil {
						toolLen += len(b)
					}
				}
			} else if tcsLegacy, ok := tm["tool_calls"].([]any); ok {
				for _, tc := range tcsLegacy {
					if b, err := json.Marshal(tc); err == nil {
						toolLen += len(b)
					}
				}
			}

			var inTok, outTok int
			if stats, ok := tm["stats"].(map[string]any); ok {
				inTok = getInt(stats, "tokens_in")
				outTok = getInt(stats, "tokens_out")
			}
			turnSnaps = append(turnSnaps, convBackfillTurn{
				Role:     role,
				TextLen:  len(text),
				ThinkLen: len(thinking),
				ToolLen:  toolLen,
				InTok:    inTok,
				OutTok:   outTok,
			})
		}

		snaps = append(snaps, convBackfillSnapshot{
			ID:        cID,
			Model:     cModel,
			Provider:  cProvider,
			Workspace: cWS,
			Timestamp: ts,
			Turns:     turnSnaps,
		})
	}
	return snaps, activeConvID
}

// ensureUsageBackfilledFromSnapshotsLocked seeds missing historical turns into the ledger.
// MUST be called with usageLedgerMu held; NEVER acquires hm.mu.
func ensureUsageBackfilledFromSnapshotsLocked(records []UsageRecord, snaps []convBackfillSnapshot) []UsageRecord {
	seenConvs := make(map[string]bool, len(records))
	for _, r := range records {
		seenConvs[r.ConvID] = true
	}

	var newRecords []UsageRecord
	for _, cs := range snaps {
		if cs.ID == "" || seenConvs[cs.ID] {
			continue
		}
		seenConvs[cs.ID] = true
		for idx, ts := range cs.Turns {
			inTokens := ts.InTok
			outTokens := ts.OutTok
			if inTokens == 0 {
				inTokens = 2500
			}
			if outTokens == 0 {
				outTokens = (ts.TextLen + ts.ThinkLen + ts.ToolLen) / 4
				if outTokens < 20 {
					outTokens = 20
				}
			}
			cost, _, _ := EstimateModelCostUSD(cs.Model, cs.Provider, inTokens, outTokens)
			newRecords = append(newRecords, UsageRecord{
				ID:           fmt.Sprintf("backfill_%s_%d", cs.ID, idx),
				Timestamp:    cs.Timestamp,
				ConvID:       cs.ID,
				Workspace:    cs.Workspace,
				Model:        cs.Model,
				Provider:     cs.Provider,
				InputTokens:  inTokens,
				OutputTokens: outTokens,
				TotalTokens:  inTokens + outTokens,
				CostUSD:      cost,
			})
		}
	}

	if len(newRecords) > 0 {
		records = append(records, newRecords...)
		_ = saveUsageLedgerLocked(records)
	}
	return records
}

type usageBucket struct {
	InputTokens      int     `json:"input_tokens"`
	OutputTokens     int     `json:"output_tokens"`
	CacheReadTokens  int     `json:"cache_read_tokens"`
	CacheWriteTokens int     `json:"cache_write_tokens"`
	TotalTokens      int     `json:"total_tokens"`
	CostUSD          float64 `json:"cost_usd"`
	CacheSavedUSD    float64 `json:"cache_saved_usd"`
	TurnsCount       int     `json:"turns_count"`
}

func (b *usageBucket) add(r UsageRecord) {
	b.InputTokens += r.InputTokens
	b.OutputTokens += r.OutputTokens
	b.CacheReadTokens += r.CacheReadTokens
	b.CacheWriteTokens += r.CacheWriteTokens
	b.TotalTokens += r.TotalTokens
	b.CostUSD += r.CostUSD
	b.CacheSavedUSD += r.CacheSavedUSD
	b.TurnsCount++
}

func (b *usageBucket) cacheHitPct() float64 {
	if b.InputTokens <= 0 || b.CacheReadTokens <= 0 {
		return 0
	}
	pct := (float64(b.CacheReadTokens) / float64(b.InputTokens)) * 100.0
	if pct > 100 {
		pct = 100
	}
	return math.Round(pct*10) / 10
}

func (b *usageBucket) toMap() map[string]any {
	return map[string]any{
		"input_tokens":       b.InputTokens,
		"output_tokens":      b.OutputTokens,
		"cache_read_tokens":  b.CacheReadTokens,
		"cache_write_tokens": b.CacheWriteTokens,
		"cache_hit_pct":      b.cacheHitPct(),
		"cache_saved_usd":    math.Round(b.CacheSavedUSD*10000) / 10000,
		"total_tokens":       b.TotalTokens,
		"cost_usd":           math.Round(b.CostUSD*10000) / 10000,
		"turns_count":        b.TurnsCount,
	}
}

// GetUsageSummary returns bucketed usage metrics and clean ASCII markdown breakdown.
func (hm *HarnessManager) GetUsageSummary(convID string) map[string]any {
	// Strict lock order: snapshot hm.mu FIRST, release hm.mu, THEN lock usageLedgerMu.
	snaps, activeConvID := hm.snapshotConversationsForBackfill()

	usageLedgerMu.Lock()
	records, _ := loadUsageLedgerLocked()
	records = ensureUsageBackfilledFromSnapshotsLocked(records, snaps)
	usageLedgerMu.Unlock()

	targetConvID := strings.TrimSpace(convID)
	if targetConvID == "" {
		targetConvID = activeConvID
	}

	now := time.Now()
	nowUnix := now.Unix()
	startOfDay := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).Unix()
	startOfWeek := nowUnix - 7*86400
	startOfMonth := nowUnix - 30*86400
	startOfYear := nowUnix - 365*86400

	var sessionBucket, dayBucket, weekBucket, monthBucket, yearBucket, allTimeBucket usageBucket

	type modelKey struct {
		Model    string
		Provider string
	}
	modelBuckets := make(map[modelKey]*usageBucket)

	for _, r := range records {
		allTimeBucket.add(r)

		if r.Timestamp >= startOfYear {
			yearBucket.add(r)
		}
		if r.Timestamp >= startOfMonth {
			monthBucket.add(r)
		}
		if r.Timestamp >= startOfWeek {
			weekBucket.add(r)
		}
		if r.Timestamp >= startOfDay {
			dayBucket.add(r)
		}
		if targetConvID != "" && r.ConvID == targetConvID {
			sessionBucket.add(r)
		}

		key := modelKey{Model: r.Model, Provider: r.Provider}
		if key.Model == "" {
			key.Model = "unknown"
		}
		if _, ok := modelBuckets[key]; !ok {
			modelBuckets[key] = &usageBucket{}
		}
		modelBuckets[key].add(r)
	}

	var byModel []map[string]any
	for key, b := range modelBuckets {
		byModel = append(byModel, map[string]any{
			"model":              key.Model,
			"provider":           key.Provider,
			"input_tokens":       b.InputTokens,
			"output_tokens":      b.OutputTokens,
			"cache_read_tokens":  b.CacheReadTokens,
			"cache_write_tokens": b.CacheWriteTokens,
			"cache_hit_pct":      b.cacheHitPct(),
			"cache_saved_usd":    math.Round(b.CacheSavedUSD*10000) / 10000,
			"total_tokens":       b.TotalTokens,
			"cost_usd":           math.Round(b.CostUSD*10000) / 10000,
			"turns_count":        b.TurnsCount,
		})
	}
	sort.Slice(byModel, func(i, j int) bool {
		cI, _ := byModel[i]["cost_usd"].(float64)
		cJ, _ := byModel[j]["cost_usd"].(float64)
		if cI != cJ {
			return cI > cJ
		}
		tI, _ := byModel[i]["total_tokens"].(int)
		tJ, _ := byModel[j]["total_tokens"].(int)
		return tI > tJ
	})

	var sb strings.Builder
	sb.WriteString("# Token and Cost Usage Report\n\n")
	sb.WriteString("| Scope | Turns | Input Tokens | Output Tokens | Cache Hit % | Cache Saved | Total Tokens | Est. Cost (USD) |\n")
	sb.WriteString("|---|---|---|---|---|---|---|---|\n")
	writeRow := func(label string, b usageBucket) {
		sb.WriteString(fmt.Sprintf("| %s | %d | %s | %s | %.1f%% | $%.4f | %s | $%.4f |\n",
			label, b.TurnsCount, formatNumber(b.InputTokens), formatNumber(b.OutputTokens), b.cacheHitPct(), b.CacheSavedUSD, formatNumber(b.TotalTokens), b.CostUSD))
	}
	writeRow("Active Session", sessionBucket)
	writeRow("Today", dayBucket)
	writeRow("Last 7 Days", weekBucket)
	writeRow("Last 30 Days", monthBucket)
	writeRow("Past Year", yearBucket)
	writeRow("All Time", allTimeBucket)

	if len(byModel) > 0 {
		sb.WriteString("\n### Breakdown by Model\n")
		sb.WriteString("| Model | Provider | Turns | Cache Hit % | Cache Saved | Total Tokens | Est. Cost (USD) |\n")
		sb.WriteString("|---|---|---|---|---|---|---|\n")
		for _, m := range byModel {
			sb.WriteString(fmt.Sprintf("| `%s` | %s | %d | %.1f%% | $%.4f | %s | $%.4f |\n",
				m["model"], m["provider"], m["turns_count"], m["cache_hit_pct"].(float64), m["cache_saved_usd"].(float64), formatNumber(m["total_tokens"].(int)), m["cost_usd"].(float64)))
		}
	}

	return map[string]any{
		"session":  sessionBucket.toMap(),
		"day":      dayBucket.toMap(),
		"week":     weekBucket.toMap(),
		"month":    monthBucket.toMap(),
		"year":     yearBucket.toMap(),
		"all_time": allTimeBucket.toMap(),
		"periods": map[string]any{
			"session":  sessionBucket.toMap(),
			"today":    dayBucket.toMap(),
			"day":      dayBucket.toMap(),
			"week":     weekBucket.toMap(),
			"month":    monthBucket.toMap(),
			"year":     yearBucket.toMap(),
			"all_time": allTimeBucket.toMap(),
		},
		"by_model":        byModel,
		"models":          byModel,
		"markdown_report": sb.String(),
	}
}

// GetContextUsage analyzes context window capacity and current breakdown.
func (hm *HarnessManager) GetContextUsage(convID string) map[string]any {
	return hm.GetContextUsageWithModel(convID, "")
}

func extractTurnToolCallTokens(tm map[string]any) int {
	var tok int
	if tcs, ok := tm["toolCalls"].([]any); ok {
		for _, tc := range tcs {
			if b, err := json.Marshal(tc); err == nil {
				tok += len(b) / 4
			}
		}
		return tok
	}
	if tcsTyped, ok := tm["toolCalls"].([]tools.ToolCallRecord); ok {
		for _, tc := range tcsTyped {
			if b, err := json.Marshal(tc); err == nil {
				tok += len(b) / 4
			}
		}
		return tok
	}
	if tcsLegacy, ok := tm["tool_calls"].([]any); ok {
		for _, tc := range tcsLegacy {
			if b, err := json.Marshal(tc); err == nil {
				tok += len(b) / 4
			}
		}
	}
	return tok
}

func computeConversationTurnTokens(cm map[string]any) (userTok, agentTok, toolOutTok, attachTok, summaryTok, turnsCount int, lastUserPrompt string) {
	if cm == nil {
		return 0, 0, 0, 0, 0, 0, ""
	}
	turns, _ := cm["turns"].([]any)
	turnsCount = len(turns)

	startIdx := 0
	switch v := cm["compacted_up_to"].(type) {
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
	if summary, _ := cm["compacted_summary"].(string); strings.TrimSpace(summary) != "" {
		summaryTok = len(summary) / 4
	}

	for i := startIdx; i < len(turns); i++ {
		tm, ok := turns[i].(map[string]any)
		if !ok {
			continue
		}
		role := fmt.Sprint(tm["role"])
		text := ""
		if s, ok := tm["text"].(string); ok {
			text = s
		}
		thinking := ""
		if s, ok := tm["thinking"].(string); ok {
			thinking = s
		}
		if imgs, ok := tm["images"].([]any); ok && len(imgs) > 0 {
			attachTok += len(imgs) * 1024
		}
		if atts, ok := tm["attachments"].([]any); ok && len(atts) > 0 {
			if b, err := json.Marshal(atts); err == nil {
				attachTok += len(b) / 4
			}
		}
		if role == "user" {
			userTok += len(text) / 4
			if strings.TrimSpace(text) != "" {
				lastUserPrompt = strings.TrimSpace(text)
			}
		} else {
			agentTok += (len(text) + len(thinking)) / 4
			toolOutTok += extractTurnToolCallTokens(tm)
		}
	}
	return userTok, agentTok, toolOutTok, attachTok, summaryTok, turnsCount, lastUserPrompt
}

func resolveLatestConvModelRO(cm map[string]any) string {
	if cm == nil {
		return ""
	}
	if turns, ok := cm["turns"].([]any); ok {
		for i := len(turns) - 1; i >= 0; i-- {
			if tm, ok := turns[i].(map[string]any); ok {
				m := strings.TrimSpace(fmt.Sprint(tm["model"]))
				if m != "" && m != "<nil>" && m != "system" {
					return m
				}
			}
		}
	}
	m := strings.TrimSpace(fmt.Sprint(cm["model"]))
	if m != "" && m != "<nil>" {
		return m
	}
	return ""
}

// GetContextUsageWithModel analyzes real context window capacity and breakdown without mutating state.
// Reads real live telemetry when a turn is running for targetConvID so Popover and Details modal ALWAYS match.
func (hm *HarnessManager) GetContextUsageWithModel(convID string, modelOverride string) map[string]any {
	// Strict read-only snapshot under hm.mu.RLock() — NEVER mutates targetConv["model"] during GET.
	hm.mu.RLock()
	targetConvID := strings.TrimSpace(convID)
	if targetConvID == "" {
		if actID, ok := hm.state["active_conversation_id"].(string); ok {
			targetConvID = actID
		}
	}

	convs, _ := hm.state["conversations"].([]any)
	var targetConv map[string]any
	for _, c := range convs {
		if cm, ok := c.(map[string]any); ok && cm["id"] == targetConvID {
			targetConv = cm
			break
		}
	}
	if targetConv == nil && len(convs) > 0 {
		if first, ok := convs[0].(map[string]any); ok {
			targetConv = first
			targetConvID = fmt.Sprint(first["id"])
		}
	}

	defaultModel := modelreg.DefaultModel
	defaultProvider := ""
	override := 0
	turnMode := hm.agentMode
	if hm.settings != nil {
		if strings.TrimSpace(hm.settings.Model) != "" {
			defaultModel = strings.TrimSpace(hm.settings.Model)
		}
		defaultProvider = hm.settings.Provider
		override = hm.settings.ContextWindowOverride
		if turnMode == "" {
			if hm.settings.ConfirmCommands {
				turnMode = "Supervised"
			} else {
				turnMode = "Coding"
			}
		}
	}
	if turnMode == "" {
		turnMode = "Coding"
	}

	modelName := strings.TrimSpace(modelOverride)
	wsPath := ""
	if targetConv != nil {
		if modelName == "" {
			latestTurnModel := resolveLatestConvModelRO(targetConv)
			cmModel := strings.TrimSpace(fmt.Sprint(targetConv["model"]))
			if latestTurnModel != "" {
				modelName = latestTurnModel
			} else if cmModel != "" && cmModel != "<nil>" {
				modelName = cmModel
			}
		}
		wsPath = fmt.Sprint(targetConv["workspace"])
	}
	if modelName == "" || modelName == "<nil>" {
		modelName = defaultModel
	}
	if wsPath == "" || wsPath == "<nil>" {
		if actWS, ok := hm.state["active_workspace"].(string); ok {
			wsPath = actWS
		}
	}

	historyUserTokens, historyAgentTokens, historyToolsTokens, historyAttachTokens, summaryTokens, _, lastUserPrompt := computeConversationTurnTokens(targetConv)

	type sessionSnap struct {
		ID         string
		Title      string
		Workspace  string
		Model      string
		TurnsCount int
		UserTok    int
		AgentTok   int
		ToolsTok   int
		AttachTok  int
		SummaryTok int
		LastPrompt string
		UpdatedAt  any
	}
	sessSnaps := make([]sessionSnap, 0, len(convs))
	for _, c := range convs {
		cm, ok := c.(map[string]any)
		if !ok {
			continue
		}
		cID := fmt.Sprint(cm["id"])
		cTitle := fmt.Sprint(cm["title"])
		if strings.Contains(cTitle, "TestContextUsage_Analysis") {
			continue
		}
		cWS := fmt.Sprint(cm["workspace"])
		if cWS == "<nil>" {
			cWS = ""
		}
		cModel := resolveLatestConvModelRO(cm)
		if cID == targetConvID && modelName != "" {
			cModel = modelName
		}
		if cModel == "" || cModel == "<nil>" {
			cModel = modelName
		}
		uTok, aTok, tTok, atTok, sTok, tCount, lp := computeConversationTurnTokens(cm)
		sessSnaps = append(sessSnaps, sessionSnap{
			ID:         cID,
			Title:      cTitle,
			Workspace:  cWS,
			Model:      cModel,
			TurnsCount: tCount,
			UserTok:    uTok,
			AgentTok:   aTok,
			ToolsTok:   tTok,
			AttachTok:  atTok,
			SummaryTok: sTok,
			LastPrompt: lp,
			UpdatedAt:  cm["updated_at"],
		})
	}
	hm.mu.RUnlock()

	provider := modelreg.DetectProvider(modelName, defaultProvider)
	autoCompactOverride := 0
	if hm.settings != nil {
		autoCompactOverride = hm.settings.EffectiveAutoCompactOverride(modelName)
	}
	defaultSpec := modelreg.LookupWithOverrides(provider, modelName, modelreg.Overrides{ContextWindowOverride: override})
	spec := modelreg.LookupWithOverrides(provider, modelName, modelreg.Overrides{
		ContextWindowOverride: override,
		AutoCompactOverride:   autoCompactOverride,
	})
	limit := spec.ContextWindow
	autoCompactBudget := spec.AutoCompactTokens
	cliffTokens := spec.Pricing.LongContextThreshold
	charsPerTok := spec.CharsPerToken
	if charsPerTok <= 0 {
		charsPerTok = 4.0
	}

	// Read live telemetry separately AFTER hm.mu.RUnlock() (strict lock ordering!).
	var (
		isLive             bool
		liveContextTokens  int
		liveSysTok         int
		liveToolTok        int
		liveMemTok         int
		liveUserTok        int
		liveAgentTok       int
		liveToolsOutTok    int
		liveAttachTok      int
		liveMCPEager       int
		liveMCPLazy        int
		liveCompactMode    string
		liveAutoCompactCnt int
	)
	hm.liveMu.RLock()
	if hm.liveTurn != nil && hm.liveTurn.Running && hm.liveTurn.ConvID == targetConvID {
		isLive = true
		liveContextTokens = hm.liveTurn.ContextTokens
		liveSysTok = hm.liveTurn.SystemPromptTokens
		liveToolTok = hm.liveTurn.ToolSchemaTokens
		liveMemTok = hm.liveTurn.MemoryTokens
		liveUserTok = hm.liveTurn.UserTokens
		liveAgentTok = hm.liveTurn.AssistantTokens
		liveToolsOutTok = hm.liveTurn.ToolOutputTokens
		liveAttachTok = hm.liveTurn.AttachmentTokens
		liveMCPEager = hm.liveTurn.MCPEagerCount
		liveMCPLazy = hm.liveTurn.MCPLazyCount
		liveCompactMode = hm.liveTurn.CompactionMode
		liveAutoCompactCnt = hm.liveTurn.AutoCompactCount
	}
	hm.liveMu.RUnlock()

	var (
		systemPromptTokens int
		toolsTokens        int
		memoryTokens       int
		mcpEagerCount      int
		mcpLazyCount       int
		totalActiveContext int
	)

	if isLive && (liveSysTok > 0 || liveToolTok > 0 || liveContextTokens > 0) {
		systemPromptTokens = liveSysTok
		toolsTokens = liveToolTok
		memoryTokens = liveMemTok
		historyUserTokens = liveUserTok
		historyAgentTokens = liveAgentTok
		historyToolsTokens = liveToolsOutTok
		historyAttachTokens = liveAttachTok
		mcpEagerCount = liveMCPEager
		mcpLazyCount = liveMCPLazy
		totalActiveContext = liveContextTokens
		if totalActiveContext <= 0 {
			totalActiveContext = systemPromptTokens + toolsTokens + memoryTokens + historyUserTokens + historyAgentTokens + historyToolsTokens + historyAttachTokens
		}
	} else {
		// Compute real static system prompt + active tool schema tokens (NO hardcoded 1650/1850!).
		mcpEnabledServers := 0
		var mcpSummaries []mcp.ServerSummary
		if mcpCfgs, err := mcp.LoadMCPConfig(); err == nil {
			names := make([]string, 0, len(mcpCfgs))
			for n, cfg := range mcpCfgs {
				if cfg.Enabled {
					names = append(names, n)
					mcpEnabledServers++
				}
			}
			sort.Strings(names)
			for _, n := range names {
				cfg := mcpCfgs[n]
				mcpSummaries = append(mcpSummaries, mcp.ServerSummary{
					Name:      n,
					Connected: false,
					Eager:     cfg.Eager,
					Summary:   cfg.Description,
				})
			}
		}

		allSkills := skills.DiscoverSkills(wsPath)
		staticPrompt := buildTurnSystemPrompt(hm, turnPromptParams{
			wsPath:       wsPath,
			convID:       targetConvID,
			model:        modelName,
			provider:     provider,
			turnMode:     turnMode,
			isChatMode:   strings.EqualFold(turnMode, "Chat"),
			mcpSummaries: mcpSummaries,
			allSkills:    allSkills,
		})
		systemPromptTokens = int(float64(len(staticPrompt)) / charsPerTok)

		activeDefs := buildActiveToolDefinitions(turnMode, lastUserPrompt, historyAttachTokens > 0, nil, nil, nil, mcpEnabledServers > 0)
		toolsTokens = estimateToolDefsTokens(activeDefs, charsPerTok)

		memoryTokens = len(memory.FormatRelevantForSystemPrompt(wsPath, lastUserPrompt, 6)) / 4
		totalActiveContext = systemPromptTokens + toolsTokens + memoryTokens + summaryTokens + historyUserTokens + historyAgentTokens + historyToolsTokens + historyAttachTokens
	}

	usagePercent := 0.0
	if limit > 0 {
		usagePercent = (float64(totalActiveContext) / float64(limit)) * 100.0
	}
	usagePercentRounded := math.Round(usagePercent*10) / 10
	autoCompactPercent := 0.0
	if autoCompactBudget > 0 {
		autoCompactPercent = math.Round((float64(totalActiveContext)/float64(autoCompactBudget))*1000) / 10
	}

	// Build sessions breakdown using real modelreg limits and shared static/tool baseline.
	sessionsList := make([]map[string]any, 0, len(sessSnaps))
	for _, ss := range sessSnaps {
		sProv := modelreg.DetectProvider(ss.Model, defaultProvider)
		sAutoOv := 0
		if hm.settings != nil {
			sAutoOv = hm.settings.EffectiveAutoCompactOverride(ss.Model)
		}
		sSpec := modelreg.LookupWithOverrides(sProv, ss.Model, modelreg.Overrides{
			ContextWindowOverride: override,
			AutoCompactOverride:   sAutoOv,
		})
		cLimit := sSpec.ContextWindow
		cMem := len(memory.FormatRelevantForSystemPrompt(ss.Workspace, ss.LastPrompt, 6)) / 4
		cTotal := systemPromptTokens + toolsTokens + cMem + ss.SummaryTok + ss.UserTok + ss.AgentTok + ss.ToolsTok + ss.AttachTok
		if isLive && ss.ID == targetConvID && liveContextTokens > 0 {
			cTotal = liveContextTokens
		}
		cPercent := 0.0
		if cLimit > 0 {
			cPercent = math.Round((float64(cTotal)/float64(cLimit))*1000) / 10
		}
		sessionsList = append(sessionsList, map[string]any{
			"id":                   ss.ID,
			"conv_id":              ss.ID,
			"title":                ss.Title,
			"workspace":            ss.Workspace,
			"model":                ss.Model,
			"turns_count":          ss.TurnsCount,
			"context_tokens":       cTotal,
			"total_context_tokens": cTotal,
			"context_limit":        cLimit,
			"auto_compact_budget":  sSpec.AutoCompactTokens,
			"pct":                  cPercent,
			"percent":              cPercent,
			"usage_percent":        cPercent,
			"updated_at":           ss.UpdatedAt,
		})
	}

	var sb strings.Builder
	sb.WriteString("# Context Window Analysis\n\n")
	sb.WriteString("### Active Session Context Breakdown\n")
	sb.WriteString(fmt.Sprintf("- System Prompt and Catalog: %s tokens\n", formatNumber(systemPromptTokens)))
	sb.WriteString(fmt.Sprintf("- Tool Schemas (lazy MCP: %d eager, %d lazy): %s tokens\n", mcpEagerCount, mcpLazyCount, formatNumber(toolsTokens)))
	sb.WriteString(fmt.Sprintf("- Relevant Memory: %s tokens\n", formatNumber(memoryTokens)))
	if summaryTokens > 0 && !isLive {
		sb.WriteString(fmt.Sprintf("- Compacted Summary: %s tokens\n", formatNumber(summaryTokens)))
	}
	sb.WriteString(fmt.Sprintf("- User History: %s tokens\n", formatNumber(historyUserTokens)))
	sb.WriteString(fmt.Sprintf("- Agent Thinking and Responses: %s tokens\n", formatNumber(historyAgentTokens)))
	sb.WriteString(fmt.Sprintf("- Tool Output History: %s tokens\n", formatNumber(historyToolsTokens)))
	sb.WriteString(fmt.Sprintf("- Attachments and Images: %s tokens\n", formatNumber(historyAttachTokens)))
	sb.WriteString(fmt.Sprintf("- Total Active Context: %s / %s tokens (%.1f%% of window, auto-compact @ %s)\n\n",
		formatNumber(totalActiveContext), formatNumber(limit), usagePercentRounded, formatNumber(autoCompactBudget)))

	if len(sessionsList) > 0 {
		sb.WriteString("### Context Usage Across Sessions\n")
		sb.WriteString("| Conversation | Workspace | Model | Turns | Used Context | Limit | Usage % |\n")
		sb.WriteString("|---|---|---|---|---|---|---|\n")
		for _, s := range sessionsList {
			wsName := filepath.Base(fmt.Sprint(s["workspace"]))
			if wsName == "" || wsName == "." {
				wsName = "Default"
			}
			title := fmt.Sprint(s["title"])
			if len(title) > 28 {
				title = title[:25] + "..."
			}
			sb.WriteString(fmt.Sprintf("| %s | %s | `%s` | %d | %s | %s | %.1f%% |\n",
				title, wsName, s["model"], s["turns_count"],
				formatNumber(s["total_context_tokens"].(int)),
				formatNumber(s["context_limit"].(int)),
				s["usage_percent"].(float64)))
		}
	}

	return map[string]any{
		"conv_id":              targetConvID,
		"model":                modelName,
		"provider":             provider,
		"workspace":            wsPath,
		"is_live":              isLive,
		"system_prompt_tokens": systemPromptTokens,
		"tools_tokens":         toolsTokens,
		"tool_schema_tokens":   toolsTokens,
		"memory_tokens":        memoryTokens,
		"summary_tokens":       summaryTokens,
		"user_tokens":          historyUserTokens,
		"assistant_tokens":     historyAgentTokens,
		"tool_output_tokens":   historyToolsTokens,
		"attachment_tokens":    historyAttachTokens,
		"history_user_tokens":  historyUserTokens,
		"history_agent_tokens": historyAgentTokens,
		"history_tools_tokens": historyToolsTokens,
		"mcp_eager_count":      mcpEagerCount,
		"mcp_lazy_count":       mcpLazyCount,
		"compaction_mode":      liveCompactMode,
		"auto_compact_count":   liveAutoCompactCnt,
		"components": map[string]any{
			"system_prompt":   systemPromptTokens,
			"tool_schemas":    toolsTokens,
			"memory":          memoryTokens,
			"summary":         summaryTokens,
			"user_prompts":    historyUserTokens,
			"agent_responses": historyAgentTokens,
			"tool_outputs":    historyToolsTokens,
			"attachments":     historyAttachTokens,
		},
		"context_tokens":       totalActiveContext,
		"total_context_tokens": totalActiveContext,
		"context_limit":         limit,
		"auto_compact_budget":   autoCompactBudget,
		"auto_compact_default":  defaultSpec.AutoCompactTokens,
		"auto_compact_override": autoCompactOverride,
		"cliff_tokens":          cliffTokens,
		"percent":              usagePercentRounded,
		"percentage":           usagePercentRounded,
		"usage_percent":        usagePercentRounded,
		"auto_compact_percent": autoCompactPercent,
		"sessions":             sessionsList,
		"markdown_report":      sb.String(),
	}
}

func formatNumber(n int) string {
	if n < 1000 {
		return fmt.Sprintf("%d", n)
	}
	str := fmt.Sprintf("%d", n)
	var res []string
	for len(str) > 3 {
		res = append([]string{str[len(str)-3:]}, res...)
		str = str[:len(str)-3]
	}
	if len(str) > 0 {
		res = append([]string{str}, res...)
	}
	return strings.Join(res, ",")
}

func getInt64(val any) int64 {
	switch v := val.(type) {
	case int64:
		return v
	case int:
		return int64(v)
	case float64:
		return int64(v)
	case string:
		var n int64
		_, _ = fmt.Sscanf(v, "%d", &n)
		return n
	default:
		return 0
	}
}

func getInt(m map[string]any, keys ...string) int {
	for _, k := range keys {
		if val, ok := m[k]; ok {
			switch v := val.(type) {
			case int:
				return v
			case int64:
				return int(v)
			case float64:
				return int(v)
			case string:
				var n int
				_, _ = fmt.Sscanf(v, "%d", &n)
				return n
			}
		}
	}
	return 0
}
