//go:build windows

package cli

import (
	"sync"
	"syscall"
	"unsafe"
)

var (
	kernel32                 = syscall.NewLazyDLL("kernel32.dll")
	procGetStdHandle         = kernel32.NewProc("GetStdHandle")
	procGetConsoleMode       = kernel32.NewProc("GetConsoleMode")
	procSetConsoleMode       = kernel32.NewProc("SetConsoleMode")
	procGetConsoleCP         = kernel32.NewProc("GetConsoleCP")
	procSetConsoleCP         = kernel32.NewProc("SetConsoleCP")
	procGetConsoleOutputCP   = kernel32.NewProc("GetConsoleOutputCP")
	procSetConsoleOutputCP   = kernel32.NewProc("SetConsoleOutputCP")
	procGetConsoleScreenInfo = kernel32.NewProc("GetConsoleScreenBufferInfo")
)

const (
	stdInputHandle  = uint32(0xFFFFFFF6) // STD_INPUT_HANDLE = -10
	stdOutputHandle = uint32(0xFFFFFFF5) // STD_OUTPUT_HANDLE = -11
	stdErrorHandle  = uint32(0xFFFFFFF4) // STD_ERROR_HANDLE = -12

	enableProcessedInput          = 0x0001
	enableLineInput               = 0x0002
	enableEchoInput               = 0x0004
	enableWindowInput             = 0x0008
	enableVirtualTerminalInput    = 0x0200
	enableVirtualTerminalProc     = 0x0004
	disableNewlineAutoReturn      = 0x0008
	invalidHandleValue            = ^uintptr(0)
)

type savedConsoleHandle struct {
	handle uintptr
	mode   uint32
}

var (
	vtMu          sync.Mutex
	vtSaved       bool
	vtOrigInCP    uint32
	vtOrigOutCP   uint32
	vtSavedModes  []savedConsoleHandle
	vtOutputReady bool
)

// EnableVirtualTerminal enables Windows 10+ ANSI VT100 / Virtual Terminal Processing
// on stdout and stderr handles (only when attached to a console) and switches
// console codepages to UTF-8 (65001). Original modes are saved and can be restored
// via RestoreVirtualTerminal.
func EnableVirtualTerminal() {
	vtMu.Lock()
	defer vtMu.Unlock()

	if !vtSaved {
		inCP, _, _ := procGetConsoleCP.Call()
		outCP, _, _ := procGetConsoleOutputCP.Call()
		vtOrigInCP = uint32(inCP)
		vtOrigOutCP = uint32(outCP)
		vtSaved = true
	}

	_, _, _ = procSetConsoleCP.Call(uintptr(65001))
	_, _, _ = procSetConsoleOutputCP.Call(uintptr(65001))

	for _, stdHandle := range []uint32{stdOutputHandle, stdErrorHandle} {
		h, _, _ := procGetStdHandle.Call(uintptr(stdHandle))
		if h == 0 || h == invalidHandleValue {
			continue
		}
		var mode uint32
		r, _, _ := procGetConsoleMode.Call(h, uintptr(unsafe.Pointer(&mode)))
		if r == 0 {
			continue // redirected pipe or file; do not touch
		}

		// Record original mode once
		alreadySaved := false
		for _, s := range vtSavedModes {
			if s.handle == h {
				alreadySaved = true
				break
			}
		}
		if !alreadySaved {
			vtSavedModes = append(vtSavedModes, savedConsoleHandle{handle: h, mode: mode})
		}

		newMode := mode | enableVirtualTerminalProc
		if setR, _, _ := procSetConsoleMode.Call(h, uintptr(newMode)); setR != 0 && stdHandle == stdOutputHandle {
			vtOutputReady = true
		}
	}
}

// RestoreVirtualTerminal restores the Windows console output modes and codepages
// saved by EnableVirtualTerminal. Safe to call multiple times.
func RestoreVirtualTerminal() {
	vtMu.Lock()
	defer vtMu.Unlock()

	for _, s := range vtSavedModes {
		_, _, _ = procSetConsoleMode.Call(s.handle, uintptr(s.mode))
	}
	vtSavedModes = nil
	vtOutputReady = false

	if vtSaved {
		if vtOrigInCP != 0 {
			_, _, _ = procSetConsoleCP.Call(uintptr(vtOrigInCP))
		}
		if vtOrigOutCP != 0 {
			_, _, _ = procSetConsoleOutputCP.Call(uintptr(vtOrigOutCP))
		}
		vtSaved = false
	}
}

// IsVTOutputEnabled reports whether stdout is a console with VT processing enabled.
func IsVTOutputEnabled() bool {
	vtMu.Lock()
	defer vtMu.Unlock()
	return vtOutputReady
}
