//go:build darwin

package cli

import (
	"fmt"
	"io"
	"os"
	"sync"
	"syscall"
	"unicode/utf8"
	"unsafe"
)

const (
	darwinTIOCGETA   = syscall.TIOCGETA
	darwinTIOCSETA   = syscall.TIOCSETA
	darwinTIOCGWINSZ = syscall.TIOCGWINSZ
)

type darwinWinsize struct {
	Row    uint16
	Col    uint16
	Xpixel uint16
	Ypixel uint16
}

// IsInteractiveTerminal reports whether both stdin and stdout are TTYs.
func IsInteractiveTerminal() bool {
	return isFdTerminal(os.Stdin.Fd()) && isFdTerminal(os.Stdout.Fd())
}

func isStdoutTerminal() bool {
	return isFdTerminal(os.Stdout.Fd())
}

func isFdTerminal(fd uintptr) bool {
	var t syscall.Termios
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, uintptr(darwinTIOCGETA), uintptr(unsafe.Pointer(&t)))
	return errno == 0
}

// GetTerminalSize returns the TTY width and height in character cells.
func GetTerminalSize() (cols, rows int) {
	var ws darwinWinsize
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, os.Stdout.Fd(), uintptr(darwinTIOCGWINSZ), uintptr(unsafe.Pointer(&ws)))
	if errno == 0 && ws.Col > 0 && ws.Row > 0 {
		return int(ws.Col), int(ws.Row)
	}
	return 80, 24
}

type darwinTermReader struct {
	fd          uintptr
	orig        syscall.Termios
	restoreOnce sync.Once
	buf         []byte
}

func openRawTerminal() (rawKeyReader, func(), error) {
	if !IsInteractiveTerminal() {
		return nil, nil, fmt.Errorf("stdin/stdout is not a terminal")
	}
	fd := os.Stdin.Fd()
	var orig syscall.Termios
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, uintptr(darwinTIOCGETA), uintptr(unsafe.Pointer(&orig))); errno != 0 {
		return nil, nil, errno
	}

	raw := orig
	raw.Iflag &^= syscall.IGNBRK | syscall.BRKINT | syscall.PARMRK | syscall.ISTRIP | syscall.INLCR | syscall.IGNCR | syscall.ICRNL | syscall.IXON
	raw.Lflag &^= syscall.ECHO | syscall.ECHONL | syscall.ICANON | syscall.ISIG | syscall.IEXTEN
	raw.Cflag &^= syscall.CSIZE | syscall.PARENB
	raw.Cflag |= syscall.CS8
	raw.Cc[syscall.VMIN] = 0
	raw.Cc[syscall.VTIME] = 1

	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, uintptr(darwinTIOCSETA), uintptr(unsafe.Pointer(&raw))); errno != 0 {
		return nil, nil, errno
	}

	tr := &darwinTermReader{fd: fd, orig: orig}
	restore := func() {
		tr.restoreOnce.Do(func() {
			_, _, _ = syscall.Syscall(syscall.SYS_IOCTL, tr.fd, uintptr(darwinTIOCSETA), uintptr(unsafe.Pointer(&tr.orig)))
		})
	}
	return tr, restore, nil
}

func (u *darwinTermReader) ReadRuneTimeout(timeoutMs int) (r rune, ok bool, special KeyEvent, hasSpecial bool, err error) {
	tries := 1
	if timeoutMs < 0 {
		tries = 1 << 30
	} else if timeoutMs > 100 {
		tries = (timeoutMs + 99) / 100
	}

	for attempt := 0; attempt < tries; attempt++ {
		if len(u.buf) > 0 && utf8.FullRune(u.buf) {
			ru, size := utf8.DecodeRune(u.buf)
			u.buf = u.buf[size:]
			return ru, true, KeyEvent{}, false, nil
		}

		var tmp [32]byte
		n, readErr := os.Stdin.Read(tmp[:])
		if n > 0 {
			u.buf = append(u.buf, tmp[:n]...)
			if utf8.FullRune(u.buf) {
				ru, size := utf8.DecodeRune(u.buf)
				u.buf = u.buf[size:]
				return ru, true, KeyEvent{}, false, nil
			}
			continue
		}
		if readErr != nil && readErr != io.EOF {
			return 0, false, KeyEvent{}, false, readErr
		}
		if readErr == io.EOF && timeoutMs < 0 {
			return 0, false, KeyEvent{Kind: KeyEOF}, true, nil
		}
		if timeoutMs >= 0 {
			return 0, false, KeyEvent{}, false, nil
		}
	}
	return 0, false, KeyEvent{}, false, nil
}

func writeTerminal(s string) {
	_, _ = os.Stdout.WriteString(s)
}
