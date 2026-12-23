//go:build !windows && !linux && !darwin

package cli

import (
	"fmt"
	"os"
)

// IsInteractiveTerminal reports false on unsupported Unix variants so the CLI falls back safely.
func IsInteractiveTerminal() bool {
	return false
}

func isStdoutTerminal() bool {
	return false
}

// GetTerminalSize returns default dimensions on unsupported Unix variants.
func GetTerminalSize() (cols, rows int) {
	return 80, 24
}

func openRawTerminal() (rawKeyReader, func(), error) {
	return nil, nil, fmt.Errorf("raw terminal mode not supported on this platform")
}

func writeTerminal(s string) {
	_, _ = os.Stdout.WriteString(s)
}
