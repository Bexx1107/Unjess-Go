package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"unjess-daemon/internal/config"
	"unjess-daemon/internal/tools"
)

func TestCommandSpecsCompletenessAndUniqueness(t *testing.T) {
	specs := CommandSpecs()
	if len(specs) == 0 {
		t.Fatal("commandSpecs must not be empty")
	}

	required := []string{
		"help", "status", "new", "conversations", "switch", "clear", "delete",
		"compact", "undo", "revert", "exit", "model", "models", "effort", "mode",
		"goal", "plan", "caveman", "ponytail", "sandbox", "workspace", "files",
		"git", "exec", "gui", "workflows", "workflow", "schedule", "agents",
		"agent", "subagents", "spawn", "subagent", "mcp", "skill", "memory",
		"security", "watchdog", "tools", "web", "browser", "budget", "usage",
		"context", "trace", "settings", "set", "update", "rollback", "attach", "image",
	}

	seen := make(map[string]string)
	for _, spec := range specs {
		if spec.Name == "" {
			t.Fatal("found CommandSpec with empty Name")
		}
		if spec.Usage == "" {
			t.Errorf("spec %q missing Usage", spec.Name)
		}
		if spec.Description == "" {
			t.Errorf("spec %q missing Description", spec.Name)
		}
		if spec.Category == "" {
			t.Errorf("spec %q missing Category", spec.Name)
		}
		if spec.Handler == nil {
			t.Errorf("spec %q missing Handler", spec.Name)
		}
		if prev, dup := seen[spec.Name]; dup {
			t.Errorf("duplicate command name %q (prev: %s)", spec.Name, prev)
		}
		seen[spec.Name] = spec.Name
		for _, alias := range spec.Aliases {
			if prev, dup := seen[alias]; dup {
				t.Errorf("duplicate alias %q on %q (prev: %s)", alias, spec.Name, prev)
			}
			seen[alias] = spec.Name
		}
	}

	for _, name := range required {
		if _, ok := LookupCommandSpec(name); !ok {
			t.Errorf("required command /%s missing from commandSpecs", name)
		}
	}

	// Verify aliases
	for _, pair := range [][2]string{
		{"price", "budget"},
		{"skills", "skill"},
		{"duel", "security"},
		{"ws", "workspace"},
		{"q", "exit"},
		{"?", "help"},
	} {
		spec, ok := LookupCommandSpec(pair[0])
		if !ok || spec.Name != pair[1] {
			t.Errorf("expected alias /%s -> /%s, got ok=%v spec=%v", pair[0], pair[1], ok, spec)
		}
	}

	// Verify fuzzy slash command suggestion
	sugs := SuggestSlashCommands("modle", 3)
	if len(sugs) == 0 || sugs[0] != "/model" {
		t.Errorf("expected /model as top suggestion for 'modle', got %v", sugs)
	}
}

func TestGUIParitySlashDispatch(t *testing.T) {
	sess := &CommandSession{
		Settings: config.NewDefaultSettings(),
		Model:    "gpt-6.3-astra",
	}
	ctx := context.Background()

	handled, exit, prompt := DispatchSlashCommand(ctx, sess, "/goal Ship feature X")
	if !handled || exit || !strings.Contains(prompt, "[MODE: AUTONOMOUS GOAL]") || !strings.Contains(prompt, "Ship feature X") {
		t.Errorf("unexpected /goal result: handled=%v exit=%v prompt=%q", handled, exit, prompt)
	}

	handled, exit, prompt = DispatchSlashCommand(ctx, sess, "/plan Refactor auth")
	if !handled || exit || !strings.Contains(prompt, "[MODE: PLAN ONLY]") || !strings.Contains(prompt, "Refactor auth") {
		t.Errorf("unexpected /plan result: handled=%v exit=%v prompt=%q", handled, exit, prompt)
	}

	handled, exit, prompt = DispatchSlashCommand(ctx, sess, "/web go 1.26 release notes")
	if !handled || exit || !strings.Contains(prompt, "[WEB RESEARCH]") || !strings.Contains(prompt, "go 1.26 release notes") {
		t.Errorf("unexpected /web result: handled=%v exit=%v prompt=%q", handled, exit, prompt)
	}

	handled, exit, prompt = DispatchSlashCommand(ctx, sess, "/skill reverse-engineer-anything")
	if !handled || exit || prompt != "Activate and execute skill: reverse-engineer-anything" {
		t.Errorf("unexpected /skill result: handled=%v exit=%v prompt=%q", handled, exit, prompt)
	}

	handled, exit, _ = DispatchSlashCommand(ctx, sess, "/budget")
	if !handled || exit {
		t.Errorf("expected /budget to be handled cleanly")
	}

	handled, exit, _ = DispatchSlashCommand(ctx, sess, "/price")
	if !handled || exit {
		t.Errorf("expected /price to be handled cleanly")
	}
}

func TestNewCommandSessionDefaultsMatchConfig(t *testing.T) {
	def := config.NewDefaultSettings()
	sess := NewCommandSession(nil, &config.Settings{}, t.TempDir())
	if sess.Model != def.Model {
		t.Errorf("expected default model %q, got %q", def.Model, sess.Model)
	}
	if sess.ReasoningEffort != def.ReasoningEffort {
		t.Errorf("expected default effort %q, got %q", def.ReasoningEffort, sess.ReasoningEffort)
	}
}

func TestSlashPopupAndTabCycling(t *testing.T) {
	sess := &CommandSession{
		Settings: config.NewDefaultSettings(),
		Model:    "gpt-6.3-astra",
	}
	sess.Catalog = NewModelCatalog(nil)
	sess.Catalog.SetEntries([]ModelEntry{
		{ID: "gpt-6.3-astra", Name: "GPT-6.3 Astra", Provider: "OpenAI", ProviderID: "openai", ContextWindow: 1000000, HasTools: true, HasThinking: true},
		{ID: "claude-sonnet-5-5", Name: "Claude Sonnet 5.5", Provider: "Anthropic", ProviderID: "anthropic", ContextWindow: 1000000},
	}, sess.Settings)

	le := NewLineEditor(func(line string) []CompletionItem {
		return CompleteInput(sess, line)
	})
	le.writeFn = func(string) {}
	le.useANSI = false
	le.Reset("> ", false)

	// Typing "/" immediately opens the command popup
	le.HandleKey(KeyEvent{Kind: KeyRune, Rune: '/'})
	if !le.PopupOpen() {
		t.Fatal("expected instant popup when typing '/'")
	}
	if len(le.PopupItems()) < 10 {
		t.Fatalf("expected full command list, got %d items", len(le.PopupItems()))
	}

	// Narrow to "/mod" -> should match /model and /models (and /mode)
	for _, r := range "mod" {
		le.HandleKey(KeyEvent{Kind: KeyRune, Rune: r})
	}
	items := le.PopupItems()
	if len(items) < 2 {
		t.Fatalf("expected multiple matches for '/mod', got %v", items)
	}

	// Tab cycles forward while keeping completionBase intact
	le.HandleKey(KeyEvent{Kind: KeyTab})
	first := le.Buffer()
	le.HandleKey(KeyEvent{Kind: KeyTab})
	second := le.Buffer()
	if first == second {
		t.Errorf("expected Tab to cycle to next item, got %q twice", first)
	}

	// Shift+Tab cycles backward cleanly to first item
	le.HandleKey(KeyEvent{Kind: KeyShiftTab})
	back := le.Buffer()
	if back != first {
		t.Errorf("expected Shift+Tab to return to %q, got %q", first, back)
	}

	// Esc dismisses popup without clearing input
	le.HandleKey(KeyEvent{Kind: KeyEscape})
	if le.PopupOpen() {
		t.Error("expected Esc to close popup")
	}
	if le.Buffer() == "" {
		t.Error("expected Esc not to clear input buffer")
	}

	// Typing "/model " immediately opens live model completions
	le.Reset("> ", false)
	for _, r := range "/model " {
		le.HandleKey(KeyEvent{Kind: KeyRune, Rune: r})
	}
	if !le.PopupOpen() {
		t.Fatal("expected popup to open on '/model '")
	}
	modelItems := le.PopupItems()
	if len(modelItems) != 2 {
		t.Fatalf("expected 2 model completions, got %d: %+v", len(modelItems), modelItems)
	}
	if !strings.Contains(modelItems[0].Desc, "1M") {
		t.Errorf("expected context window hint '1M' in desc, got %q", modelItems[0].Desc)
	}

	// Enter inside "/model " accepts highlighted model and submits
	res, done := le.HandleKey(KeyEvent{Kind: KeyEnter})
	if !done || res.Action != ActionSubmit || !strings.HasPrefix(res.Line, "/model ") {
		t.Errorf("expected Enter to submit accepted model, got done=%v res=%+v", done, res)
	}
}

func TestModelCompletionsStarredAndDuplicateDisambiguation(t *testing.T) {
	settings := config.NewDefaultSettings()
	settings.Provider = "openai"
	settings.StarredModels = []string{"anthropic::claude-sonnet-5-5", "llama3:8b"}
	sess := &CommandSession{
		Settings: settings,
		Model:    "gpt-6.3-astra",
	}
	catalog := []ModelEntry{
		{ID: "qwen2.5-coder:7b", Name: "Qwen Coder", Provider: "Ollama", ProviderID: "ollama", ContextWindow: 32768},
		{ID: "gpt-6.3-astra", Name: "GPT-6.3 Astra", Provider: "OpenAI", ProviderID: "openai", ContextWindow: 1000000},
		{ID: "claude-sonnet-5-5", Name: "Claude Sonnet 5.5", Provider: "Anthropic", ProviderID: "anthropic", ContextWindow: 1000000, Starred: true},
		{ID: "llama3:8b", Name: "Llama 3 8B", Provider: "Ollama", ProviderID: "ollama", ContextWindow: 8192, Starred: true},
		{ID: "llama3:8b", Name: "Llama 3 8B Cloud", Provider: "Ollama API", ProviderID: "ollama-api", ContextWindow: 8192, Starred: true},
	}

	items := BuildModelCompletions(catalog, sess, "")
	if len(items) != 5 {
		t.Fatalf("expected 5 items, got %d", len(items))
	}
	if !strings.HasPrefix(items[0].Group, "★") || !strings.Contains(items[0].Label, "claude-sonnet-5-5") {
		t.Errorf("expected starred claude-sonnet-5-5 first, got %+v", items[0])
	}
	// Duplicate IDs must emit provider_id::id
	foundQualified := false
	for _, it := range items {
		if it.InsertText == "/model ollama-api::llama3:8b" {
			foundQualified = true
		}
	}
	if !foundQualified {
		t.Errorf("expected provider_id::id disambiguation for duplicate model IDs, got %+v", items)
	}
	// Active model should appear in Active & Provider group with ACTIVE badge
	foundActive := false
	for _, it := range items {
		if strings.Contains(it.Label, "gpt-6.3-astra") && strings.Contains(it.Desc, "ACTIVE") {
			foundActive = true
		}
	}
	if !foundActive {
		t.Errorf("expected ACTIVE badge on gpt-6.3-astra, got %+v", items)
	}
}

func TestModelValidationFuzzyForceAndProviderUpdate(t *testing.T) {
	tmpDir := t.TempDir()
	origDir := config.DefaultConfigDir
	origPath := config.DefaultConfigPath
	origKeys := config.DefaultKeysPath
	config.DefaultConfigDir = tmpDir
	config.DefaultConfigPath = filepath.Join(tmpDir, "config.yaml")
	config.DefaultKeysPath = filepath.Join(tmpDir, "keys.yaml")
	defer func() {
		config.DefaultConfigDir = origDir
		config.DefaultConfigPath = origPath
		config.DefaultKeysPath = origKeys
	}()

	settings := config.NewDefaultSettings()
	settings.Provider = "ollama-api"
	settings.Model = "deepseek-v4-pro:cloud"
	_ = config.SaveConfig(settings)

	sess := NewCommandSession(nil, settings, tmpDir)
	sess.Catalog.SetEntries([]ModelEntry{
		{ID: "gpt-6.3-astra", Name: "GPT-6.3 Astra", Provider: "OpenAI", ProviderID: "openai", ContextWindow: 1000000},
		{ID: "claude-sonnet-5-5", Name: "Claude Sonnet 5.5", Provider: "Anthropic", ProviderID: "anthropic", ContextWindow: 1000000},
		{ID: "gemini-4-carbon", Name: "Gemini 4 Carbon", Provider: "Google", ProviderID: "google", ContextWindow: 1000000},
		{ID: "deepseek-v4-pro:cloud", Name: "DeepSeek V4 Pro", Provider: "Ollama API", ProviderID: "ollama-api", ContextWindow: 1000000},
	}, settings)

	// 1. Typo must be rejected and NEVER saved to config.yaml
	ok := applyValidatedModelSwitch(sess, "claud-sonnet-5-5", false)
	if ok {
		t.Fatal("expected typo model to be rejected")
	}
	if sess.Model != "deepseek-v4-pro:cloud" {
		t.Errorf("session model mutated on typo: %q", sess.Model)
	}
	reloaded := config.LoadConfig()
	if reloaded.Model != "deepseek-v4-pro:cloud" {
		t.Errorf("config.yaml corrupted with typo: %q", reloaded.Model)
	}

	// Verify fuzzy suggestion accuracy directly
	res := ResolveAndValidateModel(sess.Catalog.Entries(settings), settings.Provider, "gpt-63-astra", false)
	if res.Matched || len(res.Suggestions) == 0 || res.Suggestions[0].Entry.ID != "gpt-6.3-astra" {
		t.Errorf("expected gpt-6.3-astra suggestion for gpt-63-astra, got %+v", res)
	}

	// 2. /set model typo must also be refused
	handleSettings(sess, "set", "model gemni-4-carbon")
	if sess.Model != "deepseek-v4-pro:cloud" {
		t.Errorf("/set model mutated on typo: %q", sess.Model)
	}

	// 3. Valid switch updates BOTH sess.Model AND sess.Settings.Provider (ollama-api -> google)
	ok = applyValidatedModelSwitch(sess, "gemini-4-carbon", false)
	if !ok {
		t.Fatal("expected valid model switch to succeed")
	}
	if sess.Model != "gemini-4-carbon" || sess.Settings.Provider != "google" {
		t.Errorf("expected gemini-4-carbon/google, got %s/%s", sess.Model, sess.Settings.Provider)
	}

	// 4. --force allows unlisted brand-new model
	arg, force := ParseModelCommandArgs("--force my-custom-v9")
	if !force || arg != "my-custom-v9" {
		t.Fatalf("unexpected ParseModelCommandArgs: arg=%q force=%v", arg, force)
	}
	ok = applyValidatedModelSwitch(sess, arg, force)
	if !ok || sess.Model != "my-custom-v9" {
		t.Errorf("expected --force to accept unlisted model, ok=%v model=%q", ok, sess.Model)
	}

	// 5. Empty offline catalog degrades gracefully
	offline := ResolveAndValidateModel(nil, "llamacpp", "local-gguf-v1", false)
	if !offline.Matched || !offline.OfflinePass || offline.ProviderID != "llamacpp" {
		t.Errorf("expected offline empty-catalog pass-through, got %+v", offline)
	}

	// 6. Star/unstar syncs with settings.StarredModels
	handleModels(sess, "star gpt-6.3-astra")
	if !isEntryStarred(ModelEntry{ID: "gpt-6.3-astra", ProviderID: "openai"}, sess.Settings.StarredModels) {
		t.Error("expected gpt-6.3-astra to be starred")
	}
	handleModels(sess, "unstar gpt-6.3-astra")
	if isEntryStarred(ModelEntry{ID: "gpt-6.3-astra", ProviderID: "openai"}, sess.Settings.StarredModels) {
		t.Error("expected gpt-6.3-astra to be unstarred")
	}
}

func TestUTF8SlovenianTruncationAndEditing(t *testing.T) {
	slovenian := "Preverjanje šumnikov: čšžČŠŽ — deluje brez napak in brez pokvarjenih bajtov!"
	trunc := TruncateRunes(slovenian, 28)
	if !utf8.ValidString(trunc) {
		t.Fatalf("TruncateRunes produced invalid UTF-8: %q", trunc)
	}
	if utf8.RuneCountInString(trunc) != 28 {
		t.Errorf("expected 28 runes, got %d (%q)", utf8.RuneCountInString(trunc), trunc)
	}

	tail := TruncateTailRunes(`/home/uporabnik/projekti/čudovit-projekt/šola/žaba`, 22)
	if !utf8.ValidString(tail) || !strings.HasPrefix(tail, "...") {
		t.Errorf("unexpected TruncateTailRunes output: %q", tail)
	}

	// Renderer helpers must keep Slovenian UTF-8 valid
	tcOut := RenderToolCall(tools.ToolCallRecord{
		Name:      "run_command",
		Arguments: map[string]any{"command": strings.Repeat("čšž", 30)},
		Status:    "error",
		Result:    strings.Repeat("Napaka šumnik ž č š ", 15),
	})
	if !utf8.ValidString(tcOut) {
		t.Errorf("RenderToolCall produced invalid UTF-8: %q", tcOut)
	}

	subOut := RenderSubagentSummary(map[string]any{
		"id":     "sub-1",
		"role":   "Analitik čšž",
		"status": "completed",
		"result": strings.Repeat("Rezultat šumniki čšž ", 10),
	})
	if !utf8.ValidString(subOut) {
		t.Errorf("RenderSubagentSummary produced invalid UTF-8: %q", subOut)
	}

	// LineEditor rune-safe editing
	le := NewLineEditor(nil)
	le.useANSI = false
	le.Reset("> ", false)
	for _, r := range "čšž" {
		le.HandleKey(KeyEvent{Kind: KeyRune, Rune: r})
	}
	le.HandleKey(KeyEvent{Kind: KeyLeft})
	le.HandleKey(KeyEvent{Kind: KeyRune, Rune: 'Š'})
	if got := le.Buffer(); got != "čšŠž" {
		t.Errorf("expected 'čšŠž', got %q", got)
	}
	le.HandleKey(KeyEvent{Kind: KeyBackspace})
	if got := le.Buffer(); got != "čšž" {
		t.Errorf("expected 'čšž' after backspace, got %q", got)
	}
	le.HandleKey(KeyEvent{Kind: KeyCtrlA})
	le.HandleKey(KeyEvent{Kind: KeyDelete})
	if got := le.Buffer(); got != "šž" {
		t.Errorf("expected 'šž' after Ctrl+A/Delete, got %q", got)
	}
	le.HandleKey(KeyEvent{Kind: KeyCtrlE})
	le.HandleKey(KeyEvent{Kind: KeyRune, Rune: ' '})
	le.HandleKey(KeyEvent{Kind: KeyRune, Rune: 'Č'})
	le.HandleKey(KeyEvent{Kind: KeyCtrlW})
	if got := le.Buffer(); got != "šž " {
		t.Errorf("expected 'šž ' after Ctrl+W, got %q", got)
	}
}

func TestBracketedPasteAndImmediateCtrlO(t *testing.T) {
	stream := "\x1b[200~prva vrstica čšž\r\ndruga vrstica\ntretja\x1b[201~"
	events := DecodeByteStream(stream)
	if len(events) != 1 || events[0].Kind != KeyPaste {
		t.Fatalf("expected single KeyPaste event, got %+v", events)
	}

	le := NewLineEditor(nil)
	le.useANSI = false
	le.Reset("> ", false)
	res, done := le.HandleKey(events[0])
	if done {
		t.Fatalf("multiline bracketed paste must not submit early! res=%+v", res)
	}
	want := "prva vrstica čšž\ndruga vrstica\ntretja"
	if got := le.Buffer(); got != want {
		t.Errorf("expected pasted buffer %q, got %q", want, got)
	}

	// Shift+Tab & arrows decode properly
	nav := DecodeByteStream("\x1b[Z\x1b[A\x1b[B\x1b[C\x1b[D\x1b[H\x1b[F\x1b[3~")
	wantKinds := []KeyKind{KeyShiftTab, KeyUp, KeyDown, KeyRight, KeyLeft, KeyHome, KeyEnd, KeyDelete}
	if len(nav) != len(wantKinds) {
		t.Fatalf("expected %d nav events, got %d (%+v)", len(wantKinds), len(nav), nav)
	}
	for i, wk := range wantKinds {
		if nav[i].Kind != wk {
			t.Errorf("nav[%d]: want %v, got %v", i, wk, nav[i].Kind)
		}
	}

	// Ctrl+O returns immediately without waiting for Enter
	ctrlO := DecodeByteStream("\x0f")
	if len(ctrlO) != 1 || ctrlO[0].Kind != KeyCtrlO {
		t.Fatalf("expected KeyCtrlO, got %+v", ctrlO)
	}
	res, done = le.HandleKey(ctrlO[0])
	if !done || res.Action != ActionToggleTrace {
		t.Errorf("expected immediate ActionToggleTrace, got done=%v res=%+v", done, res)
	}
}

func TestNonTTYFallback(t *testing.T) {
	r := bufio.NewReader(strings.NewReader("Pozdrav čšž\n\x0f\n"))
	res, err := readLineFallback("", r)
	if err != nil || res.Action != ActionSubmit || res.Line != "Pozdrav čšž" {
		t.Fatalf("unexpected first fallback read: res=%+v err=%v", res, err)
	}
	res, err = readLineFallback("", r)
	if err != nil || res.Action != ActionToggleTrace {
		t.Fatalf("unexpected Ctrl+O fallback read: res=%+v err=%v", res, err)
	}
	res, err = readLineFallback("", r)
	if err != io.EOF || res.Action != ActionEOF {
		t.Fatalf("expected EOF on drained pipe, got res=%+v err=%v", res, err)
	}
}

func TestFormatInstalledSkillsResponse(t *testing.T) {
	cases := []struct {
		name string
		res  map[string]any
		want string
	}{
		{
			name: "installed []string",
			res: map[string]any{
				"status":    "ok",
				"installed": []string{"apple-design", "security-audit"},
				"skill":     map[string]any{"name": "apple-design"},
			},
			want: "apple-design, security-audit",
		},
		{
			name: "installed []any",
			res:  map[string]any{"installed": []any{"my-skill"}},
			want: "my-skill",
		},
		{
			name: "primary skill map only",
			res:  map[string]any{"skill": map[string]any{"name": "reverse-eng"}},
			want: "reverse-eng",
		},
		{
			name: "skills slice only",
			res:  map[string]any{"skills": []map[string]any{{"name": "s1"}, {"name": "s2"}}},
			want: "s1, s2",
		},
		{
			name: "legacy name key",
			res:  map[string]any{"name": "legacy-skill"},
			want: "legacy-skill",
		},
		{
			name: "empty never returns <nil>",
			res:  map[string]any{},
			want: "installed",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := formatInstalledSkillsResponse(tc.res)
			if got != tc.want || strings.Contains(got, "<nil>") {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRollbackDaemonEndpointsAndGracefulFallback(t *testing.T) {
	var gotBody map[string]any
	var gotMethod, gotPath string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		switch r.URL.Path {
		case "/api/harness/updates/releases":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"releases": []map[string]any{
					{"version": "3.3.13", "published_at": "2026-12-18T00:00:00Z", "is_current": true, "compatible": true},
					{"version": "3.3.12", "published_at": "2026-12-16T00:00:00Z", "has_local_backup": true, "compatible": true},
				},
			})
		case "/api/harness/updates/rollback":
			_ = json.NewDecoder(r.Body).Decode(&gotBody)
			_ = json.NewEncoder(w).Encode(map[string]any{"message": "Rolling back to v3.3.12"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	origEnv := os.Getenv("UNJESS_DAEMON_URL")
	_ = os.Setenv("UNJESS_DAEMON_URL", srv.URL)
	defer func() {
		if origEnv == "" {
			_ = os.Unsetenv("UNJESS_DAEMON_URL")
		} else {
			_ = os.Setenv("UNJESS_DAEMON_URL", origEnv)
		}
	}()

	sess := &CommandSession{Settings: config.NewDefaultSettings()}
	handleUpdateReleases(sess)
	if gotMethod != http.MethodGet || gotPath != "/api/harness/updates/releases" {
		t.Errorf("unexpected releases call: %s %s", gotMethod, gotPath)
	}

	handleRollback(sess, "v3.3.12 --no-pin")
	if gotMethod != http.MethodPost || gotPath != "/api/harness/updates/rollback" {
		t.Errorf("unexpected rollback call: %s %s", gotMethod, gotPath)
	}
	if gotBody["version"] != "3.3.12" || gotBody["source"] != "release" || gotBody["pin"] != false {
		t.Errorf("unexpected rollback payload: %+v", gotBody)
	}

	// Older daemon returning 404 should degrade gracefully without panicking.
	oldSrv := httptest.NewServer(http.NotFoundHandler())
	defer oldSrv.Close()
	_ = os.Setenv("UNJESS_DAEMON_URL", oldSrv.URL)
	handleUpdateReleases(sess)
	handleRollback(sess, "--backup")
}

func TestCLIAutoCompactCommand(t *testing.T) {
	origDir := config.DefaultConfigDir
	origCfg := config.DefaultConfigPath
	tmpDir := t.TempDir()
	config.DefaultConfigDir = tmpDir
	config.DefaultConfigPath = filepath.Join(tmpDir, "config.yaml")
	defer func() {
		config.DefaultConfigDir = origDir
		config.DefaultConfigPath = origCfg
	}()

	cmd, ok := LookupCommandSpec("autocompact")
	if !ok || cmd.ArgCompleter == nil {
		t.Fatalf("expected /autocompact registered with ArgCompleter")
	}

	s := config.NewDefaultSettings()
	s.Provider = "anthropic"
	sess := &CommandSession{
		Settings: s,
		Model:    "claude-opus-5-6",
	}
	handleAutoCompact(sess, "400k")
	if got := sess.Settings.EffectiveAutoCompactOverride("claude-opus-5-6"); got != 400_000 {
		t.Fatalf("expected per-model override 400000, got %d", got)
	}
	handleAutoCompact(sess, "500k --all")
	if sess.Settings.AutoCompactTokens != 500_000 {
		t.Fatalf("expected global AutoCompactTokens=500000, got %d", sess.Settings.AutoCompactTokens)
	}
	handleAutoCompact(sess, "default")
	if _, exists := sess.Settings.AutoCompactOverrides["claude-opus-5-6"]; exists {
		t.Fatalf("expected per-model override cleared on default")
	}
}
