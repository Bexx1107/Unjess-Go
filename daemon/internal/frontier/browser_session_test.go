package frontier

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"
)

func TestBrowserIdleReaperClosesSessionAndCleansProfile(t *testing.T) {
	_ = CloseBrowserSession()
	prevTimeout := GetBrowserIdleTimeout()
	t.Cleanup(func() {
		_ = CloseBrowserSession()
		SetBrowserIdleTimeout(prevTimeout)
	})

	profileDir := t.TempDir()
	// Create a nested marker file so we confirm recursive removal of the temp profile dir.
	markerPath := filepath.Join(profileDir, "nested", "lockfile")
	if err := os.MkdirAll(filepath.Dir(markerPath), 0755); err != nil {
		t.Fatalf("failed to create marker dir: %v", err)
	}
	if err := os.WriteFile(markerPath, []byte("mock"), 0600); err != nil {
		t.Fatalf("failed to create marker file: %v", err)
	}

	baseGoroutines := runtime.NumGoroutine()
	SetBrowserIdleTimeout(80 * time.Millisecond)

	session := &BrowserUseSession{
		profileDir: profileDir,
		headless:   true,
		lastUsed:   time.Now().Add(-time.Second),
	}

	browserMu.Lock()
	activeBrowserSession = session
	startBrowserReaperLocked()
	browserMu.Unlock()

	if !browserSessionIsActive() {
		t.Fatal("expected mock browser session to be active before reaper runs")
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if !browserSessionIsActive() {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	if browserSessionIsActive() {
		t.Fatal("expected idle reaper to close the mock browser session")
	}
	if !session.isClosed() {
		t.Fatal("expected mock browser session to be marked closed")
	}
	if _, err := os.Stat(profileDir); !os.IsNotExist(err) {
		t.Fatalf("expected profileDir %q to be deleted, stat err: %v", profileDir, err)
	}

	// Ensure the reaper goroutine exits cleanly without leaking.
	gDeadline := time.Now().Add(1 * time.Second)
	for time.Now().Before(gDeadline) {
		if runtime.NumGoroutine() <= baseGoroutines {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := runtime.NumGoroutine(); got > baseGoroutines {
		t.Fatalf("possible goroutine leak: before=%d after=%d", baseGoroutines, got)
	}
}

func TestCloseBrowserSessionIdempotentAndStopsReaper(t *testing.T) {
	_ = CloseBrowserSession()
	prevTimeout := GetBrowserIdleTimeout()
	t.Cleanup(func() {
		_ = CloseBrowserSession()
		SetBrowserIdleTimeout(prevTimeout)
	})

	baseGoroutines := runtime.NumGoroutine()
	SetBrowserIdleTimeout(5 * time.Minute)
	if got := GetBrowserIdleTimeout(); got != 5*time.Minute {
		t.Fatalf("expected timeout 5m, got %s", got)
	}
	SetBrowserIdleTimeout(0)
	if got := GetBrowserIdleTimeout(); got != defaultBrowserIdleTimeout {
		t.Fatalf("expected default timeout %s for 0 input, got %s", defaultBrowserIdleTimeout, got)
	}

	profileDir := t.TempDir()
	session := &BrowserUseSession{
		profileDir: profileDir,
		headless:   true,
		lastUsed:   time.Now(),
	}

	browserMu.Lock()
	activeBrowserSession = session
	startBrowserReaperLocked()
	browserMu.Unlock()

	if err := CloseBrowserSession(); err != nil {
		t.Fatalf("first CloseBrowserSession failed: %v", err)
	}
	if err := CloseBrowserSession(); err != nil {
		t.Fatalf("second CloseBrowserSession failed: %v", err)
	}
	if browserSessionIsActive() {
		t.Fatal("expected session inactive after CloseBrowserSession")
	}
	if _, err := os.Stat(profileDir); !os.IsNotExist(err) {
		t.Fatalf("expected profileDir deleted on close, stat err: %v", err)
	}

	gDeadline := time.Now().Add(1 * time.Second)
	for time.Now().Before(gDeadline) {
		if runtime.NumGoroutine() <= baseGoroutines {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := runtime.NumGoroutine(); got > baseGoroutines {
		t.Fatalf("possible goroutine leak after CloseBrowserSession: before=%d after=%d", baseGoroutines, got)
	}
}

func TestBrowserSessionTouchUpdatesLastUsed(t *testing.T) {
	old := time.Now().Add(-time.Minute)
	s := &BrowserUseSession{lastUsed: old}
	s.Touch()
	if !s.lastUsedTime().After(old) {
		t.Fatalf("expected Touch() to advance lastUsed past %v, got %v", old, s.lastUsedTime())
	}
	if _, err := s.call("Runtime.evaluate", nil, time.Second); err == nil {
		t.Fatal("expected call() on session with nil conn to return error")
	}
}

func TestShouldDisableHeadlessGPU(t *testing.T) {
	cases := []struct {
		name   string
		goos   string
		envVal string
		want   bool
	}{
		{name: "windows default keeps GPU enabled", goos: "windows", envVal: "", want: false},
		{name: "darwin default keeps GPU enabled", goos: "darwin", envVal: "", want: false},
		{name: "linux default disables GPU", goos: "linux", envVal: "", want: true},
		{name: "windows env 1 disables GPU", goos: "windows", envVal: "1", want: true},
		{name: "darwin env true disables GPU", goos: "darwin", envVal: "TRUE", want: true},
		{name: "windows env yes disables GPU", goos: "windows", envVal: " yes ", want: true},
		{name: "windows env 0 keeps GPU enabled", goos: "windows", envVal: "0", want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldDisableHeadlessGPUFor(tc.goos, tc.envVal); got != tc.want {
				t.Fatalf("shouldDisableHeadlessGPUFor(%q, %q) = %v, want %v", tc.goos, tc.envVal, got, tc.want)
			}
		})
	}

	t.Setenv("UNJESS_HEADLESS_DISABLE_GPU", "1")
	if !shouldDisableHeadlessGPU() {
		t.Fatal("expected shouldDisableHeadlessGPU() to return true when UNJESS_HEADLESS_DISABLE_GPU=1")
	}
}

func TestBuildBrowserArgsSecurityAndGPUFlag(t *testing.T) {
	cases := []struct {
		name           string
		headless       bool
		disableGPU     bool
		wantDisableGPU bool
	}{
		{name: "headless with GPU enabled", headless: true, disableGPU: false, wantDisableGPU: false},
		{name: "headless with GPU disabled", headless: true, disableGPU: true, wantDisableGPU: true},
		{name: "headed ignores disableGPU", headless: false, disableGPU: true, wantDisableGPU: false},
		{name: "headed with GPU enabled", headless: false, disableGPU: false, wantDisableGPU: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			args := buildBrowserArgs(9222, "/tmp/unjess-test-profile", tc.headless, tc.disableGPU)
			if slices.Contains(args, "--remote-allow-origins=*") {
				t.Fatalf("args must not contain --remote-allow-origins=*: %v", args)
			}
			gotDisableGPU := slices.Contains(args, "--disable-gpu")
			if gotDisableGPU != tc.wantDisableGPU {
				t.Fatalf("contains --disable-gpu = %v, want %v (args=%v)", gotDisableGPU, tc.wantDisableGPU, args)
			}
			gotHeadless := slices.Contains(args, "--headless=new")
			if gotHeadless != tc.headless {
				t.Fatalf("contains --headless=new = %v, want %v (args=%v)", gotHeadless, tc.headless, args)
			}
		})
	}
}

func TestSetupProcessTreeKillAndKillProcessTree(t *testing.T) {
	// Nil safety.
	setupProcessTreeKill(nil)
	if err := killProcessTree(nil); err != nil {
		t.Fatalf("expected nil error for killProcessTree(nil), got %v", err)
	}
	if err := killProcessTree(&exec.Cmd{}); err != nil {
		t.Fatalf("expected nil error for killProcessTree(empty cmd), got %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "cmd", "/C", "ping -n 5 127.0.0.1 >NUL")
	} else {
		cmd = exec.CommandContext(ctx, "sleep", "5")
	}

	setupProcessTreeKill(cmd)
	if cmd.Cancel == nil {
		t.Fatal("expected setupProcessTreeKill to set cmd.Cancel")
	}
	if cmd.WaitDelay <= 0 {
		t.Fatal("expected setupProcessTreeKill to set positive cmd.WaitDelay")
	}
	if cmd.SysProcAttr == nil {
		t.Fatal("expected setupProcessTreeKill to initialize cmd.SysProcAttr")
	}

	if err := cmd.Start(); err != nil {
		t.Fatalf("failed to start short-lived child process: %v", err)
	}

	waitCh := make(chan error, 1)
	go func() {
		waitCh <- cmd.Wait()
	}()

	if err := killProcessTree(cmd); err != nil {
		t.Fatalf("killProcessTree failed on running child process: %v", err)
	}

	select {
	case <-waitCh:
	case <-time.After(6 * time.Second):
		t.Fatal("child process did not exit within 6s after killProcessTree")
	}

	// Second call after exit/wait must remain safe.
	if err := killProcessTree(cmd); err != nil {
		t.Fatalf("expected nil error on repeated killProcessTree, got %v", err)
	}
}
