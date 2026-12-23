package cli

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode"
	"unjess-daemon/internal/config"
)

// CompletionItem represents a single entry in the inline slash or argument popup.
type CompletionItem struct {
	Label      string
	InsertText string
	Desc       string
	Group      string
}

// KeyKind identifies normalized keyboard and paste events across platforms.
type KeyKind int

const (
	KeyNone KeyKind = iota
	KeyRune
	KeyEnter
	KeyTab
	KeyShiftTab
	KeyBackspace
	KeyDelete
	KeyLeft
	KeyRight
	KeyCtrlLeft
	KeyCtrlRight
	KeyUp
	KeyDown
	KeyHome
	KeyEnd
	KeyCtrlA
	KeyCtrlE
	KeyCtrlW
	KeyCtrlU
	KeyCtrlK
	KeyCtrlC
	KeyCtrlD
	KeyCtrlO
	KeyCtrlL
	KeyEscape
	KeyPaste
	KeyEOF
	KeyResize
)

// KeyEvent is a decoded terminal input event.
type KeyEvent struct {
	Kind KeyKind
	Rune rune
	Text string // populated for KeyPaste
}

// EditorAction signals immediate control actions returned by ReadLine.
type EditorAction int

const (
	ActionSubmit EditorAction = iota
	ActionInterrupt
	ActionToggleTrace
	ActionEOF
)

// EditorResult is returned from LineEditor.ReadLine.
type EditorResult struct {
	Line   string
	Action EditorAction
}

type rawKeyReader interface {
	ReadRuneTimeout(timeoutMs int) (r rune, ok bool, special KeyEvent, hasSpecial bool, err error)
}

const (
	maxPopupRows   = 8
	maxHistorySize = 200
)

// LineEditor provides a zero-dependency raw-mode UTF-8 line editor with
// history, bracketed paste, Ctrl+O immediate toggle, and live inline autocomplete popups.
type LineEditor struct {
	mu sync.Mutex

	buf              []rune
	cursor           int
	history          []string
	histIdx          int
	savedDraft       []rune
	historyPath      string
	promptText       string
	promptWidth      int
	completeFn       func(line string) []CompletionItem
	popupItems       []CompletionItem
	popupIdx         int
	popupScroll      int
	popupOpen        bool
	popupDismissed   bool
	completionActive bool
	completionBase   string
	prevCursorRow    int
	termCols         int
	termRows         int
	writeFn          func(string)
	useANSI          bool
	multilineMode    bool
}

// NewLineEditor constructs a LineEditor backed by completion callback completeFn.
func NewLineEditor(completeFn func(line string) []CompletionItem) *LineEditor {
	cols, rows := GetTerminalSize()
	le := &LineEditor{
		completeFn:  completeFn,
		histIdx:     -1,
		historyPath: defaultHistoryPath(),
		termCols:    maxInt(cols, 40),
		termRows:    maxInt(rows, 10),
		writeFn:     writeTerminal,
		useANSI:     true,
	}
	le.loadHistory()
	return le
}

func defaultHistoryPath() string {
	dir := config.DefaultConfigDir
	if strings.TrimSpace(dir) == "" {
		if home, err := os.UserHomeDir(); err == nil {
			dir = filepath.Join(home, ".unjess")
		} else {
			return ""
		}
	}
	return filepath.Join(dir, "cli_history")
}

func (le *LineEditor) loadHistory() {
	if le.historyPath == "" {
		return
	}
	data, err := os.ReadFile(le.historyPath)
	if err != nil || len(data) == 0 {
		return
	}
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	for _, l := range lines {
		if l == "" {
			continue
		}
		le.history = append(le.history, l)
	}
	if len(le.history) > maxHistorySize {
		le.history = le.history[len(le.history)-maxHistorySize:]
	}
}

func (le *LineEditor) appendHistory(line string) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.Contains(trimmed, "\n") {
		return
	}
	if len(le.history) > 0 && le.history[len(le.history)-1] == trimmed {
		return
	}
	le.history = append(le.history, trimmed)
	if len(le.history) > maxHistorySize {
		le.history = le.history[len(le.history)-maxHistorySize:]
	}
	if le.historyPath == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(le.historyPath), 0755); err != nil {
		return
	}
	_ = os.WriteFile(le.historyPath, []byte(strings.Join(le.history, "\n")+"\n"), 0600)
}

// Buffer returns the current input buffer contents as a UTF-8 string.
func (le *LineEditor) Buffer() string {
	le.mu.Lock()
	defer le.mu.Unlock()
	return string(le.buf)
}

// Cursor returns the current rune cursor position.
func (le *LineEditor) Cursor() int {
	le.mu.Lock()
	defer le.mu.Unlock()
	return le.cursor
}

// PopupOpen reports whether the inline completion menu is currently visible.
func (le *LineEditor) PopupOpen() bool {
	le.mu.Lock()
	defer le.mu.Unlock()
	return le.popupOpen && len(le.popupItems) > 0
}

// PopupItems returns a snapshot of the currently visible completion items.
func (le *LineEditor) PopupItems() []CompletionItem {
	le.mu.Lock()
	defer le.mu.Unlock()
	out := make([]CompletionItem, len(le.popupItems))
	copy(out, le.popupItems)
	return out
}

// PopupIndex returns the highlighted item index in the popup.
func (le *LineEditor) PopupIndex() int {
	le.mu.Lock()
	defer le.mu.Unlock()
	return le.popupIdx
}

// Reset clears the editing buffer for a new prompt line.
func (le *LineEditor) Reset(promptText string, multiline bool) {
	le.mu.Lock()
	defer le.mu.Unlock()
	le.buf = nil
	le.cursor = 0
	le.histIdx = -1
	le.savedDraft = nil
	le.promptText = promptText
	le.promptWidth = DisplayWidth(promptText)
	le.popupItems = nil
	le.popupIdx = 0
	le.popupScroll = 0
	le.popupOpen = false
	le.popupDismissed = false
	le.completionActive = false
	le.completionBase = ""
	le.prevCursorRow = 0
	le.multilineMode = multiline
}

// RefreshPopup updates the open popup asynchronously (e.g. after background model discovery finishes).
func (le *LineEditor) RefreshPopup() {
	le.mu.Lock()
	if !le.popupOpen || le.completeFn == nil {
		le.mu.Unlock()
		return
	}
	query := string(le.buf)
	if le.completionActive && le.completionBase != "" {
		query = le.completionBase
	}
	le.popupItems = le.completeFn(query)
	if len(le.popupItems) == 0 {
		le.popupOpen = false
		le.popupIdx = 0
		le.popupScroll = 0
	} else {
		if le.popupIdx >= len(le.popupItems) {
			le.popupIdx = 0
		}
		le.adjustScrollLocked()
	}
	le.renderLocked()
	le.mu.Unlock()
}

// ReadLine reads one user submission using raw-mode interactive editing when attached
// to a TTY, or falls back gracefully to bufio.Reader for pipes/redirects/tests.
func (le *LineEditor) ReadLine(header, promptText string, fallback *bufio.Reader, multiline bool) (EditorResult, error) {
	if header != "" {
		le.writeFn(header)
	}

	if !IsInteractiveTerminal() {
		return readLineFallback(promptText, fallback)
	}

	reader, restore, err := openRawTerminal()
	if err != nil {
		return readLineFallback(promptText, fallback)
	}
	defer restore()

	// Enable bracketed paste mode; always disable before returning to normal cooked mode.
	le.writeFn("\x1b[?2004h")
	defer le.writeFn("\x1b[?2004l")

	cols, rows := GetTerminalSize()
	le.mu.Lock()
	le.termCols = maxInt(cols, 40)
	le.termRows = maxInt(rows, 10)
	le.mu.Unlock()

	le.Reset(promptText, multiline)
	le.mu.Lock()
	le.renderLocked()
	le.mu.Unlock()

	for {
		ev, readErr := readKeyEvent(reader)
		if readErr != nil {
			le.clearPopupAndFinish()
			return EditorResult{Action: ActionEOF}, readErr
		}
		if ev.Kind == KeyNone {
			continue
		}
		if ev.Kind == KeyResize {
			c, r := GetTerminalSize()
			le.mu.Lock()
			le.termCols = maxInt(c, 40)
			le.termRows = maxInt(r, 10)
			le.renderLocked()
			le.mu.Unlock()
			continue
		}

		res, done := le.HandleKey(ev)
		if done {
			le.mu.Lock()
			// Render final clean input line without popup before advancing newline.
			le.popupOpen = false
			le.popupItems = nil
			le.renderLocked()
			le.writeFn("\r\n")
			le.mu.Unlock()
			if res.Action == ActionSubmit && !multiline {
				le.appendHistory(res.Line)
			}
			return res, nil
		}

		le.mu.Lock()
		le.renderLocked()
		le.mu.Unlock()
	}
}

func readLineFallback(promptText string, fallback *bufio.Reader) (EditorResult, error) {
	if fallback == nil {
		fallback = bufio.NewReader(os.Stdin)
	}
	if promptText != "" {
		fmt.Print(promptText)
	}
	line, err := fallback.ReadString('\n')
	line = strings.TrimLeft(strings.TrimRight(line, "\r\n"), "\ufeff")
	if err != nil {
		if err == io.EOF {
			if line != "" {
				return EditorResult{Line: line, Action: ActionSubmit}, nil
			}
			return EditorResult{Action: ActionEOF}, io.EOF
		}
		return EditorResult{}, err
	}
	if line == "\x0f" {
		return EditorResult{Action: ActionToggleTrace}, nil
	}
	return EditorResult{Line: line, Action: ActionSubmit}, nil
}

// HandleKey processes a single KeyEvent against the editor buffer and popup state.
// Returns (result, true) when the editor should exit ReadLine.
func (le *LineEditor) HandleKey(ev KeyEvent) (EditorResult, bool) {
	le.mu.Lock()
	defer le.mu.Unlock()

	switch ev.Kind {
	case KeyEOF:
		return EditorResult{Action: ActionEOF}, true

	case KeyCtrlC:
		le.popupOpen = false
		return EditorResult{Action: ActionInterrupt}, true

	case KeyCtrlO:
		le.popupOpen = false
		return EditorResult{Action: ActionToggleTrace}, true

	case KeyCtrlD:
		if len(le.buf) == 0 {
			return EditorResult{Action: ActionEOF}, true
		}
		if le.cursor < len(le.buf) {
			le.buf = append(le.buf[:le.cursor], le.buf[le.cursor+1:]...)
			le.resetCompletionLocked()
			le.updatePopupLocked()
		}

	case KeyCtrlL:
		if le.useANSI {
			le.writeFn("\x1b[2J\x1b[H")
			le.prevCursorRow = 0
		}

	case KeyEnter:
		if le.popupOpen && len(le.popupItems) > 0 {
			item := le.popupItems[le.popupIdx]
			cur := string(le.buf)
			// If user typed a partial slash command (no space yet) and pressed Enter:
			// accept completion; if it ends with trailing space (expects an arg like /model ),
			// keep editing so the arg autocomplete popup opens immediately!
			if !strings.ContainsAny(cur, " \t") && strings.HasPrefix(cur, "/") {
				le.setBufferLocked(item.InsertText)
				le.completionActive = false
				le.completionBase = ""
				if strings.HasSuffix(item.InsertText, " ") {
					le.updatePopupLocked()
					return EditorResult{}, false
				}
				le.popupOpen = false
				return EditorResult{Line: string(le.buf), Action: ActionSubmit}, true
			}
			// If user is inside an arg completion (e.g. "/model gpt") and pressed Enter,
			// accept the highlighted model/arg and submit immediately.
			le.setBufferLocked(strings.TrimRight(item.InsertText, " "))
			le.popupOpen = false
			return EditorResult{Line: string(le.buf), Action: ActionSubmit}, true
		}
		return EditorResult{Line: string(le.buf), Action: ActionSubmit}, true

	case KeyTab:
		if le.popupOpen && len(le.popupItems) > 0 {
			if !le.completionActive {
				le.completionBase = string(le.buf)
				le.completionActive = true
				le.setBufferLocked(le.popupItems[le.popupIdx].InsertText)
				if len(le.popupItems) == 1 && strings.HasSuffix(le.popupItems[0].InsertText, " ") {
					le.completionActive = false
					le.completionBase = ""
					le.updatePopupLocked()
				}
				return EditorResult{}, false
			}
			le.popupIdx = (le.popupIdx + 1) % len(le.popupItems)
			le.adjustScrollLocked()
			le.setBufferLocked(le.popupItems[le.popupIdx].InsertText)
			return EditorResult{}, false
		}
		// Popup closed: trigger completions on Tab if available.
		le.popupDismissed = false
		le.updatePopupLocked()
		if le.popupOpen && len(le.popupItems) > 0 {
			le.completionBase = string(le.buf)
			le.completionActive = true
			le.setBufferLocked(le.popupItems[0].InsertText)
			if len(le.popupItems) == 1 && strings.HasSuffix(le.popupItems[0].InsertText, " ") {
				le.completionActive = false
				le.completionBase = ""
				le.updatePopupLocked()
			}
		}

	case KeyShiftTab:
		if le.popupOpen && len(le.popupItems) > 0 {
			if !le.completionActive {
				le.completionBase = string(le.buf)
				le.completionActive = true
				le.popupIdx = len(le.popupItems) - 1
			} else {
				le.popupIdx = (le.popupIdx - 1 + len(le.popupItems)) % len(le.popupItems)
			}
			le.adjustScrollLocked()
			le.setBufferLocked(le.popupItems[le.popupIdx].InsertText)
		}

	case KeyEscape:
		if le.popupOpen {
			le.popupOpen = false
			le.popupDismissed = true
			le.completionActive = false
			le.completionBase = ""
		}

	case KeyUp:
		if le.popupOpen && len(le.popupItems) > 0 {
			le.popupIdx = (le.popupIdx - 1 + len(le.popupItems)) % len(le.popupItems)
			le.adjustScrollLocked()
			return EditorResult{}, false
		}
		le.historyPrevLocked()

	case KeyDown:
		if le.popupOpen && len(le.popupItems) > 0 {
			le.popupIdx = (le.popupIdx + 1) % len(le.popupItems)
			le.adjustScrollLocked()
			return EditorResult{}, false
		}
		le.historyNextLocked()

	case KeyLeft:
		if le.cursor > 0 {
			le.cursor--
		}

	case KeyRight:
		if le.cursor < len(le.buf) {
			le.cursor++
		}

	case KeyCtrlLeft:
		le.moveWordLeftLocked()

	case KeyCtrlRight:
		le.moveWordRightLocked()

	case KeyHome, KeyCtrlA:
		le.cursor = 0

	case KeyEnd, KeyCtrlE:
		le.cursor = len(le.buf)

	case KeyBackspace:
		if le.cursor > 0 {
			le.buf = append(le.buf[:le.cursor-1], le.buf[le.cursor:]...)
			le.cursor--
			le.resetCompletionLocked()
			le.updatePopupLocked()
		}

	case KeyDelete:
		if le.cursor < len(le.buf) {
			le.buf = append(le.buf[:le.cursor], le.buf[le.cursor+1:]...)
			le.resetCompletionLocked()
			le.updatePopupLocked()
		}

	case KeyCtrlW:
		if le.cursor > 0 {
			start := le.cursor
			for start > 0 && unicode.IsSpace(le.buf[start-1]) {
				start--
			}
			for start > 0 && !unicode.IsSpace(le.buf[start-1]) {
				start--
			}
			le.buf = append(le.buf[:start], le.buf[le.cursor:]...)
			le.cursor = start
			le.resetCompletionLocked()
			le.updatePopupLocked()
		}

	case KeyCtrlU:
		if le.cursor > 0 {
			le.buf = le.buf[le.cursor:]
			le.cursor = 0
			le.resetCompletionLocked()
			le.updatePopupLocked()
		}

	case KeyCtrlK:
		if le.cursor < len(le.buf) {
			le.buf = le.buf[:le.cursor]
			le.resetCompletionLocked()
			le.updatePopupLocked()
		}

	case KeyPaste:
		normalized := strings.ReplaceAll(strings.ReplaceAll(ev.Text, "\r\n", "\n"), "\r", "\n")
		pastedRunes := []rune(normalized)
		if len(pastedRunes) > 0 {
			le.insertRunesLocked(pastedRunes)
			le.resetCompletionLocked()
			if strings.ContainsRune(normalized, '\n') {
				le.popupOpen = false
				le.popupItems = nil
			} else {
				le.updatePopupLocked()
			}
		}

	case KeyRune:
		le.insertRunesLocked([]rune{ev.Rune})
		le.resetCompletionLocked()
		le.popupDismissed = false
		le.updatePopupLocked()
	}

	return EditorResult{}, false
}

func (le *LineEditor) insertRunesLocked(runes []rune) {
	if len(runes) == 0 {
		return
	}
	next := make([]rune, 0, len(le.buf)+len(runes))
	next = append(next, le.buf[:le.cursor]...)
	next = append(next, runes...)
	next = append(next, le.buf[le.cursor:]...)
	le.buf = next
	le.cursor += len(runes)
}

func (le *LineEditor) setBufferLocked(s string) {
	le.buf = []rune(s)
	le.cursor = len(le.buf)
}

func (le *LineEditor) resetCompletionLocked() {
	le.completionActive = false
	le.completionBase = ""
}

func (le *LineEditor) moveWordLeftLocked() {
	for le.cursor > 0 && unicode.IsSpace(le.buf[le.cursor-1]) {
		le.cursor--
	}
	for le.cursor > 0 && !unicode.IsSpace(le.buf[le.cursor-1]) {
		le.cursor--
	}
}

func (le *LineEditor) moveWordRightLocked() {
	for le.cursor < len(le.buf) && !unicode.IsSpace(le.buf[le.cursor]) {
		le.cursor++
	}
	for le.cursor < len(le.buf) && unicode.IsSpace(le.buf[le.cursor]) {
		le.cursor++
	}
}

func (le *LineEditor) historyPrevLocked() {
	if len(le.history) == 0 {
		return
	}
	if le.histIdx == -1 {
		le.savedDraft = make([]rune, len(le.buf))
		copy(le.savedDraft, le.buf)
		le.histIdx = len(le.history) - 1
	} else if le.histIdx > 0 {
		le.histIdx--
	}
	le.buf = []rune(le.history[le.histIdx])
	le.cursor = len(le.buf)
	le.resetCompletionLocked()
	le.popupOpen = false
	le.popupItems = nil
}

func (le *LineEditor) historyNextLocked() {
	if le.histIdx == -1 {
		return
	}
	if le.histIdx < len(le.history)-1 {
		le.histIdx++
		le.buf = []rune(le.history[le.histIdx])
	} else {
		le.histIdx = -1
		le.buf = make([]rune, len(le.savedDraft))
		copy(le.buf, le.savedDraft)
		le.savedDraft = nil
	}
	le.cursor = len(le.buf)
	le.resetCompletionLocked()
	le.popupOpen = false
	le.popupItems = nil
}

func (le *LineEditor) updatePopupLocked() {
	if le.completeFn == nil || le.popupDismissed || le.multilineMode {
		le.popupOpen = false
		le.popupItems = nil
		return
	}
	line := string(le.buf)
	if !strings.HasPrefix(line, "/") || strings.ContainsRune(line, '\n') {
		le.popupOpen = false
		le.popupItems = nil
		le.popupIdx = 0
		le.popupScroll = 0
		return
	}
	items := le.completeFn(line)
	le.popupItems = items
	if len(items) == 0 {
		le.popupOpen = false
		le.popupIdx = 0
		le.popupScroll = 0
		return
	}
	le.popupOpen = true
	if le.popupIdx >= len(items) {
		le.popupIdx = 0
	}
	le.adjustScrollLocked()
}

func (le *LineEditor) visiblePopupRowsLocked() int {
	limit := maxPopupRows
	if le.termRows > 0 {
		// Reserve room for prompt line, up to 2 group headers, and overflow indicators.
		dyn := le.termRows - 6
		if dyn < 3 {
			dyn = 3
		}
		if dyn < limit {
			limit = dyn
		}
	}
	return limit
}

func (le *LineEditor) adjustScrollLocked() {
	total := len(le.popupItems)
	limit := le.visiblePopupRowsLocked()
	if total <= limit {
		le.popupScroll = 0
		return
	}
	if le.popupIdx < le.popupScroll {
		le.popupScroll = le.popupIdx
	} else if le.popupIdx >= le.popupScroll+limit {
		le.popupScroll = le.popupIdx - limit + 1
	}
	if le.popupScroll > total-limit {
		le.popupScroll = total - limit
	}
	if le.popupScroll < 0 {
		le.popupScroll = 0
	}
}

func (le *LineEditor) clearPopupAndFinish() {
	le.mu.Lock()
	defer le.mu.Unlock()
	le.popupOpen = false
	le.popupItems = nil
	le.renderLocked()
	le.writeFn("\r\n")
}

func (le *LineEditor) renderLocked() {
	if !le.useANSI || le.writeFn == nil {
		return
	}

	var sb strings.Builder

	// Return to the first row of the prompt line and clear downward.
	if le.prevCursorRow > 0 {
		fmt.Fprintf(&sb, "\x1b[%dA", le.prevCursorRow)
	}
	sb.WriteString("\r\x1b[J")

	// Render prompt + buffer (handling multiline bracketed pastes cleanly).
	sb.WriteString(le.promptText)
	bufStr := string(le.buf)
	sb.WriteString(strings.ReplaceAll(bufStr, "\n", "\r\n"))

	cols := maxInt(le.termCols, 40)
	totalRows, cursorRow, cursorCol := computeBufferGeometry(le.promptWidth, le.buf, le.cursor, cols)

	// Render inline popup rows below buffer.
	popupLines := 0
	if le.popupOpen && len(le.popupItems) > 0 {
		start := le.popupScroll
		end := minInt(len(le.popupItems), start+le.visiblePopupRowsLocked())
		maxLabelW := 0
		for i := start; i < end; i++ {
			w := DisplayWidth(le.popupItems[i].Label)
			if w > maxLabelW {
				maxLabelW = w
			}
		}
		if maxLabelW > cols/2 {
			maxLabelW = maxInt(16, cols/2)
		}

		// Header / scroll indicator if truncated
		if start > 0 {
			sb.WriteString("\r\n")
			fmt.Fprintf(&sb, "%s  ▲ %d more above%s", ColorDim, start, ColorReset)
			popupLines++
		}

		lastGroup := ""
		for i := start; i < end; i++ {
			item := le.popupItems[i]
			if item.Group != "" && item.Group != lastGroup {
				lastGroup = item.Group
				sb.WriteString("\r\n")
				fmt.Fprintf(&sb, "%s  ── %s ──%s", ColorDim, item.Group, ColorReset)
				popupLines++
			}

			sb.WriteString("\r\n")
			label := TruncateWidth(item.Label, maxLabelW)
			pad := maxInt(0, maxLabelW-DisplayWidth(label))
			descMax := maxInt(10, cols-maxLabelW-8)
			desc := TruncateWidth(item.Desc, descMax)
			if i == le.popupIdx {
				fmt.Fprintf(&sb, "  %s%s> %s%s  %s%s", ColorBold, ColorAccent, label, strings.Repeat(" ", pad), desc, ColorReset)
			} else {
				fmt.Fprintf(&sb, "    %s%s%s%s  %s%s%s", ColorCyanBright, label, ColorReset, strings.Repeat(" ", pad), ColorDim, desc, ColorReset)
			}
			popupLines++
		}

		if end < len(le.popupItems) {
			sb.WriteString("\r\n")
			fmt.Fprintf(&sb, "%s  ▼ %d more below (Tab/↑↓ cycle · Enter accept · Esc close)%s", ColorDim, len(le.popupItems)-end, ColorReset)
			popupLines++
		}
	}

	// Move cursor back up from end of popup (or end of buffer) to the cursor row.
	endRow := totalRows - 1
	upRows := (endRow - cursorRow) + popupLines
	if upRows > 0 {
		fmt.Fprintf(&sb, "\x1b[%dA", upRows)
	}
	sb.WriteString("\r")
	if cursorCol > 0 {
		fmt.Fprintf(&sb, "\x1b[%dC", cursorCol)
	}

	le.prevCursorRow = cursorRow
	le.writeFn(sb.String())
}

func computeBufferGeometry(promptWidth int, buf []rune, cursor int, cols int) (totalRows, cursorRow, cursorCol int) {
	if cols <= 0 {
		cols = 80
	}
	row := 0
	col := promptWidth
	for col >= cols {
		row++
		col -= cols
	}
	cursorRow = row
	cursorCol = col
	for i, r := range buf {
		if i == cursor {
			cursorRow = row
			cursorCol = col
		}
		if r == '\n' {
			row++
			col = 0
			continue
		}
		rw := runeWidth(r)
		if col+rw >= cols && col > 0 {
			row++
			col = rw
		} else {
			col += rw
		}
	}
	if cursor == len(buf) {
		cursorRow = row
		cursorCol = col
	}
	return row + 1, cursorRow, cursorCol
}

// readKeyEvent reads a raw rune/escape stream and decodes VT/ANSI sequences,
// bracketed paste blocks, control chords, and UTF-8 runes.
func readKeyEvent(reader rawKeyReader) (KeyEvent, error) {
	r, ok, special, hasSpecial, err := reader.ReadRuneTimeout(-1)
	if err != nil {
		return KeyEvent{}, err
	}
	if hasSpecial {
		return special, nil
	}
	if !ok {
		return KeyEvent{Kind: KeyNone}, nil
	}

	switch r {
	case '\r', '\n':
		return KeyEvent{Kind: KeyEnter}, nil
	case '\t':
		return KeyEvent{Kind: KeyTab}, nil
	case 0x7f, 0x08:
		return KeyEvent{Kind: KeyBackspace}, nil
	case 0x01:
		return KeyEvent{Kind: KeyCtrlA}, nil
	case 0x03:
		return KeyEvent{Kind: KeyCtrlC}, nil
	case 0x04:
		return KeyEvent{Kind: KeyCtrlD}, nil
	case 0x05:
		return KeyEvent{Kind: KeyCtrlE}, nil
	case 0x0b:
		return KeyEvent{Kind: KeyCtrlK}, nil
	case 0x0c:
		return KeyEvent{Kind: KeyCtrlL}, nil
	case 0x0f:
		return KeyEvent{Kind: KeyCtrlO}, nil
	case 0x15:
		return KeyEvent{Kind: KeyCtrlU}, nil
	case 0x17:
		return KeyEvent{Kind: KeyCtrlW}, nil
	case 0x1b:
		return readEscapeSequence(reader)
	default:
		if r < 0x20 {
			return KeyEvent{Kind: KeyNone}, nil
		}
		return KeyEvent{Kind: KeyRune, Rune: r}, nil
	}
}

func readEscapeSequence(reader rawKeyReader) (KeyEvent, error) {
	next, ok, _, hasSpecial, err := reader.ReadRuneTimeout(30)
	if err != nil || !ok || hasSpecial {
		return KeyEvent{Kind: KeyEscape}, nil
	}
	if next != '[' && next != 'O' {
		return KeyEvent{Kind: KeyEscape}, nil
	}

	// Collect CSI/SS3 sequence parameter + final byte
	var seq strings.Builder
	seq.WriteRune(next)
	if next == 'O' {
		final, ok2, _, _, err2 := reader.ReadRuneTimeout(30)
		if err2 != nil || !ok2 {
			return KeyEvent{Kind: KeyEscape}, nil
		}
		switch final {
		case 'H':
			return KeyEvent{Kind: KeyHome}, nil
		case 'F':
			return KeyEvent{Kind: KeyEnd}, nil
		case 'A':
			return KeyEvent{Kind: KeyUp}, nil
		case 'B':
			return KeyEvent{Kind: KeyDown}, nil
		case 'C':
			return KeyEvent{Kind: KeyRight}, nil
		case 'D':
			return KeyEvent{Kind: KeyLeft}, nil
		default:
			return KeyEvent{Kind: KeyNone}, nil
		}
	}

	for i := 0; i < 16; i++ {
		ch, ok2, _, _, err2 := reader.ReadRuneTimeout(30)
		if err2 != nil || !ok2 {
			return KeyEvent{Kind: KeyEscape}, nil
		}
		seq.WriteRune(ch)
		if ch >= 0x40 && ch <= 0x7e {
			break
		}
	}

	s := seq.String()
	switch s {
	case "[A":
		return KeyEvent{Kind: KeyUp}, nil
	case "[B":
		return KeyEvent{Kind: KeyDown}, nil
	case "[C":
		return KeyEvent{Kind: KeyRight}, nil
	case "[D":
		return KeyEvent{Kind: KeyLeft}, nil
	case "[H", "[1~", "[7~":
		return KeyEvent{Kind: KeyHome}, nil
	case "[F", "[4~", "[8~":
		return KeyEvent{Kind: KeyEnd}, nil
	case "[3~":
		return KeyEvent{Kind: KeyDelete}, nil
	case "[Z":
		return KeyEvent{Kind: KeyShiftTab}, nil
	case "[1;5D", "[5D":
		return KeyEvent{Kind: KeyCtrlLeft}, nil
	case "[1;5C", "[5C":
		return KeyEvent{Kind: KeyCtrlRight}, nil
	case "[200~":
		return readBracketedPaste(reader)
	default:
		return KeyEvent{Kind: KeyNone}, nil
	}
}

func readBracketedPaste(reader rawKeyReader) (KeyEvent, error) {
	const endSeq = "\x1b[201~"
	var buf strings.Builder
	var tail []rune
	for {
		ch, ok, _, hasSpecial, err := reader.ReadRuneTimeout(500)
		if err != nil {
			return KeyEvent{Kind: KeyPaste, Text: buf.String()}, nil
		}
		if hasSpecial {
			continue
		}
		if !ok {
			// Safety timeout so an unclosed paste never hangs forever.
			break
		}
		buf.WriteRune(ch)
		tail = append(tail, ch)
		if len(tail) > len(endSeq) {
			tail = tail[len(tail)-len(endSeq):]
		}
		if len(tail) == len(endSeq) && string(tail) == endSeq {
			content := buf.String()
			content = strings.TrimSuffix(content, endSeq)
			return KeyEvent{Kind: KeyPaste, Text: content}, nil
		}
	}
	return KeyEvent{Kind: KeyPaste, Text: buf.String()}, nil
}

// DecodeByteStream parses a raw byte/string stream (useful for unit testing
// bracketed paste, UTF-8 Slovenian runes, ANSI arrows, and Shift+Tab decoding).
func DecodeByteStream(input string) []KeyEvent {
	sr := &sliceRuneReader{runes: []rune(input)}
	var out []KeyEvent
	for sr.idx < len(sr.runes) {
		ev, err := readKeyEvent(sr)
		if err != nil {
			break
		}
		if ev.Kind != KeyNone {
			out = append(out, ev)
		}
	}
	return out
}

type sliceRuneReader struct {
	runes []rune
	idx   int
}

func (s *sliceRuneReader) ReadRuneTimeout(timeoutMs int) (r rune, ok bool, special KeyEvent, hasSpecial bool, err error) {
	if s.idx >= len(s.runes) {
		return 0, false, KeyEvent{}, false, io.EOF
	}
	r = s.runes[s.idx]
	s.idx++
	return r, true, KeyEvent{}, false, nil
}
