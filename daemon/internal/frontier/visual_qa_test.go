package frontier

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestVisualQAConcurrencySemaphoreAndCancel(t *testing.T) {
	var (
		active    atomic.Int32
		maxActive atomic.Int32
		completed atomic.Int32
		wg        sync.WaitGroup
	)

	// 3 parallel callers must serialize through visualQASem (max 1 active at a time).
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			release, err := acquireVisualQASlot(context.Background())
			if err != nil {
				t.Errorf("unexpected semaphore error: %v", err)
				return
			}
			cur := active.Add(1)
			for {
				prev := maxActive.Load()
				if cur <= prev || maxActive.CompareAndSwap(prev, cur) {
					break
				}
			}
			time.Sleep(40 * time.Millisecond)
			active.Add(-1)
			completed.Add(1)
			release()
		}()
	}
	wg.Wait()

	if maxActive.Load() != 1 {
		t.Fatalf("expected max 1 concurrent visual QA capture, got %d", maxActive.Load())
	}
	if completed.Load() != 3 {
		t.Fatalf("expected all 3 callers to complete, got %d", completed.Load())
	}

	// Verify queued caller respects ctx cancellation while slot is held.
	releaseHeld, err := acquireVisualQASlot(context.Background())
	if err != nil {
		t.Fatalf("failed acquiring slot for cancel test: %v", err)
	}
	defer releaseHeld()

	cancelCtx, cancel := context.WithTimeout(context.Background(), 35*time.Millisecond)
	defer cancel()

	start := time.Now()
	if _, err := acquireVisualQASlot(cancelCtx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded while queued, got %v", err)
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("cancelled waiter blocked too long: %s", elapsed)
	}
}

func TestGetActiveNativeBridgeStalenessAndTimeout(t *testing.T) {
	defer func() {
		_ = RegisterNativeBrowserBridge("", "", 0, "", "")
	}()

	// 1. Disconnected state reports clear reason.
	_ = RegisterNativeBrowserBridge("", "", 0, "", "")
	if _, _, ok, reason := getActiveNativeBridge(); ok || reason != "desktop bridge not connected" {
		t.Fatalf("expected disconnected bridge reason, got ok=%v reason=%q", ok, reason)
	}

	// 2. 30s-old heartbeat must still be considered active (<60s threshold).
	if err := RegisterNativeBrowserBridge("http://127.0.0.1:49999", "tok", 1001, "https://example.com", "Example"); err != nil {
		t.Fatalf("RegisterNativeBrowserBridge failed: %v", err)
	}
	nativeBridge.mu.Lock()
	nativeBridge.lastSeen = time.Now().Add(-30 * time.Second)
	nativeBridge.mu.Unlock()
	if _, _, ok, reason := getActiveNativeBridge(); !ok || reason != "" {
		t.Fatalf("expected 30s-old heartbeat to remain active, got ok=%v reason=%q", ok, reason)
	}

	// 3. 65s-old heartbeat must be treated as stale with a clear reason.
	nativeBridge.mu.Lock()
	nativeBridge.lastSeen = time.Now().Add(-65 * time.Second)
	nativeBridge.mu.Unlock()
	if _, _, ok, reason := getActiveNativeBridge(); ok || !strings.Contains(reason, ">60s") {
		t.Fatalf("expected 65s-old heartbeat to be stale (>60s), got ok=%v reason=%q", ok, reason)
	}

	// 4. Slow-page DeadlineExceeded must NOT wipe nativeBridge.lastSeen.
	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(300 * time.Millisecond):
			w.WriteHeader(http.StatusOK)
		case <-r.Context().Done():
		}
	}))
	defer slowSrv.Close()

	if err := RegisterNativeBrowserBridge(slowSrv.URL, "tok", 2002, "https://slow.local", "Slow"); err != nil {
		t.Fatalf("RegisterNativeBrowserBridge failed: %v", err)
	}
	timeoutCtx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()

	_, handled, _, execErr := executeViaNativeBridge(timeoutCtx, t.TempDir(), BrowserUseOptions{Action: "screenshot"})
	if !handled {
		t.Fatalf("expected slow-page timeout to stay handled (no fallback Chrome spawn), got handled=false")
	}
	if !errors.Is(execErr, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded error, got %v", execErr)
	}
	if _, _, ok, reason := getActiveNativeBridge(); !ok {
		t.Fatalf("expected DeadlineExceeded NOT to wipe lastSeen, got ok=false reason=%q", reason)
	}

	// 5. Genuine transport failure (connection refused) DOES invalidate lastSeen and returns "bridge unreachable".
	deadSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	deadURL := deadSrv.URL
	deadSrv.Close()

	if err := RegisterNativeBrowserBridge(deadURL, "tok", 3003, "", ""); err != nil {
		t.Fatalf("RegisterNativeBrowserBridge failed: %v", err)
	}
	_, handled, reason, execErr := executeViaNativeBridge(context.Background(), t.TempDir(), BrowserUseOptions{Action: "screenshot"})
	if handled || execErr != nil {
		t.Fatalf("expected unreachable bridge to fall back cleanly, got handled=%v err=%v", handled, execErr)
	}
	if reason != "bridge unreachable" {
		t.Fatalf("expected reason 'bridge unreachable', got %q", reason)
	}
	if _, _, ok, _ := getActiveNativeBridge(); ok {
		t.Fatalf("expected genuine transport failure to invalidate lastSeen")
	}
}

func TestBuildVisualQACLIArgsGPUFlags(t *testing.T) {
	// Cross-platform policy checks.
	if visualQAShouldDisableGPU("windows", "", false) {
		t.Fatalf("expected Windows desktop default to omit --disable-gpu")
	}
	if visualQAShouldDisableGPU("darwin", "", false) {
		t.Fatalf("expected macOS desktop default to omit --disable-gpu")
	}
	if !visualQAShouldDisableGPU("linux", "", false) {
		t.Fatalf("expected Linux default to include --disable-gpu")
	}
	if !visualQAShouldDisableGPU("windows", "1", false) {
		t.Fatalf("expected UNJESS_HEADLESS_DISABLE_GPU=1 to enable --disable-gpu on Windows")
	}
	if !visualQAShouldDisableGPU("darwin", "", true) {
		t.Fatalf("expected forceFallback=true to enable --disable-gpu on macOS")
	}

	// Direct buildVisualQACLIArgs checks using t.Setenv.
	t.Setenv("UNJESS_HEADLESS_DISABLE_GPU", "")
	argsDefault := buildVisualQACLIArgs("--headless=new", "C:\\tmp\\prof", 1280, 800, "C:\\tmp\\out.png", "http://127.0.0.1:8080", false)
	hasGPUFlag := slices.Contains(argsDefault, "--disable-gpu")
	if (runtime.GOOS == "windows" || runtime.GOOS == "darwin") && hasGPUFlag {
		t.Fatalf("expected buildVisualQACLIArgs to omit --disable-gpu on %s by default, got %v", runtime.GOOS, argsDefault)
	}
	if runtime.GOOS == "linux" && !hasGPUFlag {
		t.Fatalf("expected buildVisualQACLIArgs to include --disable-gpu on linux by default, got %v", argsDefault)
	}

	t.Setenv("UNJESS_HEADLESS_DISABLE_GPU", "1")
	argsEnv := buildVisualQACLIArgs("--headless=new", "/tmp/prof", 1280, 800, "/tmp/out.png", "http://127.0.0.1:8080", false)
	if !slices.Contains(argsEnv, "--disable-gpu") {
		t.Fatalf("expected UNJESS_HEADLESS_DISABLE_GPU=1 to add --disable-gpu, got %v", argsEnv)
	}

	t.Setenv("UNJESS_HEADLESS_DISABLE_GPU", "0")
	argsFallback := buildVisualQACLIArgs("--headless=new", "/tmp/prof", 1280, 800, "/tmp/out.png", "http://127.0.0.1:8080", true)
	if !slices.Contains(argsFallback, "--disable-gpu") {
		t.Fatalf("expected forceDisableGPU=true to add --disable-gpu, got %v", argsFallback)
	}
}

func TestBridgeFallbackNoticeFormattingAndEngineNative(t *testing.T) {
	defer func() {
		_ = RegisterNativeBrowserBridge("", "", 0, "", "")
	}()

	notice := formatBridgeFallbackNotice("heartbeat stale (>60s)", true)
	if !strings.Contains(notice, "heartbeat stale (>60s)") {
		t.Fatalf("expected notice to include reason, got %q", notice)
	}
	if !strings.Contains(notice, "standalone headless Chrome") {
		t.Fatalf("expected notice to explain standalone headless Chrome, got %q", notice)
	}
	if !strings.Contains(notice, `action="close"`) {
		t.Fatalf("expected notice to mention auto-close / action=\"close\", got %q", notice)
	}

	res := &BrowserUseResult{
		ActionSummary: "Navigated to http://127.0.0.1:3000",
	}
	buildFormattedState(res)
	applyFallbackNotice(res, notice)

	if !strings.HasPrefix(res.ActionSummary, notice) {
		t.Fatalf("expected ActionSummary to start with fallback notice, got %q", res.ActionSummary)
	}
	if !strings.HasPrefix(res.FormattedState, notice) {
		t.Fatalf("expected FormattedState to start with fallback notice, got %q", res.FormattedState)
	}
	// Applying twice must be idempotent.
	applyFallbackNotice(res, notice)
	if strings.Count(res.ActionSummary, "[Fallback:") != 1 {
		t.Fatalf("expected single fallback notice in ActionSummary, got %q", res.ActionSummary)
	}

	// Verify ExecuteBrowserUse with engine="native" surfaces the descriptive fallback reason.
	_ = RegisterNativeBrowserBridge("", "", 0, "", "")
	_, err := ExecuteBrowserUse(context.Background(), t.TempDir(), BrowserUseOptions{
		Action: "screenshot",
		Engine: "native",
	})
	if err == nil || !strings.Contains(err.Error(), "desktop bridge not connected") {
		t.Fatalf("expected engine=native error to include descriptive reason, got %v", err)
	}
}

func TestVisualQACLIRetryGuard(t *testing.T) {
	browsers := []string{"chrome.exe", "msedge.exe", "brave.exe"}
	attempts := buildVisualQACLIAttempts(browsers, false)
	if len(attempts) != 4 {
		t.Fatalf("expected targeted 4-attempt plan (not full 3x2 matrix), got %d: %+v", len(attempts), attempts)
	}
	if attempts[0].browserPath != "chrome.exe" || attempts[0].headlessFlag != "--headless=new" || attempts[0].forceDisableGPU {
		t.Fatalf("unexpected primary attempt: %+v", attempts[0])
	}

	// 1. Timeout (context.DeadlineExceeded) must NOT retry into a second browser/flag spawn.
	timeoutCalls := 0
	used, _, err := runVisualQACLIAttempts(context.Background(), attempts, func(ctx context.Context, a visualQACLIAttempt) (string, error, bool) {
		timeoutCalls++
		return "timed out", context.DeadlineExceeded, false
	})
	if timeoutCalls != 1 {
		t.Fatalf("expected DeadlineExceeded to stop after 1 attempt, got %d", timeoutCalls)
	}
	if used != "" || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("unexpected result on timeout: used=%q err=%v", used, err)
	}

	// 2. Non-timeout crash falls back cleanly and stops once output is produced.
	crashCalls := 0
	used, _, err = runVisualQACLIAttempts(context.Background(), attempts, func(ctx context.Context, a visualQACLIAttempt) (string, error, bool) {
		crashCalls++
		if crashCalls == 1 {
			return "gpu process crashed", errors.New("exit status 1"), false
		}
		return "", nil, true
	})
	if crashCalls != 2 {
		t.Fatalf("expected non-timeout crash to retry once and succeed, got %d calls", crashCalls)
	}
	if used != "chrome.exe" || err != nil {
		t.Fatalf("expected fallback success on chrome.exe, got used=%q err=%v", used, err)
	}
}
