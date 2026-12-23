//go:build windows

package cli

import (
	"fmt"
	"os"
	"sync"
	"unicode/utf16"
	"unsafe"
)

var (
	procWaitForSingleObject      = kernel32.NewProc("WaitForSingleObject")
	procGetNumberOfConsoleEvents = kernel32.NewProc("GetNumberOfConsoleInputEvents")
	procReadConsoleInputW        = kernel32.NewProc("ReadConsoleInputW")
)

const (
	waitObject0          = 0x00000000
	waitTimeout          = 0x00000102
	eventTypeKey         = 0x0001
	eventTypeWindowSize  = 0x0004
	shiftPressedMask     = 0x0010
	leftCtrlPressedMask  = 0x0008
	rightCtrlPressedMask = 0x0004

	vkBack   = 0x08
	vkTab    = 0x09
	vkReturn = 0x0D
	vkEscape = 0x1B
	vkEnd    = 0x23
	vkHome   = 0x24
	vkLeft   = 0x25
	vkUp     = 0x26
	vkRight  = 0x27
	vkDown   = 0x28
	vkDelete = 0x2E
)

type coord struct {
	X int16
	Y int16
}

type smallRect struct {
	Left   int16
	Top    int16
	Right  int16
	Bottom int16
}

type consoleScreenBufferInfo struct {
	Size              coord
	CursorPosition    coord
	Attributes        uint16
	Window            smallRect
	MaximumWindowSize coord
}

// Win32 INPUT_RECORD layout is 20 bytes on Windows (2-byte EventType, 2-byte pad, 16-byte Event union).
type inputRecord struct {
	EventType uint16
	_         uint16
	Event     [16]byte
}

type keyEventRecord struct {
	KeyDown         int32
	RepeatCount     uint16
	VirtualKeyCode  uint16
	VirtualScanCode uint16
	UnicodeChar     uint16
	ControlKeyState uint32
}

// IsInteractiveTerminal reports whether both stdin and stdout are attached to a Windows console.
func IsInteractiveTerminal() bool {
	return isConsoleHandle(stdInputHandle) && isConsoleHandle(stdOutputHandle)
}

func isStdoutTerminal() bool {
	return isConsoleHandle(stdOutputHandle)
}

func isConsoleHandle(stdHandle uint32) bool {
	h, _, _ := procGetStdHandle.Call(uintptr(stdHandle))
	if h == 0 || h == invalidHandleValue {
		return false
	}
	var mode uint32
	r, _, _ := procGetConsoleMode.Call(h, uintptr(unsafe.Pointer(&mode)))
	return r != 0
}

// GetTerminalSize returns the visible console width and height in character cells.
func GetTerminalSize() (cols, rows int) {
	h, _, _ := procGetStdHandle.Call(uintptr(stdOutputHandle))
	if h != 0 && h != invalidHandleValue {
		var info consoleScreenBufferInfo
		r, _, _ := procGetConsoleScreenInfo.Call(h, uintptr(unsafe.Pointer(&info)))
		if r != 0 {
			cols = int(info.Window.Right-info.Window.Left) + 1
			rows = int(info.Window.Bottom-info.Window.Top) + 1
			if cols > 0 && rows > 0 {
				return cols, rows
			}
		}
	}
	return 80, 24
}

type winTermReader struct {
	handle        uintptr
	origMode      uint32
	restoreOnce   sync.Once
	pendingRunes  []rune
	highSurrogate rune
}

func openRawTerminal() (rawKeyReader, func(), error) {
	if !IsInteractiveTerminal() {
		return nil, nil, fmt.Errorf("stdin/stdout is not a console")
	}
	h, _, _ := procGetStdHandle.Call(uintptr(stdInputHandle))
	if h == 0 || h == invalidHandleValue {
		return nil, nil, fmt.Errorf("invalid stdin handle")
	}
	var orig uint32
	if r, _, err := procGetConsoleMode.Call(h, uintptr(unsafe.Pointer(&orig))); r == 0 {
		return nil, nil, fmt.Errorf("GetConsoleMode failed: %w", err)
	}

	raw := orig
	raw &^= (enableProcessedInput | enableLineInput | enableEchoInput)
	raw |= (enableVirtualTerminalInput | enableWindowInput)
	if r, _, err := procSetConsoleMode.Call(h, uintptr(raw)); r == 0 {
		// Fallback without ENABLE_VIRTUAL_TERMINAL_INPUT on older conhost
		raw &^= enableVirtualTerminalInput
		if r2, _, _ := procSetConsoleMode.Call(h, uintptr(raw)); r2 == 0 {
			return nil, nil, fmt.Errorf("SetConsoleMode failed: %w", err)
		}
	}

	tr := &winTermReader{handle: h, origMode: orig}
	restore := func() {
		tr.restoreOnce.Do(func() {
			_, _, _ = procSetConsoleMode.Call(tr.handle, uintptr(tr.origMode))
		})
	}
	return tr, restore, nil
}

func (w *winTermReader) ReadRuneTimeout(timeoutMs int) (r rune, ok bool, special KeyEvent, hasSpecial bool, err error) {
	if len(w.pendingRunes) > 0 {
		next := w.pendingRunes[0]
		w.pendingRunes = w.pendingRunes[1:]
		return next, true, KeyEvent{}, false, nil
	}

	wait := uintptr(timeoutMs)
	if timeoutMs < 0 {
		wait = 0xFFFFFFFF // INFINITE
	}

	for {
		wr, _, _ := procWaitForSingleObject.Call(w.handle, wait)
		if wr == waitTimeout {
			return 0, false, KeyEvent{}, false, nil
		}
		if wr != waitObject0 {
			return 0, false, KeyEvent{}, false, fmt.Errorf("WaitForSingleObject returned %d", wr)
		}

		var count uint32
		if r, _, _ := procGetNumberOfConsoleEvents.Call(w.handle, uintptr(unsafe.Pointer(&count))); r == 0 || count == 0 {
			if timeoutMs >= 0 {
				return 0, false, KeyEvent{}, false, nil
			}
			continue
		}

		var rec inputRecord
		var read uint32
		if r, _, callErr := procReadConsoleInputW.Call(
			w.handle,
			uintptr(unsafe.Pointer(&rec)),
			1,
			uintptr(unsafe.Pointer(&read)),
		); r == 0 {
			return 0, false, KeyEvent{}, false, callErr
		}
		if read == 0 {
			continue
		}

		if rec.EventType == eventTypeWindowSize {
			return 0, false, KeyEvent{Kind: KeyResize}, true, nil
		}
		if rec.EventType != eventTypeKey {
			// Ignore mouse/focus/menu events and keep waiting if blocking.
			if timeoutMs >= 0 {
				wait = uintptr(timeoutMs)
			}
			continue
		}

		ke := *(*keyEventRecord)(unsafe.Pointer(&rec.Event[0]))
		if ke.KeyDown == 0 {
			continue
		}

		if ke.UnicodeChar != 0 {
			u := rune(ke.UnicodeChar)
			// Handle UTF-16 surrogate pairs (e.g. emojis)
			if u >= 0xD800 && u <= 0xDBFF {
				w.highSurrogate = u
				continue
			}
			if u >= 0xDC00 && u <= 0xDFFF && w.highSurrogate != 0 {
				decoded := utf16.DecodeRune(w.highSurrogate, u)
				w.highSurrogate = 0
				return decoded, true, KeyEvent{}, false, nil
			}
			w.highSurrogate = 0

			// Preserve Shift+Tab even if a terminal emits '\t' without ESC [ Z
			if u == '\t' && (ke.ControlKeyState&shiftPressedMask) != 0 {
				return 0, false, KeyEvent{Kind: KeyShiftTab}, true, nil
			}
			return u, true, KeyEvent{}, false, nil
		}

		// Legacy conhost fallback when VirtualKeyCode has no UnicodeChar (VT input disabled/unsupported)
		ctrl := (ke.ControlKeyState & (leftCtrlPressedMask | rightCtrlPressedMask)) != 0
		shift := (ke.ControlKeyState & shiftPressedMask) != 0
		switch ke.VirtualKeyCode {
		case vkLeft:
			if ctrl {
				return 0, false, KeyEvent{Kind: KeyCtrlLeft}, true, nil
			}
			return 0, false, KeyEvent{Kind: KeyLeft}, true, nil
		case vkRight:
			if ctrl {
				return 0, false, KeyEvent{Kind: KeyCtrlRight}, true, nil
			}
			return 0, false, KeyEvent{Kind: KeyRight}, true, nil
		case vkUp:
			return 0, false, KeyEvent{Kind: KeyUp}, true, nil
		case vkDown:
			return 0, false, KeyEvent{Kind: KeyDown}, true, nil
		case vkHome:
			return 0, false, KeyEvent{Kind: KeyHome}, true, nil
		case vkEnd:
			return 0, false, KeyEvent{Kind: KeyEnd}, true, nil
		case vkDelete:
			return 0, false, KeyEvent{Kind: KeyDelete}, true, nil
		case vkBack:
			return 0, false, KeyEvent{Kind: KeyBackspace}, true, nil
		case vkReturn:
			return 0, false, KeyEvent{Kind: KeyEnter}, true, nil
		case vkEscape:
			return 0, false, KeyEvent{Kind: KeyEscape}, true, nil
		case vkTab:
			if shift {
				return 0, false, KeyEvent{Kind: KeyShiftTab}, true, nil
			}
			return 0, false, KeyEvent{Kind: KeyTab}, true, nil
		}
	}
}

func writeTerminal(s string) {
	_, _ = os.Stdout.WriteString(s)
}
