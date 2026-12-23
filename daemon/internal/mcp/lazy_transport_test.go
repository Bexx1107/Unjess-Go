package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

func seedManagerWithMockTools(configs map[string]ServerConfig, toolsByServer map[string][]ToolInfo) *Manager {
	mgr := NewManagerWithConfig(configs, "")
	for sname, tools := range toolsByServer {
		c := NewClient(nil, sname)
		c.initialized.Store(true)
		mgr.clients[sname] = c
		for _, t := range tools {
			if t.Server == "" {
				t.Server = sname
			}
			if t.PrefixedName == "" {
				t.PrefixedName = fmt.Sprintf("mcp_%s_%s", t.Server, t.Name)
			}
			if t.Parameters == nil {
				t.Parameters = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			mgr.allTools[t.PrefixedName] = t
		}
	}
	return mgr
}

func TestAvailableTools_DeterministicOrder50Runs(t *testing.T) {
	configs := map[string]ServerConfig{
		"zeta":  {Name: "zeta", Enabled: true},
		"alpha": {Name: "alpha", Enabled: true},
		"mid":   {Name: "mid", Enabled: true},
	}
	toolsByServer := map[string][]ToolInfo{
		"zeta":  {{Name: "z_two"}, {Name: "z_one"}, {Name: "z_alpha"}},
		"alpha": {{Name: "b_tool"}, {Name: "a_tool"}, {Name: "c_tool"}},
		"mid":   {{Name: "m2"}, {Name: "m1"}, {Name: "m3"}, {Name: "m0"}},
	}
	mgr := seedManagerWithMockTools(configs, toolsByServer)

	expected := []string{
		"mcp_alpha_a_tool",
		"mcp_alpha_b_tool",
		"mcp_alpha_c_tool",
		"mcp_mid_m0",
		"mcp_mid_m1",
		"mcp_mid_m2",
		"mcp_mid_m3",
		"mcp_zeta_z_alpha",
		"mcp_zeta_z_one",
		"mcp_zeta_z_two",
	}

	for run := 0; run < 50; run++ {
		got := mgr.AvailableTools()
		names := make([]string, len(got))
		for i, tool := range got {
			names[i] = tool.PrefixedName
		}
		if !reflect.DeepEqual(names, expected) {
			t.Fatalf("run %d: non-deterministic order: got %v, want %v", run, names, expected)
		}
	}
}

func TestEagerTools_AndSchemaIsolation(t *testing.T) {
	configs := map[string]ServerConfig{
		"lazy_srv": {Name: "lazy_srv", Enabled: true, Eager: false},
		"eager_srv": {
			Name:    "eager_srv",
			Enabled: true,
			Eager:   true,
		},
		"partial_srv": {
			Name:       "partial_srv",
			Enabled:    true,
			Eager:      false,
			EagerTools: []string{"pinned_a", "mcp_partial_srv_pinned_b"},
		},
	}
	toolsByServer := map[string][]ToolInfo{
		"lazy_srv": {{Name: "huge_tool", Description: "lazy tool"}},
		"eager_srv": {
			{Name: "beta", Parameters: map[string]any{"type": "object", "properties": map[string]any{"x": map[string]any{"type": "string"}}}},
			{Name: "alpha", Parameters: map[string]any{"type": "object"}},
		},
		"partial_srv": {
			{Name: "pinned_b"},
			{Name: "hidden"},
			{Name: "pinned_a"},
		},
	}
	mgr := seedManagerWithMockTools(configs, toolsByServer)

	eager := mgr.EagerTools()
	gotNames := make([]string, len(eager))
	for i, tool := range eager {
		gotNames[i] = tool.PrefixedName
	}
	wantNames := []string{
		"mcp_eager_srv_alpha",
		"mcp_eager_srv_beta",
		"mcp_partial_srv_pinned_a",
		"mcp_partial_srv_pinned_b",
	}
	if !reflect.DeepEqual(gotNames, wantNames) {
		t.Fatalf("EagerTools mismatch: got %v, want %v", gotNames, wantNames)
	}

	// Mutate returned schema and confirm internal copy is unaffected.
	eager[1].Parameters["mutated"] = true
	rechecked, ok := mgr.FindTool("eager_srv", "beta")
	if !ok {
		t.Fatal("expected eager_srv/beta to be found")
	}
	if _, leaked := rechecked.Parameters["mutated"]; leaked {
		t.Fatal("mutating returned ToolInfo.Parameters corrupted manager state")
	}
}

func TestServerSummaries_CompactAndSorted(t *testing.T) {
	configs := map[string]ServerConfig{
		"github": {
			Name:        "github",
			Enabled:     true,
			Eager:       false,
			Description: "GitHub repositories, issues, and pull requests\nwith extra whitespace",
		},
		"offline": {
			Name:    "offline",
			Enabled: false,
			Eager:   true,
		},
		"alpha": {
			Name:    "alpha",
			Enabled: true,
		},
	}
	alphaTools := make([]ToolInfo, 0, 50)
	for i := 0; i < 50; i++ {
		alphaTools = append(alphaTools, ToolInfo{Name: fmt.Sprintf("tool_%02d", i)})
	}
	mgr := seedManagerWithMockTools(configs, map[string][]ToolInfo{
		"alpha":  alphaTools,
		"github": {{Name: "create_issue"}, {Name: "list_prs"}},
	})

	summaries := mgr.ServerSummaries()
	if len(summaries) != 3 {
		t.Fatalf("expected 3 summaries, got %d", len(summaries))
	}
	if summaries[0].Name != "alpha" || summaries[0].ToolCount != 50 || !summaries[0].Connected || summaries[0].Eager {
		t.Fatalf("unexpected alpha summary: %+v", summaries[0])
	}
	if !strings.Contains(summaries[0].Summary, "tool_00") || !strings.Contains(summaries[0].Summary, "+46 more") {
		t.Fatalf("expected compact sample summary for alpha, got %q", summaries[0].Summary)
	}
	if summaries[1].Name != "github" || summaries[1].ToolCount != 2 || !summaries[1].Connected {
		t.Fatalf("unexpected github summary: %+v", summaries[1])
	}
	if strings.Contains(summaries[1].Summary, "\n") {
		t.Fatalf("expected single-line normalized summary, got %q", summaries[1].Summary)
	}
	if summaries[2].Name != "offline" || summaries[2].ToolCount != 0 || summaries[2].Connected || !summaries[2].Eager {
		t.Fatalf("unexpected offline summary: %+v", summaries[2])
	}
}

func TestSearchTools_RankingFilterAndLimits(t *testing.T) {
	configs := map[string]ServerConfig{
		"github": {Name: "github", Enabled: true},
		"slack":  {Name: "slack", Enabled: true},
		"bulk":   {Name: "bulk", Enabled: true},
	}
	bulkTools := make([]ToolInfo, 0, 40)
	for i := 0; i < 40; i++ {
		bulkTools = append(bulkTools, ToolInfo{
			Name:        fmt.Sprintf("item_%02d", i),
			Description: "bulk utility operation",
		})
	}
	mgr := seedManagerWithMockTools(configs, map[string][]ToolInfo{
		"github": {
			{
				Name:        "create_issue",
				Description: "Open a new repository issue",
				Parameters: map[string]any{
					"type":       "object",
					"properties": map[string]any{"title": map[string]any{"type": "string"}},
				},
			},
			{
				Name:        "list_repos",
				Description: "List repositories and issue counts",
			},
		},
		"slack": {
			{
				Name:        "post_message",
				Description: "Notify a channel when an issue is created",
			},
		},
		"bulk": bulkTools,
	})

	// Exact + multi-token ranking.
	res := mgr.SearchTools("github create issue", "", 5)
	if len(res) == 0 {
		t.Fatal("expected search results")
	}
	if res[0].PrefixedName != "mcp_github_create_issue" {
		t.Fatalf("expected mcp_github_create_issue first, got %s (all: %+v)", res[0].PrefixedName, res)
	}
	if res[0].InputSchema["properties"] == nil {
		t.Fatalf("expected full InputSchema in search result, got %+v", res[0].InputSchema)
	}

	// Server filter (case-insensitive).
	filtered := mgr.SearchTools("issue", "SLACK", 10)
	if len(filtered) != 1 || filtered[0].PrefixedName != "mcp_slack_post_message" {
		t.Fatalf("unexpected filtered results: %+v", filtered)
	}

	// Default limit (12) when limit <= 0.
	defLimited := mgr.SearchTools("", "bulk", 0)
	if len(defLimited) != DefaultSearchLimit {
		t.Fatalf("expected default limit %d, got %d", DefaultSearchLimit, len(defLimited))
	}

	// Max limit (25) cap when limit > MaxSearchLimit.
	maxLimited := mgr.SearchTools("", "bulk", 999)
	if len(maxLimited) != MaxSearchLimit {
		t.Fatalf("expected max limit %d, got %d", MaxSearchLimit, len(maxLimited))
	}
	// Deterministic order on ties.
	if maxLimited[0].Name != "item_00" || maxLimited[24].Name != "item_24" {
		t.Fatalf("unexpected tie-break order: first=%s last=%s", maxLimited[0].Name, maxLimited[24].Name)
	}
}

func TestFindTool(t *testing.T) {
	mgr := seedManagerWithMockTools(
		map[string]ServerConfig{"Docs": {Name: "Docs", Enabled: true}},
		map[string][]ToolInfo{"Docs": {{Name: "SearchPage"}}},
	)

	if _, ok := mgr.FindTool("Docs", "SearchPage"); !ok {
		t.Fatal("exact lookup failed")
	}
	if _, ok := mgr.FindTool("", "mcp_Docs_SearchPage"); !ok {
		t.Fatal("prefixed lookup failed")
	}
	if _, ok := mgr.FindTool("docs", "searchpage"); !ok {
		t.Fatal("case-insensitive lookup failed")
	}
	if _, ok := mgr.FindTool("Docs", "missing"); ok {
		t.Fatal("expected missing tool to return false")
	}
}

func TestCallToolContext_CancellationHTTP(t *testing.T) {
	started := make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req RPCRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "initialize":
			_ = json.NewEncoder(w).Encode(RPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result:  json.RawMessage(`{"capabilities":{},"serverInfo":{"name":"slow","version":"1.0"}}`),
			})
		case "tools/list":
			_ = json.NewEncoder(w).Encode(RPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result:  json.RawMessage(`{"tools":[{"name":"hang","description":"sleeps","inputSchema":{"type":"object"}}]}`),
			})
		case "tools/call":
			close(started)
			<-r.Context().Done()
		}
	}))
	defer ts.Close()

	mgr := NewManagerWithConfig(map[string]ServerConfig{
		"slow": {Name: "slow", URL: ts.URL, Enabled: true},
	}, "")
	defer mgr.DisconnectAll()

	if err := mgr.Connect("slow"); err != nil {
		t.Fatalf("Connect failed: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		_, err := mgr.CallToolContext(ctx, "slow", "hang", json.RawMessage(`{}`))
		errCh <- err
	}()

	<-started
	cancelAt := time.Now()
	cancel()

	select {
	case err := <-errCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
		if elapsed := time.Since(cancelAt); elapsed > 2*time.Second {
			t.Fatalf("cancellation took too long: %s", elapsed)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("CallToolContext ignored context cancellation")
	}

	// Invalid JSON arguments return a clear error.
	if _, err := mgr.CallToolContext(context.Background(), "slow", "hang", json.RawMessage(`{bad`)); err == nil {
		t.Fatal("expected error for invalid JSON args")
	}
}

func TestHTTPTransport_BoundedBodyAndEscapedErrorJSON(t *testing.T) {
	t.Run("oversized body rejected", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":"` + strings.Repeat("A", 4096) + `"}`))
		}))
		defer ts.Close()

		tr := NewHTTPTransport(ts.URL, nil)
		tr.maxBytes = 512
		if err := tr.Start(); err != nil {
			t.Fatal(err)
		}
		defer tr.Close()

		_, err := tr.Send(context.Background(), `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
		if !errors.Is(err, errResponseTooLarge) {
			t.Fatalf("expected errResponseTooLarge, got %v", err)
		}
	})

	t.Run("http 500 body JSON-escaped", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "boom \"quoted\"\nsecond line", http.StatusInternalServerError)
		}))
		defer ts.Close()

		tr := NewHTTPTransport(ts.URL, nil)
		if err := tr.Start(); err != nil {
			t.Fatal(err)
		}
		defer tr.Close()

		raw, err := tr.Send(context.Background(), `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		var resp RPCResponse
		if err := json.Unmarshal([]byte(raw), &resp); err != nil {
			t.Fatalf("expected valid escaped JSON-RPC error, got %q: %v", raw, err)
		}
		if resp.Error == nil || !strings.Contains(resp.Error.Message, `boom "quoted"`) {
			t.Fatalf("unexpected error message: %+v", resp.Error)
		}
	})
}

func TestReadLineBounded_AndCappedBuffer_AndTruncateUTF8(t *testing.T) {
	// readLineBounded rejects oversized line and drains remainder so next line reads cleanly.
	r := bufio.NewReaderSize(strings.NewReader(strings.Repeat("x", 300)+"\n{\"ok\":true}\n"), 64)
	if _, err := readLineBounded(r, 128); !errors.Is(err, errResponseTooLarge) {
		t.Fatalf("expected errResponseTooLarge, got %v", err)
	}
	next, err := readLineBounded(r, 128)
	if err != nil || strings.TrimSpace(next) != `{"ok":true}` {
		t.Fatalf("expected recovery to next line, got %q, err=%v", next, err)
	}

	// truncateUTF8 never splits multi-byte runes.
	sample := "čšž🚀hello"
	for max := 0; max <= len(sample)+2; max++ {
		cut := truncateUTF8(sample, max)
		if len(cut) > max {
			t.Fatalf("truncateUTF8(%d) exceeded bound: len=%d", max, len(cut))
		}
		if !utf8.ValidString(cut) {
			t.Fatalf("truncateUTF8(%d) produced invalid UTF-8: %q", max, cut)
		}
	}

	// cappedBuffer keeps bounded tail and is race-safe under concurrent Write/String.
	cb := newCappedBuffer(64)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				_, _ = cb.Write([]byte(fmt.Sprintf("goroutine-%d-msg-%d-čšž\n", id, j)))
				_ = cb.String()
			}
		}(i)
	}
	wg.Wait()
	out := cb.String()
	if len(out) > 64 {
		t.Fatalf("cappedBuffer exceeded max bytes: %d", len(out))
	}
	if !utf8.ValidString(out) {
		t.Fatalf("cappedBuffer returned invalid UTF-8 after tail eviction: %q", out)
	}
}

func TestInterceptAndSavePayloads_OversizedTextAndBase64Cap(t *testing.T) {
	tmpDir := t.TempDir()
	// Multi-byte UTF-8 text exceeding MaxTextPayloadBytes.
	chunk := "Slovenščina čšž — log line 1234567890\n"
	repeats := (MaxTextPayloadBytes / len(chunk)) + 20
	bigText := strings.Repeat(chunk, repeats)

	out := InterceptAndSavePayloads(tmpDir, bigText)
	if len(out) >= len(bigText) {
		t.Fatalf("expected oversized text to be offloaded, got len=%d (orig=%d)", len(out), len(bigText))
	}
	if !utf8.ValidString(out) {
		t.Fatal("offloaded preview contains invalid UTF-8")
	}
	if !strings.Contains(out, "downloads/mcp_output_") {
		t.Fatalf("expected saved file reference, got %q", out[max(0, len(out)-200):])
	}

	// Verify saved file exists and matches original bytes.
	entries, err := os.ReadDir(filepath.Join(tmpDir, "downloads"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected 1 saved file in downloads, err=%v count=%d", err, len(entries))
	}
	saved, err := os.ReadFile(filepath.Join(tmpDir, "downloads", entries[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	if string(saved) != bigText {
		t.Fatalf("saved text mismatch: got len=%d want len=%d", len(saved), len(bigText))
	}

	// Oversized base64 string rejected safely without decoding into RAM.
	fakeHugeLen := (MaxDecodedPayloadBytes*4)/3 + 4096
	if _, ok := tryDecodeBase64(strings.Repeat("A", fakeHugeLen)); ok {
		t.Fatal("expected tryDecodeBase64 to reject payload exceeding MaxDecodedPayloadBytes")
	}
}

func TestConfig_EagerDefaultAtomicAndFailClosed(t *testing.T) {
	tmpDir := t.TempDir()
	cfgPath := filepath.Join(tmpDir, "mcp.json")

	// Default eager=false when omitted; eager=true preserved when set.
	if err := SaveMCPServerToPath(cfgPath, ServerConfig{Name: "lazy", Command: "node", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := SaveMCPServerToPath(cfgPath, ServerConfig{Name: "eager", Command: "node", Enabled: true, Eager: true}); err != nil {
		t.Fatal(err)
	}

	loaded, err := LoadMCPConfigFromPath(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if loaded["lazy"].Eager {
		t.Fatal("expected lazy server Eager to default to false")
	}
	if !loaded["eager"].Eager {
		t.Fatal("expected eager server Eager to be true")
	}

	// No stray temp files left behind by atomicWriteFile.
	entries, err := os.ReadDir(tmpDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".mcp-") {
			t.Fatalf("found leftover temp file %s", e.Name())
		}
	}

	// Corrupt config causes SaveMCPServerToPath to fail closed instead of wiping existing data.
	corruptContent := "{not valid json"
	if err := os.WriteFile(cfgPath, []byte(corruptContent), 0600); err != nil {
		t.Fatal(err)
	}
	if err := SaveMCPServerToPath(cfgPath, ServerConfig{Name: "new", Command: "node", Enabled: true}); err == nil {
		t.Fatal("expected SaveMCPServerToPath to fail closed on corrupted config")
	}
	afterBytes, err := os.ReadFile(cfgPath)
	if err != nil || string(afterBytes) != corruptContent {
		t.Fatalf("corrupted config file was overwritten: %q", string(afterBytes))
	}

	// YAML eager: true support.
	yamlPath := filepath.Join(tmpDir, "mcp.yaml")
	yamlData := "mcpServers:\n  fast:\n    command: node\n    enabled: true\n    eager: true\n  slow:\n    command: node\n    enabled: true\n"
	if err := os.WriteFile(yamlPath, []byte(yamlData), 0600); err != nil {
		t.Fatal(err)
	}
	yLoaded, err := LoadMCPConfigFromPath(yamlPath)
	if err != nil {
		t.Fatal(err)
	}
	if !yLoaded["fast"].Eager || yLoaded["slow"].Eager {
		t.Fatalf("unexpected YAML eager values: fast=%v slow=%v", yLoaded["fast"].Eager, yLoaded["slow"].Eager)
	}
}

func TestIsPathWithinRoot_RejectsPrefixAndTraversal(t *testing.T) {
	base := t.TempDir()
	ws := filepath.Join(base, "app")
	sibling := filepath.Join(base, "app-secret", "key.txt")
	inside := filepath.Join(ws, "index.html")
	traversal := filepath.Clean(filepath.Join(ws, "..", "outside.txt"))

	if !isPathWithinRoot(ws, inside) {
		t.Fatal("expected inside path to be allowed")
	}
	if isPathWithinRoot(ws, sibling) {
		t.Fatal("sibling prefix path must be rejected")
	}
	if isPathWithinRoot(ws, traversal) {
		t.Fatal("parent traversal path must be rejected")
	}
}

func TestStdioTransport_CancelAndNoiseAndStderrRace(t *testing.T) {
	tr := NewStdioTransport(os.Args[0], []string{"-test.run=TestHelperMCPStdio"}, "", map[string]string{
		"UNJESS_MCP_HELPER": "1",
	})
	if err := tr.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer tr.Close()

	// Normal request skips stderr/stdout noise and unsolicited notification.
	resp, err := tr.Send(context.Background(), `{"jsonrpc":"2.0","id":1,"method":"ping"}`)
	if err != nil {
		t.Fatalf("Send ping failed: %v", err)
	}
	if !strings.Contains(resp, `"id":1`) {
		t.Fatalf("unexpected ping response: %q", resp)
	}

	// Cancel a slow request promptly.
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = tr.Send(ctx, `{"jsonrpc":"2.0","id":2,"method":"sleep"}`)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded, got %v", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("stdio cancel took too long: %s", elapsed)
	}

	// Concurrent stderr read must not race.
	_ = tr.GetStderr()
}

// TestHelperMCPStdio acts as a minimal fake MCP stdio subprocess when UNJESS_MCP_HELPER=1.
func TestHelperMCPStdio(t *testing.T) {
	if os.Getenv("UNJESS_MCP_HELPER") != "1" {
		return
	}
	dec := bufio.NewScanner(os.Stdin)
	for dec.Scan() {
		line := dec.Text()
		var req struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			continue
		}
		_, _ = fmt.Fprintln(os.Stderr, "diagnostic log from helper")
		switch req.Method {
		case "ping":
			_, _ = fmt.Fprintln(os.Stdout, "non-json startup banner")
			_, _ = fmt.Fprintln(os.Stdout, `{"jsonrpc":"2.0","method":"notifications/log","params":{}}`)
			_, _ = io.WriteString(os.Stdout, fmt.Sprintf(`{"jsonrpc":"2.0","id":%v,"result":{"ok":true}}`+"\n", req.ID))
		case "sleep":
			time.Sleep(10 * time.Second)
		}
	}
	os.Exit(0)
}
