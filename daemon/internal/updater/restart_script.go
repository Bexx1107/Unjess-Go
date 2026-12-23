package updater

import (
	"encoding/base64"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf16"
)

// QuotePowerShellSingle wraps s in single quotes and escapes embedded single quotes
// using PowerShell's doubling rule (' -> ''), preventing quote breakout or $ expansion.
func QuotePowerShellSingle(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// EncodePowerShellCommand encodes a PowerShell script as UTF-16LE Base64 for use with
// powershell.exe -EncodedCommand, eliminating shell quoting, space, apostrophe, and Unicode issues.
func EncodePowerShellCommand(script string) string {
	units := utf16.Encode([]rune(script))
	raw := make([]byte, len(units)*2)
	for i, u := range units {
		raw[i*2] = byte(u)
		raw[i*2+1] = byte(u >> 8)
	}
	return base64.StdEncoding.EncodeToString(raw)
}

// BuildWindowsRestartScript returns a quote-safe PowerShell restart script that waits for
// the current process to exit, stops any remaining Unjess processes, and relaunches targetExe
// with brief retries in case an antivirus scanner momentarily locks the freshly swapped binary.
func BuildWindowsRestartScript(currentPID int, targetExe string) string {
	cleanTarget := filepath.Clean(targetExe)
	workDir := filepath.Dir(cleanTarget)
	quotedTarget := QuotePowerShellSingle(cleanTarget)
	quotedWorkDir := QuotePowerShellSingle(workDir)

	return fmt.Sprintf(
		`$ErrorActionPreference = 'SilentlyContinue'; `+
			`$parentPid = %d; `+
			`$targetExe = %s; `+
			`$workDir = %s; `+
			`for ($i = 0; $i -lt 25; $i++) { `+
			`if (-not (Get-Process -Id $parentPid -ErrorAction SilentlyContinue)) { break }; `+
			`Start-Sleep -Milliseconds 150 `+
			`}; `+
			`Get-Process -Name 'Unjess', 'unjess-desktop', 'unjessd' -ErrorAction SilentlyContinue | `+
			`Where-Object { $_.Id -ne $parentPid } | `+
			`Stop-Process -Force -ErrorAction SilentlyContinue; `+
			`Start-Sleep -Milliseconds 250; `+
			`for ($attempt = 0; $attempt -lt 6; $attempt++) { `+
			`try { `+
			`Start-Process -FilePath $targetExe -WorkingDirectory $workDir -ErrorAction Stop | Out-Null; `+
			`break `+
			`} catch { `+
			`Start-Sleep -Milliseconds 400 `+
			`} `+
			`}; `+
			`if (Get-Process -Id $parentPid -ErrorAction SilentlyContinue) { `+
			`Stop-Process -Id $parentPid -Force -ErrorAction SilentlyContinue `+
			`}`,
		currentPID, quotedTarget, quotedWorkDir,
	)
}
