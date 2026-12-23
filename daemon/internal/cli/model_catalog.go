package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"unjess-daemon/internal/agent"
	"unjess-daemon/internal/config"
	"unjess-daemon/internal/llm"
)

// ModelEntry represents a normalized model available from local backends,
// configured cloud providers, or custom providers.
type ModelEntry struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Provider       string `json:"provider"`
	ProviderID     string `json:"provider_id"`
	Desc           string `json:"desc,omitempty"`
	ContextWindow  int    `json:"context_window,omitempty"`
	IsCloud        bool   `json:"is_cloud,omitempty"`
	HasTools       bool   `json:"has_tools,omitempty"`
	HasThinking    bool   `json:"has_thinking,omitempty"`
	SupportsEffort bool   `json:"supports_effort,omitempty"`
	Starred        bool   `json:"starred,omitempty"`
}

// ModelMatchResult describes the outcome of validating a user-supplied /model argument.
type ModelMatchResult struct {
	Matched     bool
	Ambiguous   bool
	Forced      bool
	OfflinePass bool
	Entry       ModelEntry
	TargetModel string
	ProviderID  string
	Alternates  []ModelEntry
	Suggestions []ModelSuggestion
}

// ModelSuggestion pairs a suggested ModelEntry with its edit-distance rank.
type ModelSuggestion struct {
	Entry    ModelEntry
	Distance int
	Score    int
}

type diskModelCache struct {
	FetchedAt time.Time    `json:"fetched_at"`
	Source    string       `json:"source,omitempty"`
	Models    []ModelEntry `json:"models"`
}

// ModelCatalog caches discovered models in memory and on disk with non-blocking refresh.
type ModelCatalog struct {
	mu           sync.RWMutex
	entries      []ModelEntry
	fetchedAt    time.Time
	ttl          time.Duration
	refreshing   bool
	daemonOnline bool
	onRefresh    func()
	cachePath    string
}

// NewModelCatalog creates a catalog with a default 60s refresh TTL.
func NewModelCatalog(onRefresh func()) *ModelCatalog {
	return &ModelCatalog{
		ttl:       60 * time.Second,
		onRefresh: onRefresh,
		cachePath: defaultModelsCachePath(),
	}
}

func defaultModelsCachePath() string {
	dir := config.DefaultConfigDir
	if strings.TrimSpace(dir) == "" {
		if home, err := os.UserHomeDir(); err == nil {
			dir = filepath.Join(home, ".unjess")
		} else {
			dir = "."
		}
	}
	return filepath.Join(dir, "models_cache.json")
}

// SeedFromConfig immediately populates the catalog with zero network latency
// using the local disk cache (if present), configured cloud fallback models,
// and user-defined custom providers.
func (mc *ModelCatalog) SeedFromConfig(s *config.Settings) {
	if s == nil {
		s = config.LoadConfig()
	}

	var entries []ModelEntry
	var fetchedAt time.Time

	if cached, ok := mc.loadDiskCache(); ok && len(cached.Models) > 0 {
		entries = cached.Models
		fetchedAt = cached.FetchedAt
	} else {
		entries = buildStaticSeedEntries(s)
	}

	entries = enrichEntries(entries, s)

	mc.mu.Lock()
	mc.entries = entries
	if !fetchedAt.IsZero() {
		mc.fetchedAt = fetchedAt
	}
	mc.mu.Unlock()
}

// SetEntries replaces the catalog entries (useful for tests and explicit refreshes).
func (mc *ModelCatalog) SetEntries(entries []ModelEntry, s *config.Settings) {
	enriched := enrichEntries(entries, s)
	mc.mu.Lock()
	mc.entries = enriched
	mc.fetchedAt = time.Now()
	mc.mu.Unlock()
}

// Entries returns a copy of the current cached entries, enriched with starred flags.
func (mc *ModelCatalog) Entries(s *config.Settings) []ModelEntry {
	mc.mu.RLock()
	out := make([]ModelEntry, len(mc.entries))
	copy(out, mc.entries)
	mc.mu.RUnlock()

	if len(out) == 0 && s != nil {
		mc.SeedFromConfig(s)
		mc.mu.RLock()
		out = make([]ModelEntry, len(mc.entries))
		copy(out, mc.entries)
		mc.mu.RUnlock()
	}

	if s != nil {
		applyStarredFlags(out, s.StarredModels)
	}
	return out
}

// IsStale returns true when the cache has never been fetched live or exceeded its TTL.
func (mc *ModelCatalog) IsStale() bool {
	mc.mu.RLock()
	defer mc.mu.RUnlock()
	return mc.fetchedAt.IsZero() || time.Since(mc.fetchedAt) > mc.ttl
}

// RefreshIfStale triggers a non-blocking background refresh when the cache is stale.
func (mc *ModelCatalog) RefreshIfStale(s *config.Settings) {
	if !mc.IsStale() {
		return
	}
	mc.RefreshAsync(s)
}

// RefreshAsync fetches live models in a background goroutine without blocking typing.
func (mc *ModelCatalog) RefreshAsync(s *config.Settings) {
	mc.mu.Lock()
	if mc.refreshing {
		mc.mu.Unlock()
		return
	}
	mc.refreshing = true
	mc.mu.Unlock()

	go func() {
		defer func() {
			mc.mu.Lock()
			mc.refreshing = false
			mc.mu.Unlock()
		}()
		_, _ = mc.RefreshSync(s)
	}()
}

// RefreshSync refreshes the catalog synchronously: first probing a running local
// Unjess daemon (/api/studio/models or /api/harness/models) with a short timeout,
// and falling back to in-process config.DiscoverModels.
func (mc *ModelCatalog) RefreshSync(s *config.Settings) ([]ModelEntry, error) {
	if s == nil {
		s = config.LoadConfig()
	}

	entries, source, daemonOK := fetchModelsFromDaemon(s)
	if len(entries) == 0 {
		disc := config.DiscoverModels(s, "", "")
		entries = parseRawModelsMap(disc, s)
		source = "discover"
	}

	entries = enrichEntries(entries, s)

	mc.mu.Lock()
	if len(entries) > 0 || len(mc.entries) == 0 {
		mc.entries = entries
	}
	mc.fetchedAt = time.Now()
	mc.daemonOnline = daemonOK
	cb := mc.onRefresh
	out := make([]ModelEntry, len(mc.entries))
	copy(out, mc.entries)
	mc.mu.Unlock()

	if len(entries) > 0 {
		mc.saveDiskCache(diskModelCache{
			FetchedAt: time.Now(),
			Source:    source,
			Models:    entries,
		})
	}
	if cb != nil {
		cb()
	}
	return out, nil
}

// EnsureForValidation returns an up-to-date snapshot suitable for validating /model <name>.
// If empty or stale, it runs a bounded synchronous refresh.
func (mc *ModelCatalog) EnsureForValidation(s *config.Settings, timeout time.Duration) []ModelEntry {
	entries := mc.Entries(s)
	if len(entries) > 0 && !mc.IsStale() {
		return entries
	}

	if timeout <= 0 {
		timeout = 4 * time.Second
	}
	done := make(chan []ModelEntry, 1)
	go func() {
		res, _ := mc.RefreshSync(s)
		done <- res
	}()

	select {
	case res := <-done:
		if len(res) > 0 {
			return res
		}
	case <-time.After(timeout):
	}
	return mc.Entries(s)
}

func (mc *ModelCatalog) loadDiskCache() (diskModelCache, bool) {
	if mc.cachePath == "" {
		return diskModelCache{}, false
	}
	data, err := os.ReadFile(mc.cachePath)
	if err != nil || len(data) == 0 {
		return diskModelCache{}, false
	}
	var c diskModelCache
	if err := json.Unmarshal(data, &c); err != nil {
		return diskModelCache{}, false
	}
	return c, true
}

func (mc *ModelCatalog) saveDiskCache(c diskModelCache) {
	if mc.cachePath == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(mc.cachePath), 0755); err != nil {
		return
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return
	}
	tmp := mc.cachePath + ".tmp"
	if err := os.WriteFile(tmp, b, 0600); err != nil {
		return
	}
	_ = os.Rename(tmp, mc.cachePath)
}

func fetchModelsFromDaemon(s *config.Settings) ([]ModelEntry, string, bool) {
	baseURL := GetDaemonBaseURL(s)
	if baseURL == "" {
		return nil, "", false
	}
	client := &http.Client{Timeout: 400 * time.Millisecond}
	routes := []string{"/api/studio/models", "/api/harness/models"}
	for _, route := range routes {
		req, err := http.NewRequest("GET", baseURL+route, nil)
		if err != nil {
			continue
		}
		if s != nil && s.MobilePin != "" {
			req.Header.Set("X-Pin", s.MobilePin)
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, "", false
		}
		if resp.StatusCode != http.StatusOK {
			_ = resp.Body.Close()
			continue
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
		_ = resp.Body.Close()
		if err != nil {
			continue
		}
		var payload map[string]any
		if err := json.Unmarshal(body, &payload); err != nil {
			continue
		}
		entries := parseRawModelsMap(payload, s)
		if len(entries) > 0 {
			return entries, "daemon:" + route, true
		}
	}
	return nil, "", false
}

func buildStaticSeedEntries(s *config.Settings) []ModelEntry {
	var out []ModelEntry
	if s == nil {
		return out
	}

	for _, prov := range config.ProviderOrder {
		if !providerHasConfiguredKey(s, prov) {
			continue
		}
		models := config.CloudProviderModels[prov]
		for _, m := range models {
			entry := mapToModelEntry(m, prov, s)
			if entry.ID != "" {
				out = append(out, entry)
			}
		}
	}

	for _, cp := range config.LoadCustomProviders() {
		for _, mID := range cp.Models {
			mID = strings.TrimSpace(mID)
			if mID == "" {
				continue
			}
			lowM := strings.ToLower(mID)
			hasThinking := strings.Contains(lowM, "reason") || strings.Contains(lowM, "r1") || strings.Contains(lowM, "thinking") || strings.Contains(lowM, "qwq")
			ctxSize := cp.ContextSize
			if ctxSize <= 0 {
				ctxSize = agent.GetModelContextLimit(mID, s.ContextWindowOverride)
			}
			out = append(out, ModelEntry{
				ID:             mID,
				Name:           fmt.Sprintf("%s (%s)", mID, cp.Name),
				Provider:       cp.Name,
				ProviderID:     strings.ToLower(strings.TrimSpace(cp.ID)),
				Desc:           fmt.Sprintf("Custom provider %s", cp.Name),
				ContextWindow:  ctxSize,
				IsCloud:        true,
				HasTools:       true,
				HasThinking:    hasThinking,
				SupportsEffort: hasThinking,
			})
		}
	}

	return out
}

func providerHasConfiguredKey(s *config.Settings, prov string) bool {
	if s == nil {
		return false
	}
	keyNames := config.KeyEnvMap[prov]
	for _, k := range keyNames {
		if s.APIKeys != nil {
			if strings.TrimSpace(s.APIKeys[k]) != "" {
				return true
			}
		}
		if strings.TrimSpace(os.Getenv(k)) != "" {
			return true
		}
	}
	if s.APIKeyPool != nil {
		for _, k := range keyNames {
			if len(s.APIKeyPool[k]) > 0 {
				return true
			}
		}
	}
	return false
}

func parseRawModelsMap(disc map[string]any, s *config.Settings) []ModelEntry {
	if disc == nil {
		return nil
	}
	var rawModels []map[string]any
	if typed, ok := disc["models"].([]map[string]any); ok {
		rawModels = typed
	} else if anySlice, ok := disc["models"].([]any); ok {
		for _, item := range anySlice {
			if m, ok := item.(map[string]any); ok {
				rawModels = append(rawModels, m)
			}
		}
	}
	out := make([]ModelEntry, 0, len(rawModels))
	for _, m := range rawModels {
		entry := mapToModelEntry(m, "", s)
		if entry.ID != "" {
			out = append(out, entry)
		}
	}
	return out
}

func mapToModelEntry(m map[string]any, defaultProviderID string, s *config.Settings) ModelEntry {
	id := strings.TrimSpace(fmt.Sprint(m["id"]))
	if id == "<nil>" {
		id = ""
	}
	name := strings.TrimSpace(fmt.Sprint(m["name"]))
	if name == "" || name == "<nil>" {
		name = id
	}
	prov := strings.TrimSpace(fmt.Sprint(m["provider"]))
	if prov == "<nil>" {
		prov = ""
	}
	provID := strings.TrimSpace(fmt.Sprint(m["provider_id"]))
	if provID == "<nil>" {
		provID = ""
	}
	if provID == "" {
		provID = defaultProviderID
	}
	if provID == "" && prov != "" {
		provID = normalizeProviderID(prov)
	}
	if provID == "" && id != "" {
		provID = llm.DetectProvider(id, "")
	}
	if prov == "" {
		prov = provID
	}

	desc := strings.TrimSpace(fmt.Sprint(m["desc"]))
	if desc == "<nil>" {
		desc = ""
	}

	ctxWin := toInt(m["context_window"])
	if ctxWin == 0 {
		ctxWin = toInt(m["context_length"])
	}
	if ctxWin == 0 && id != "" {
		override := 0
		if s != nil {
			override = s.ContextWindowOverride
		}
		ctxWin = agent.GetModelContextLimit(id, override)
	}

	hasTools, _ := m["has_tools"].(bool)
	hasThinking, _ := m["has_thinking"].(bool)
	supportsEffort, _ := m["supports_effort"].(bool)
	isCloud, _ := m["is_cloud"].(bool)

	return ModelEntry{
		ID:             id,
		Name:           name,
		Provider:       prov,
		ProviderID:     strings.ToLower(provID),
		Desc:           desc,
		ContextWindow:  ctxWin,
		IsCloud:        isCloud,
		HasTools:       hasTools,
		HasThinking:    hasThinking,
		SupportsEffort: supportsEffort,
	}
}

func normalizeProviderID(prov string) string {
	p := strings.ToLower(strings.TrimSpace(prov))
	switch p {
	case "google", "gemini", "google deepmind":
		return "google"
	case "ollama api", "ollama cloud", "ollama-api":
		return "ollama-api"
	case "llama.cpp", "llamacpp":
		return "llamacpp"
	case "lm studio", "lmstudio":
		return "lmstudio"
	default:
		return strings.ReplaceAll(p, " ", "-")
	}
}

func enrichEntries(entries []ModelEntry, s *config.Settings) []ModelEntry {
	out := make([]ModelEntry, 0, len(entries))
	seen := make(map[string]bool, len(entries))
	override := 0
	if s != nil {
		override = s.ContextWindowOverride
	}
	for _, e := range entries {
		e.ID = strings.TrimSpace(e.ID)
		if e.ID == "" {
			continue
		}
		e.ProviderID = strings.ToLower(strings.TrimSpace(e.ProviderID))
		if e.ProviderID == "" && e.Provider != "" {
			e.ProviderID = normalizeProviderID(e.Provider)
		}
		if e.ProviderID == "" {
			e.ProviderID = llm.DetectProvider(e.ID, "")
		}
		if e.Provider == "" {
			e.Provider = e.ProviderID
		}
		if e.ContextWindow <= 0 {
			e.ContextWindow = agent.GetModelContextLimit(e.ID, override)
		}
		key := e.ProviderID + "::" + strings.ToLower(e.ID)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, e)
	}
	if s != nil {
		applyStarredFlags(out, s.StarredModels)
	}
	return out
}

func applyStarredFlags(entries []ModelEntry, starred []string) {
	for i := range entries {
		entries[i].Starred = isEntryStarred(entries[i], starred)
	}
}

func isEntryStarred(e ModelEntry, starred []string) bool {
	if len(starred) == 0 {
		return false
	}
	qualified := strings.ToLower(e.ProviderID + "::" + e.ID)
	bare := strings.ToLower(e.ID)
	for _, s := range starred {
		ls := strings.ToLower(strings.TrimSpace(s))
		if ls == "" {
			continue
		}
		if ls == qualified || ls == bare {
			return true
		}
	}
	return false
}

// ParseModelCommandArgs extracts optional --force flag and the model identifier from args.
func ParseModelCommandArgs(args string) (modelArg string, force bool) {
	fields := strings.Fields(args)
	var rest []string
	for _, f := range fields {
		if f == "--force" || f == "-f" {
			force = true
			continue
		}
		rest = append(rest, f)
	}
	return strings.TrimSpace(strings.Join(rest, " ")), force
}

// ResolveAndValidateModel checks a requested model string against the known catalog.
// It never silently approves typos when catalog is non-empty unless force is true.
func ResolveAndValidateModel(catalog []ModelEntry, activeProvider, rawArg string, force bool) ModelMatchResult {
	target := strings.TrimSpace(rawArg)
	res := ModelMatchResult{
		TargetModel: target,
		Forced:      force,
	}
	if target == "" {
		return res
	}

	if force {
		prov, mod := splitQualifiedModel(target)
		if prov == "" {
			prov = llm.DetectProvider(mod, activeProvider)
		}
		res.Matched = true
		res.TargetModel = mod
		res.ProviderID = strings.ToLower(prov)
		return res
	}

	if len(catalog) == 0 {
		prov, mod := splitQualifiedModel(target)
		if prov == "" {
			prov = llm.DetectProvider(mod, activeProvider)
		}
		res.Matched = true
		res.OfflinePass = true
		res.TargetModel = mod
		res.ProviderID = strings.ToLower(prov)
		return res
	}

	lowTarget := strings.ToLower(target)

	// 1. Explicit provider_id::id match
	if idx := strings.Index(target, "::"); idx != -1 {
		wantProv := strings.ToLower(strings.TrimSpace(target[:idx]))
		wantID := strings.ToLower(strings.TrimSpace(target[idx+2:]))
		for _, e := range catalog {
			if strings.ToLower(e.ProviderID) == wantProv && strings.ToLower(e.ID) == wantID {
				res.Matched = true
				res.Entry = e
				res.TargetModel = e.ID
				res.ProviderID = e.ProviderID
				return res
			}
		}
	}

	// 2. Exact case-insensitive ID match across catalog (preserves OpenRouter IDs like "openai/gpt-6.3-astra")
	var exactMatches []ModelEntry
	for _, e := range catalog {
		if strings.ToLower(e.ID) == lowTarget {
			exactMatches = append(exactMatches, e)
		}
	}

	// 3. Explicit provider_id/id match if no literal ID matched (e.g. "google/gemini-4-carbon")
	if len(exactMatches) == 0 {
		if idx := strings.Index(target, "/"); idx != -1 {
			wantProv := normalizeProviderID(target[:idx])
			wantID := strings.ToLower(strings.TrimSpace(target[idx+1:]))
			for _, e := range catalog {
				if strings.ToLower(e.ProviderID) == wantProv && strings.ToLower(e.ID) == wantID {
					res.Matched = true
					res.Entry = e
					res.TargetModel = e.ID
					res.ProviderID = e.ProviderID
					return res
				}
			}
		}
	}

	if len(exactMatches) == 1 {
		e := exactMatches[0]
		res.Matched = true
		res.Entry = e
		res.TargetModel = e.ID
		res.ProviderID = e.ProviderID
		return res
	}
	if len(exactMatches) > 1 {
		chosen := exactMatches[0]
		lowActive := strings.ToLower(strings.TrimSpace(activeProvider))
		foundPreferred := false
		for _, e := range exactMatches {
			if lowActive != "" && strings.ToLower(e.ProviderID) == lowActive {
				chosen = e
				foundPreferred = true
				break
			}
		}
		if !foundPreferred {
			for _, e := range exactMatches {
				if e.Starred {
					chosen = e
					break
				}
			}
		}
		res.Matched = true
		res.Ambiguous = true
		res.Entry = chosen
		res.TargetModel = chosen.ID
		res.ProviderID = chosen.ProviderID
		res.Alternates = exactMatches
		return res
	}

	// 4. Not matched -> compute ranked fuzzy / Damerau-Levenshtein suggestions.
	res.Suggestions = suggestModels(target, catalog, 5)
	return res
}

func splitQualifiedModel(raw string) (providerID, modelID string) {
	if idx := strings.Index(raw, "::"); idx != -1 {
		return strings.ToLower(strings.TrimSpace(raw[:idx])), strings.TrimSpace(raw[idx+2:])
	}
	return "", strings.TrimSpace(raw)
}

func suggestModels(query string, catalog []ModelEntry, maxResults int) []ModelSuggestion {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" || len(catalog) == 0 {
		return nil
	}
	nq := NormalizeKey(q)
	qLen := len([]rune(q))
	maxDist := maxInt(3, qLen/2)
	if maxDist > 8 {
		maxDist = 8
	}

	// Strip optional provider prefix when scoring typos against model IDs
	qBare := q
	if idx := strings.Index(q, "::"); idx != -1 {
		qBare = q[idx+2:]
	}

	var scored []ModelSuggestion
	seen := make(map[string]bool)
	for _, e := range catalog {
		key := e.ProviderID + "::" + strings.ToLower(e.ID)
		if seen[key] {
			continue
		}
		seen[key] = true

		idLow := strings.ToLower(e.ID)
		qualLow := strings.ToLower(e.ProviderID + "::" + e.ID)

		dist := DamerauLevenshtein(qBare, idLow)
		normDist := DamerauLevenshtein(NormalizeKey(qBare), NormalizeKey(idLow))
		if normDist < dist {
			dist = normDist
		}
		if qBare != q {
			qDist := DamerauLevenshtein(q, qualLow)
			if qDist < dist {
				dist = qDist
			}
		}

		scoreID, matchedID := FuzzyScore(qBare, idLow)
		scoreName, matchedName := FuzzyScore(qBare, e.Name)
		score := scoreID
		matched := matchedID
		if matchedName && scoreName-40 > score {
			score = scoreName - 40
			matched = true
		}

		// Boost when normalized prefix shares many leading characters (e.g. "claud-sonnet-5-5")
		if dist > maxDist && !matched {
			continue
		}
		if !matched {
			score = maxInt(1, 220-dist*25)
		} else if dist == 0 {
			score += 500
		} else if dist <= 2 {
			score += 120
		}
		if nq != "" && nq == NormalizeKey(idLow) {
			score += 400
		}
		if e.Starred {
			score += 20
		}

		scored = append(scored, ModelSuggestion{
			Entry:    e,
			Distance: dist,
			Score:    score,
		})
	}

	sort.Slice(scored, func(i, j int) bool {
		if scored[i].Score != scored[j].Score {
			return scored[i].Score > scored[j].Score
		}
		if scored[i].Distance != scored[j].Distance {
			return scored[i].Distance < scored[j].Distance
		}
		return scored[i].Entry.ID < scored[j].Entry.ID
	})

	if len(scored) > maxResults {
		scored = scored[:maxResults]
	}
	return scored
}

// BuildModelCompletions produces grouped, ranked autocomplete items for `/model <prefix>`.
// Group order: Starred -> Active & Active Provider -> All Other Synced Models.
func BuildModelCompletions(catalog []ModelEntry, sess *CommandSession, query string) []CompletionItem {
	if len(catalog) == 0 {
		return nil
	}
	q := strings.ToLower(strings.TrimSpace(query))

	// Count duplicate IDs across providers so we emit provider_id::id only when needed to disambiguate.
	idCounts := make(map[string]int, len(catalog))
	for _, e := range catalog {
		idCounts[strings.ToLower(e.ID)]++
	}

	activeModel := ""
	activeProvider := ""
	var starredOrder map[string]int
	if sess != nil {
		activeModel = strings.ToLower(strings.TrimSpace(sess.Model))
		if sess.Settings != nil {
			activeProvider = strings.ToLower(strings.TrimSpace(sess.Settings.Provider))
			starredOrder = make(map[string]int, len(sess.Settings.StarredModels))
			for idx, st := range sess.Settings.StarredModels {
				starredOrder[strings.ToLower(strings.TrimSpace(st))] = idx
			}
		}
		if activeProvider == "" && activeModel != "" {
			activeProvider = llm.DetectProvider(activeModel, "")
		}
	}

	type rankedModel struct {
		entry ModelEntry
		group int // 0=starred, 1=active/provider, 2=other
		starI int
		score int
	}

	var matched []rankedModel
	for _, e := range catalog {
		bestScore := 1
		if q != "" {
			s1, ok1 := FuzzyScore(q, e.ID)
			s2, ok2 := FuzzyScore(q, e.ProviderID+"::"+e.ID)
			s3, ok3 := FuzzyScore(q, e.Name)
			s4, ok4 := FuzzyScore(q, e.Provider)
			s5, ok5 := FuzzyScore(q, e.Desc)
			if !ok1 && !ok2 && !ok3 && !ok4 && !ok5 {
				continue
			}
			bestScore = 0
			for _, pair := range []struct {
				ok bool
				sc int
			}{
				{ok1, s1 + 80},
				{ok2, s2 + 60},
				{ok3, s3 + 30},
				{ok4, s4},
				{ok5, s5 - 50},
			} {
				if pair.ok && pair.sc > bestScore {
					bestScore = pair.sc
				}
			}
		}

		group := 2
		starI := 999999
		isActive := activeModel != "" && strings.ToLower(e.ID) == activeModel &&
			(activeProvider == "" || e.ProviderID == activeProvider || idCounts[activeModel] == 1)

		if e.Starred {
			group = 0
			qualKey := strings.ToLower(e.ProviderID + "::" + e.ID)
			if idx, ok := starredOrder[qualKey]; ok {
				starI = idx
			} else if idx, ok := starredOrder[strings.ToLower(e.ID)]; ok {
				starI = idx
			}
		} else if isActive || (activeProvider != "" && e.ProviderID == activeProvider) {
			group = 1
			if isActive {
				bestScore += 200
			}
		}

		matched = append(matched, rankedModel{
			entry: e,
			group: group,
			starI: starI,
			score: bestScore,
		})
	}

	sort.Slice(matched, func(i, j int) bool {
		if matched[i].group != matched[j].group {
			return matched[i].group < matched[j].group
		}
		if matched[i].group == 0 && matched[i].starI != matched[j].starI && q == "" {
			return matched[i].starI < matched[j].starI
		}
		if matched[i].score != matched[j].score {
			return matched[i].score > matched[j].score
		}
		if matched[i].entry.ProviderID != matched[j].entry.ProviderID {
			return matched[i].entry.ProviderID < matched[j].entry.ProviderID
		}
		return matched[i].entry.ID < matched[j].entry.ID
	})

	items := make([]CompletionItem, 0, len(matched))
	for _, rm := range matched {
		e := rm.entry
		insertModel := e.ID
		if idCounts[strings.ToLower(e.ID)] > 1 && e.ProviderID != "" {
			insertModel = e.ProviderID + "::" + e.ID
		}

		prefix := "  "
		if e.Starred {
			prefix = "★ "
		}
		label := fmt.Sprintf("%s%s/%s", prefix, e.ProviderID, e.ID)
		if e.ProviderID == "" {
			label = prefix + e.ID
		}

		var badges []string
		if ctxHint := FormatContextHint(e.ContextWindow); ctxHint != "" {
			badges = append(badges, ctxHint)
		}
		if e.HasTools {
			badges = append(badges, "tools")
		}
		if e.HasThinking {
			badges = append(badges, "think")
		}
		if activeModel != "" && strings.ToLower(e.ID) == activeModel && (activeProvider == "" || e.ProviderID == activeProvider || idCounts[activeModel] == 1) {
			badges = append(badges, "ACTIVE")
		}

		groupName := "Models"
		switch rm.group {
		case 0:
			groupName = "★ Starred"
		case 1:
			groupName = "Active & Provider"
		}

		items = append(items, CompletionItem{
			Label:      label,
			InsertText: "/model " + insertModel,
			Desc:       strings.Join(badges, " · "),
			Group:      groupName,
		})
	}
	return items
}

// FormatContextHint formats a token context window into a compact hint (e.g. "1M", "500k", "32k").
func FormatContextHint(tokens int) string {
	if tokens <= 0 {
		return ""
	}
	if tokens >= 1000000 && tokens%1000000 == 0 {
		return fmt.Sprintf("%dM", tokens/1000000)
	}
	if tokens >= 1000000 {
		return fmt.Sprintf("%.1fM", float64(tokens)/1000000.0)
	}
	if tokens >= 1000 {
		return fmt.Sprintf("%dk", tokens/1000)
	}
	return fmt.Sprintf("%d", tokens)
}

func toggleStarredModel(s *config.Settings, modelKey string, star bool) bool {
	if s == nil {
		return false
	}
	want := strings.ToLower(strings.TrimSpace(modelKey))
	if want == "" {
		return false
	}
	_, wantBare := splitQualifiedModel(want)
	filtered := make([]string, 0, len(s.StarredModels)+1)
	found := false
	for _, existing := range s.StarredModels {
		le := strings.ToLower(strings.TrimSpace(existing))
		if le == want || (wantBare != "" && le == wantBare) {
			found = true
			if star {
				filtered = append(filtered, existing)
			}
			continue
		}
		filtered = append(filtered, existing)
	}
	if star && !found {
		filtered = append(filtered, modelKey)
		s.StarredModels = filtered
		return true
	}
	s.StarredModels = filtered
	return found
}
