package memory

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

var (
	memoryMu             sync.RWMutex
	errCorruptMemoryFile = errors.New("corrupt memory JSON file")
)

var memoryStopwords = map[string]bool{
	"a": true, "an": true, "the": true, "and": true, "or": true, "but": true,
	"in": true, "on": true, "at": true, "to": true, "for": true, "of": true,
	"with": true, "by": true, "from": true, "as": true, "is": true, "are": true,
	"was": true, "were": true, "be": true, "been": true, "being": true,
	"it": true, "this": true, "that": true, "these": true, "those": true,
	"i": true, "you": true, "he": true, "she": true, "we": true, "they": true,
	"my": true, "your": true, "his": true, "her": true, "our": true, "their": true,
	"do": true, "does": true, "did": true, "have": true, "has": true, "had": true,
	"can": true, "could": true, "will": true, "would": true, "should": true,
	"may": true, "might": true, "not": true, "no": true, "so": true, "if": true,
	"then": true, "than": true, "very": true, "just": true, "about": true,
	"into": true, "over": true, "after": true, "before": true, "up": true,
	"down": true, "out": true, "off": true, "all": true, "any": true, "some": true,
	"what": true, "which": true, "who": true, "how": true, "when": true, "where": true, "why": true,
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	count := 0
	for i := range s {
		if count == maxRunes {
			return s[:i]
		}
		count++
	}
	return s
}

func tokenizeText(text string, filterStopwords bool) []string {
	raw := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	if len(raw) == 0 {
		return nil
	}
	if !filterStopwords {
		return raw
	}
	var filtered []string
	for _, tok := range raw {
		if memoryStopwords[tok] {
			continue
		}
		if utf8.RuneCountInString(tok) <= 1 && !allDigits(tok) {
			continue
		}
		filtered = append(filtered, tok)
	}
	return filtered
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

func backupCorruptMemoryFileLocked(filePath string) (string, error) {
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return "", err
	}
	ts := time.Now().UTC().Format("20060102T150405.000000000Z")
	bakPath := fmt.Sprintf("%s.corrupt-%s.bak", filePath, ts)
	if err := atomicWriteBytes(bakPath, raw, 0600); err != nil {
		return "", err
	}
	return bakPath, nil
}

func atomicWriteBytes(filePath string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(filePath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("failed creating memory directory: %w", err)
	}
	if fi, err := os.Stat(filePath); err == nil {
		perm = fi.Mode().Perm()
	}
	tmp, err := os.CreateTemp(dir, ".memories-*.tmp")
	if err != nil {
		return fmt.Errorf("failed creating tmp memory file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("failed writing tmp memory file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("failed syncing tmp memory file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("failed closing tmp memory file: %w", err)
	}
	_ = os.Chmod(tmpPath, perm)
	if err := os.Rename(tmpPath, filePath); err != nil {
		return fmt.Errorf("failed renaming tmp memory file: %w", err)
	}
	cleanup = false
	return nil
}

// MemoryEntry represents a single persistent cross-session memory.
type MemoryEntry struct {
	ID        string   `json:"id"`
	Key       string   `json:"key"`
	Category  string   `json:"category"`
	Content   string   `json:"content"`
	Workspace string   `json:"workspace,omitempty"`
	Tags      []string `json:"tags,omitempty"`
	CreatedAt string   `json:"created_at"`
	UpdatedAt string   `json:"updated_at"`
}

// MemoryFilePath returns the absolute path to ~/.unjess/memory/memories.json,
// or the override specified in UNJESS_MEMORY_PATH (useful for unit tests).
func MemoryFilePath() string {
	if override := strings.TrimSpace(os.Getenv("UNJESS_MEMORY_PATH")); override != "" {
		return override
	}

	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		home = "."
	}
	return filepath.Join(home, ".unjess", "memory", "memories.json")
}

func generateID(length int) string {
	b := make([]byte, length/2+1)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)[:length]
}

// normalizeWorkspaceKey canonicalizes a workspace identifier or path across
// Windows/POSIX separators so exact workspace comparisons avoid false misses
// or partial substring collisions.
func normalizeWorkspaceKey(ws string) string {
	clean := strings.TrimSpace(ws)
	if clean == "" {
		return ""
	}
	if strings.EqualFold(clean, "global") {
		return "global"
	}
	clean = strings.ReplaceAll(clean, "\\", "/")
	for strings.Contains(clean, "//") {
		clean = strings.ReplaceAll(clean, "//", "/")
	}
	for len(clean) > 1 && strings.HasSuffix(clean, "/") {
		if len(clean) == 3 && clean[1] == ':' {
			break
		}
		clean = strings.TrimSuffix(clean, "/")
	}
	return strings.ToLower(clean)
}

// LoadMemories reads and parses all saved cross-session memories from disk.
// Returns an empty slice if the file does not yet exist.
func LoadMemories() ([]MemoryEntry, error) {
	memoryMu.RLock()
	defer memoryMu.RUnlock()

	return loadMemoriesLocked()
}

func loadMemoriesLocked() ([]MemoryEntry, error) {
	filePath := MemoryFilePath()
	data, err := os.ReadFile(filePath)
	if err != nil {
		if os.IsNotExist(err) {
			return make([]MemoryEntry, 0), nil
		}
		return nil, fmt.Errorf("failed reading memories file: %w", err)
	}

	if len(strings.TrimSpace(string(data))) == 0 {
		return make([]MemoryEntry, 0), nil
	}

	var entries []MemoryEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, fmt.Errorf("%w: failed unmarshaling memories: %v", errCorruptMemoryFile, err)
	}

	return entries, nil
}

// SaveMemory saves or updates a cross-session memory entry.
// If an entry with the same Key exists (case-insensitive), it is updated in-place.
// Otherwise, a new memory entry is appended.
func SaveMemory(key, category, content, workspace string, tags []string) (MemoryEntry, error) {
	memoryMu.Lock()
	defer memoryMu.Unlock()

	cleanKey := strings.TrimSpace(key)
	if cleanKey == "" {
		return MemoryEntry{}, fmt.Errorf("memory key cannot be empty")
	}
	cleanContent := strings.TrimSpace(content)
	if cleanContent == "" {
		return MemoryEntry{}, fmt.Errorf("memory content cannot be empty")
	}

	cleanCategory := strings.ToLower(strings.TrimSpace(category))
	if cleanCategory == "" {
		cleanCategory = "fact"
	}
	switch cleanCategory {
	case "preference", "project", "fact", "decision", "architecture":
	default:
		// Accept custom categories or normalize
		if cleanCategory == "" {
			cleanCategory = "fact"
		}
	}

	cleanWS := strings.TrimSpace(workspace)
	if cleanWS == "" || strings.EqualFold(cleanWS, "global") {
		cleanWS = "global"
	}

	now := time.Now().UTC().Format(time.RFC3339)

	entries, err := loadMemoriesLocked()
	if err != nil {
		if errors.Is(err, errCorruptMemoryFile) {
			filePath := MemoryFilePath()
			if bakPath, bakErr := backupCorruptMemoryFileLocked(filePath); bakErr == nil {
				return MemoryEntry{}, fmt.Errorf("refusing to overwrite corrupt memories file (preserved backup at %s): %w", bakPath, err)
			}
			return MemoryEntry{}, fmt.Errorf("refusing to overwrite corrupt memories file: %w", err)
		}
		return MemoryEntry{}, err
	}

	var clonedTags []string
	if tags != nil {
		clonedTags = append([]string(nil), tags...)
	}

	targetScope := normalizeWorkspaceKey(cleanWS)
	var targetIndex = -1
	for i, entry := range entries {
		entryScope := normalizeWorkspaceKey(entry.Workspace)
		if entryScope == "" {
			entryScope = "global"
		}
		if strings.EqualFold(entry.Key, cleanKey) && entryScope == targetScope {
			targetIndex = i
			break
		}
	}

	var savedEntry MemoryEntry
	if targetIndex >= 0 {
		// Update existing
		existing := entries[targetIndex]
		existing.Category = cleanCategory
		existing.Content = cleanContent
		if cleanWS != "" {
			existing.Workspace = cleanWS
		}
		if tags != nil {
			existing.Tags = clonedTags
		}
		existing.UpdatedAt = now
		entries[targetIndex] = existing
		savedEntry = existing
	} else {
		// Create new
		savedEntry = MemoryEntry{
			ID:        "mem_" + generateID(8),
			Key:       cleanKey,
			Category:  cleanCategory,
			Content:   cleanContent,
			Workspace: cleanWS,
			Tags:      clonedTags,
			CreatedAt: now,
			UpdatedAt: now,
		}
		entries = append(entries, savedEntry)
	}

	if err := saveMemoriesLocked(entries); err != nil {
		return MemoryEntry{}, err
	}

	// Return a copy so callers cannot mutate slice backing arrays.
	savedEntry.Tags = append([]string(nil), savedEntry.Tags...)
	return savedEntry, nil
}

func saveMemoriesLocked(entries []MemoryEntry) error {
	filePath := MemoryFilePath()
	data, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return fmt.Errorf("failed marshaling memories: %w", err)
	}
	return atomicWriteBytes(filePath, data, 0600)
}

// RelocateWorkspace updates all persistent memories whose workspace matches oldPath
// so they point to newPath after a project directory move.
func RelocateWorkspace(oldPath, newPath string) (int, error) {
	oldKey := normalizeWorkspaceKey(oldPath)
	newClean := filepath.Clean(strings.TrimSpace(newPath))
	if oldKey == "" || newClean == "" || newClean == "." {
		return 0, nil
	}

	memoryMu.Lock()
	defer memoryMu.Unlock()

	entries, err := loadMemoriesLocked()
	if err != nil {
		return 0, err
	}

	moved := 0
	for i := range entries {
		if normalizeWorkspaceKey(entries[i].Workspace) == oldKey {
			entries[i].Workspace = newClean
			moved++
		}
	}
	if moved > 0 {
		if err := saveMemoriesLocked(entries); err != nil {
			return 0, err
		}
	}
	return moved, nil
}

func scoreMemoryBM25(entries []MemoryEntry, query, targetWS string, minScore float64) []MemoryEntry {
	cleanQuery := strings.ToLower(strings.TrimSpace(query))
	if len(entries) == 0 {
		return make([]MemoryEntry, 0)
	}

	type scoredEntry struct {
		entry MemoryEntry
		score float64
	}

	if cleanQuery == "" {
		scored := make([]scoredEntry, 0, len(entries))
		for _, entry := range entries {
			entryWS := normalizeWorkspaceKey(entry.Workspace)
			s := 1.0
			if targetWS != "" && entryWS == targetWS {
				s = 2.0
			}
			scored = append(scored, scoredEntry{entry: entry, score: s})
		}
		sort.SliceStable(scored, func(i, j int) bool {
			if scored[i].score != scored[j].score {
				return scored[i].score > scored[j].score
			}
			if scored[i].entry.UpdatedAt != scored[j].entry.UpdatedAt {
				return scored[i].entry.UpdatedAt > scored[j].entry.UpdatedAt
			}
			if scored[i].entry.Key != scored[j].entry.Key {
				return scored[i].entry.Key < scored[j].entry.Key
			}
			return scored[i].entry.ID < scored[j].entry.ID
		})
		res := make([]MemoryEntry, len(scored))
		for i, s := range scored {
			res[i] = s.entry
		}
		return res
	}

	queryTokens := tokenizeText(cleanQuery, true)
	if len(queryTokens) == 0 {
		queryTokens = tokenizeText(cleanQuery, false)
	}
	// Deduplicate query tokens while preserving order
	seenQ := make(map[string]bool, len(queryTokens))
	uniqQuery := make([]string, 0, len(queryTokens))
	for _, qt := range queryTokens {
		if !seenQ[qt] {
			seenQ[qt] = true
			uniqQuery = append(uniqQuery, qt)
		}
	}

	// Build field-weighted term frequencies per document
	type docStats struct {
		entry  MemoryEntry
		tf     map[string]float64
		docLen float64
	}

	docs := make([]docStats, len(entries))
	df := make(map[string]int, len(uniqQuery))
	totalLen := 0.0

	for i, e := range entries {
		tf := make(map[string]float64)
		addTokens := func(text string, weight float64) {
			for _, tok := range tokenizeText(text, true) {
				tf[tok] += weight
			}
		}
		addTokens(e.Key, 3.0)
		for _, tag := range e.Tags {
			addTokens(tag, 2.5)
		}
		addTokens(e.Category, 1.0)
		addTokens(e.Content, 1.0)

		dl := 0.0
		for _, w := range tf {
			dl += w
		}
		if dl < 1.0 {
			dl = 1.0
		}
		totalLen += dl

		for _, qt := range uniqQuery {
			if tf[qt] > 0 {
				df[qt]++
			}
		}
		docs[i] = docStats{entry: e, tf: tf, docLen: dl}
	}

	nDocs := float64(len(docs))
	avgDL := totalLen / nDocs
	if avgDL <= 0 {
		avgDL = 1.0
	}

	const k1 = 1.2
	const b = 0.75

	var scored []scoredEntry
	for _, d := range docs {
		e := d.entry
		bm25 := 0.0
		matchedTerms := 0

		for _, qt := range uniqQuery {
			freq := d.tf[qt]
			if freq <= 0 {
				continue
			}
			matchedTerms++
			docFreq := float64(df[qt])
			// Non-negative Lucene BM25+ IDF so small corpora (N=1..3) remain strictly positive.
			idf := math.Log(1.0 + (nDocs-docFreq+0.5)/(docFreq+0.5))
			denom := freq + k1*(1.0-b+b*(d.docLen/avgDL))
			bm25 += idf * (freq * (k1 + 1.0)) / denom
		}

		// Exact key / tag / phrase boosts
		bonus := 0.0
		exactMatch := false
		entryKeyLower := strings.ToLower(e.Key)
		entryContentLower := strings.ToLower(e.Content)
		entryCatLower := strings.ToLower(e.Category)

		if entryKeyLower == cleanQuery {
			bonus += 10.0
			exactMatch = true
		} else if len(cleanQuery) >= 2 && strings.Contains(entryKeyLower, cleanQuery) {
			bonus += 3.0
			exactMatch = true
		}

		for _, tag := range e.Tags {
			tagLower := strings.ToLower(tag)
			if tagLower == cleanQuery {
				bonus += 4.0
				exactMatch = true
			} else if len(cleanQuery) >= 2 && strings.Contains(tagLower, cleanQuery) {
				bonus += 1.5
				exactMatch = true
			}
		}

		if len(cleanQuery) >= 2 && strings.Contains(entryContentLower, cleanQuery) {
			bonus += 1.5
			exactMatch = true
		} else if len(cleanQuery) >= 2 && strings.Contains(entryCatLower, cleanQuery) {
			bonus += 0.5
			exactMatch = true
		}

		if matchedTerms == 0 && !exactMatch {
			continue
		}

		totalScore := bm25 + bonus
		// Multi-term coverage boost rewards entries matching a larger fraction of the query.
		if len(uniqQuery) > 1 && matchedTerms > 0 {
			totalScore *= 1.0 + 0.5*(float64(matchedTerms)/float64(len(uniqQuery)))
		}
		if targetWS != "" && normalizeWorkspaceKey(e.Workspace) == targetWS {
			totalScore += 0.5
		}

		if minScore > 0 && !exactMatch && totalScore < minScore {
			continue
		}
		if totalScore > 0 {
			scored = append(scored, scoredEntry{entry: e, score: totalScore})
		}
	}

	// Deterministic ranking: score desc, UpdatedAt desc, Key asc, ID asc
	sort.SliceStable(scored, func(i, j int) bool {
		if math.Abs(scored[i].score-scored[j].score) > 1e-9 {
			return scored[i].score > scored[j].score
		}
		if scored[i].entry.UpdatedAt != scored[j].entry.UpdatedAt {
			return scored[i].entry.UpdatedAt > scored[j].entry.UpdatedAt
		}
		if scored[i].entry.Key != scored[j].entry.Key {
			return scored[i].entry.Key < scored[j].entry.Key
		}
		return scored[i].entry.ID < scored[j].entry.ID
	})

	results := make([]MemoryEntry, len(scored))
	for i, s := range scored {
		results[i] = s.entry
	}
	return results
}

func filterMemoriesByScope(entries []MemoryEntry, category, workspace string) ([]MemoryEntry, string) {
	cleanCat := strings.ToLower(strings.TrimSpace(category))
	targetWS := normalizeWorkspaceKey(strings.TrimSpace(workspace))

	filtered := make([]MemoryEntry, 0, len(entries))
	for _, entry := range entries {
		if cleanCat != "" && !strings.EqualFold(entry.Category, cleanCat) {
			continue
		}
		entryWS := normalizeWorkspaceKey(entry.Workspace)
		if targetWS != "" && entryWS != "" && entryWS != "global" && entryWS != targetWS {
			continue
		}
		filtered = append(filtered, entry)
	}
	return filtered, targetWS
}

// SearchMemories searches and ranks memories by query, category, and workspace using
// BM25 field-weighted scoring with stopword filtering and deterministic tie-breaking.
// If query is empty, all memories matching category and workspace filters are returned.
func SearchMemories(query, category, workspace string) []MemoryEntry {
	memoryMu.RLock()
	defer memoryMu.RUnlock()

	entries, err := loadMemoriesLocked()
	if err != nil || len(entries) == 0 {
		return make([]MemoryEntry, 0)
	}

	candidates, targetWS := filterMemoriesByScope(entries, category, workspace)
	return scoreMemoryBM25(candidates, query, targetWS, 0)
}

// SearchMemoriesRelevant returns up to maxResults memories ranked by BM25 that satisfy
// the minimum relevance score threshold (preventing irrelevant memories from polluting prompts).
func SearchMemoriesRelevant(query, category, workspace string, maxResults int, minScore float64) []MemoryEntry {
	memoryMu.RLock()
	defer memoryMu.RUnlock()

	entries, err := loadMemoriesLocked()
	if err != nil || len(entries) == 0 {
		return make([]MemoryEntry, 0)
	}

	candidates, targetWS := filterMemoriesByScope(entries, category, workspace)
	results := scoreMemoryBM25(candidates, query, targetWS, minScore)
	if maxResults > 0 && len(results) > maxResults {
		results = results[:maxResults]
	}
	return results
}

// DeleteMemory deletes a memory entry by ID or by Key.
// Returns true if an entry was found and deleted, false otherwise.
func DeleteMemory(idOrKey string) (bool, error) {
	return DeleteMemoryScoped(idOrKey, "")
}

// DeleteMemoryScoped deletes a memory entry by ID or by Key. When workspace is non-empty,
// Key matching is restricted to that workspace (or "global" when workspace=="global");
// ID matching always targets the exact unique entry.
func DeleteMemoryScoped(idOrKey, workspace string) (bool, error) {
	memoryMu.Lock()
	defer memoryMu.Unlock()

	cleanIDOrKey := strings.TrimSpace(idOrKey)
	if cleanIDOrKey == "" {
		return false, fmt.Errorf("id or key cannot be empty")
	}
	targetWS := normalizeWorkspaceKey(workspace)

	entries, err := loadMemoriesLocked()
	if err != nil {
		return false, err
	}

	newEntries := make([]MemoryEntry, 0, len(entries))
	deleted := false
	for _, entry := range entries {
		if entry.ID == cleanIDOrKey {
			deleted = true
			continue
		}
		if strings.EqualFold(entry.Key, cleanIDOrKey) {
			if targetWS == "" {
				deleted = true
				continue
			}
			entryWS := normalizeWorkspaceKey(entry.Workspace)
			if entryWS == "" {
				entryWS = "global"
			}
			if entryWS == targetWS {
				deleted = true
				continue
			}
		}
		newEntries = append(newEntries, entry)
	}

	if !deleted {
		return false, nil
	}

	if err := saveMemoriesLocked(newEntries); err != nil {
		return false, err
	}
	return true, nil
}

// FormatForSystemPrompt loads saved memories, prioritizes global memories
// and those matching activeWorkspace, and formats them into a clean prompt block.
// If 0 memories exist, it returns a 2-line block confirming persistent memory is ENABLED.
func FormatForSystemPrompt(activeWorkspace string, maxEntries int) string {
	if maxEntries <= 0 {
		maxEntries = 30
	}

	entries, err := LoadMemories()
	if err != nil || len(entries) == 0 {
		return "Cross-Session Memory: ENABLED (~/.unjess/memory/memories.json).\nYou HAVE persistent memory across sessions via the memory_save, memory_recall, and memory_delete tools.\n"
	}

	cleanWS := strings.TrimSpace(activeWorkspace)
	targetWS := normalizeWorkspaceKey(cleanWS)

	// Score memories to prioritize active workspace + global memories (skip unrelated workspaces)
	type scored struct {
		entry MemoryEntry
		prio  int
	}

	var list []scored
	for _, entry := range entries {
		ws := normalizeWorkspaceKey(entry.Workspace)
		if ws == "" || ws == "global" {
			list = append(list, scored{entry: entry, prio: 10})
		} else if targetWS != "" && ws == targetWS {
			list = append(list, scored{entry: entry, prio: 20})
		}
	}

	if len(list) == 0 {
		return "Cross-Session Memory: ENABLED (~/.unjess/memory/memories.json).\nYou HAVE persistent memory across sessions via the memory_save, memory_recall, and memory_delete tools.\n"
	}

	// Deterministic sort: priority desc, UpdatedAt desc, Key asc, ID asc
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].prio != list[j].prio {
			return list[i].prio > list[j].prio
		}
		if list[i].entry.UpdatedAt != list[j].entry.UpdatedAt {
			return list[i].entry.UpdatedAt > list[j].entry.UpdatedAt
		}
		if list[i].entry.Key != list[j].entry.Key {
			return list[i].entry.Key < list[j].entry.Key
		}
		return list[i].entry.ID < list[j].entry.ID
	})

	if maxEntries > 12 {
		maxEntries = 12
	}
	if len(list) > maxEntries {
		list = list[:maxEntries]
	}

	var items []MemoryEntry
	for _, item := range list {
		items = append(items, item.entry)
	}
	return formatMemoryBlock(items)
}

// FormatRelevantForSystemPrompt selects only memories relevant to query (via BM25 threshold)
// within activeWorkspace and global scope so unrelated entries do not bloat prompts.
func FormatRelevantForSystemPrompt(activeWorkspace, query string, maxEntries int) string {
	if strings.TrimSpace(query) == "" {
		return FormatForSystemPrompt(activeWorkspace, maxEntries)
	}
	if maxEntries <= 0 {
		maxEntries = 6
	}
	if maxEntries > 12 {
		maxEntries = 12
	}
	matched := SearchMemoriesRelevant(query, "", activeWorkspace, maxEntries, 0.8)
	if len(matched) == 0 {
		return "Cross-Session Memory: ENABLED (~/.unjess/memory/memories.json).\nYou HAVE persistent memory across sessions via the memory_save, memory_recall, and memory_delete tools.\n"
	}
	return formatMemoryBlock(matched)
}

func formatMemoryBlock(items []MemoryEntry) string {
	var sb strings.Builder
	sb.WriteString("<cross_session_memory>\n")
	sb.WriteString("Persistent memories saved across sessions (use memory_save to add/update, memory_recall to search full content):\n")
	totalBudgetChars := 2200
	usedChars := 0
	for _, e := range items {
		cat := e.Category
		if cat == "" {
			cat = "fact"
		}
		content := strings.TrimSpace(e.Content)
		if utf8.RuneCountInString(content) > 260 {
			content = truncateRunes(content, 260) + "... [use memory_recall for full entry]"
		}
		line := fmt.Sprintf("- [%s] %s: %s\n", cat, e.Key, content)
		lineRunes := utf8.RuneCountInString(line)
		if usedChars+lineRunes > totalBudgetChars && usedChars > 0 {
			sb.WriteString("- ... [additional memories available via memory_recall]\n")
			break
		}
		sb.WriteString(line)
		usedChars += lineRunes
	}
	sb.WriteString("</cross_session_memory>\n")

	return sb.String()
}
