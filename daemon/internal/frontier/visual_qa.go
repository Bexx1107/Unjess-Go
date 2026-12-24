package frontier

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// visualQASem serializes headless screenshot captures so parallel visual_qa/view_image
// tool calls never spawn multiple high-CPU Chrome process trees simultaneously.
var visualQASem = make(chan struct{}, 1)

func acquireVisualQASlot(ctx context.Context) (func(), error) {
	select {
	case visualQASem <- struct{}{}:
		var once sync.Once
		return func() {
			once.Do(func() {
				<-visualQASem
			})
		}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func isVisualQATimeoutOrCancel(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return true
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return true
	}
	return false
}

func visualQAShouldDisableGPU(goos, disableGPUEnv string, forceFallback bool) bool {
	if forceFallback {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(disableGPUEnv)) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	}
	return goos == "linux"
}

func buildVisualQACLIArgs(headlessFlag, profileDir string, width, height int, outPNG, targetURL string, forceDisableGPU bool) []string {
	args := []string{
		headlessFlag,
		"--user-data-dir=" + profileDir,
		"--no-first-run",
		"--no-default-browser-check",
		"--allow-file-access-from-files",
	}
	if visualQAShouldDisableGPU(runtime.GOOS, os.Getenv("UNJESS_HEADLESS_DISABLE_GPU"), forceDisableGPU) {
		args = append(args, "--disable-gpu")
	}
	args = append(args,
		"--no-sandbox",
		"--disable-background-networking",
		"--disable-extensions",
		"--mute-audio",
		"--hide-scrollbars",
		fmt.Sprintf("--window-size=%d,%d", width, height),
		fmt.Sprintf("--screenshot=%s", outPNG),
		targetURL,
	)
	return args
}

type visualQACLIAttempt struct {
	browserPath     string
	headlessFlag    string
	forceDisableGPU bool
}

func buildVisualQACLIAttempts(browsers []string, defaultDisableGPU bool) []visualQACLIAttempt {
	if len(browsers) == 0 {
		return nil
	}
	primary := browsers[0]
	attempts := []visualQACLIAttempt{
		{browserPath: primary, headlessFlag: "--headless=new", forceDisableGPU: false},
	}
	if !defaultDisableGPU {
		// Retry primary once with --disable-gpu only on non-timeout crash or empty screenshot.
		attempts = append(attempts, visualQACLIAttempt{
			browserPath: primary, headlessFlag: "--headless=new", forceDisableGPU: true,
		})
	}
	// Genuine launch/crash fallback to legacy --headless on the primary browser.
	attempts = append(attempts, visualQACLIAttempt{
		browserPath: primary, headlessFlag: "--headless", forceDisableGPU: true,
	})
	// Try at most one alternate browser (e.g. Edge after Chrome) on genuine launch/crash failure.
	if len(browsers) > 1 {
		attempts = append(attempts, visualQACLIAttempt{
			browserPath: browsers[1], headlessFlag: "--headless=new", forceDisableGPU: false,
		})
	}
	return attempts
}

type visualQACLIRunner func(ctx context.Context, attempt visualQACLIAttempt) (out string, err error, hasOutput bool)

func runVisualQACLIAttempts(ctx context.Context, attempts []visualQACLIAttempt, runAttempt visualQACLIRunner) (usedBrowser string, lastOut string, lastErr error) {
	for _, attempt := range attempts {
		if ctx.Err() != nil {
			if lastErr == nil {
				lastErr = ctx.Err()
			}
			break
		}
		out, runErr, hasOutput := runAttempt(ctx, attempt)
		lastOut = out
		lastErr = runErr
		if hasOutput {
			return attempt.browserPath, lastOut, lastErr
		}
		// Never retry after a timeout or context cancellation — retrying doubles CPU burn on a hung page.
		if isVisualQATimeoutOrCancel(runErr) || ctx.Err() != nil {
			break
		}
	}
	return "", lastOut, lastErr
}

func removeTempDirWithRetry(dir string) {
	if dir == "" {
		return
	}
	for i := 0; i < 6; i++ {
		if err := os.RemoveAll(dir); err == nil {
			return
		}
		time.Sleep(time.Duration(i+1) * 50 * time.Millisecond)
	}
	_ = os.RemoveAll(dir)
}

func boundedDuration(ctx context.Context, maxDur time.Duration) (time.Duration, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if deadline, ok := ctx.Deadline(); ok {
		rem := time.Until(deadline)
		if rem <= 0 {
			return 0, context.DeadlineExceeded
		}
		if rem < maxDur {
			return rem, nil
		}
	}
	return maxDur, nil
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func lookupTargetWSURL(ctx context.Context, port int, targetID string) (string, error) {
	client := http.Client{Timeout: 600 * time.Millisecond}
	endpoint := fmt.Sprintf("http://127.0.0.1:%d/json/list", port)
	deadline := time.Now().Add(1500 * time.Millisecond)
	if ctxDL, ok := ctx.Deadline(); ok && ctxDL.Before(deadline) {
		deadline = ctxDL
	}
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if reqErr == nil {
			if resp, err := client.Do(req); err == nil {
				body, _ := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
				_ = resp.Body.Close()
				var targets []struct {
					ID                   string `json:"id"`
					WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
				}
				if json.Unmarshal(body, &targets) == nil {
					for _, t := range targets {
						if t.ID == targetID && t.WebSocketDebuggerURL != "" {
							return t.WebSocketDebuggerURL, nil
						}
					}
				}
			}
		}
		if time.Now().After(deadline) {
			return "", fmt.Errorf("cdp target %s websocket URL not found on port %d", targetID, port)
		}
		if err := sleepWithContext(ctx, 50*time.Millisecond); err != nil {
			return "", err
		}
	}
}

// captureVisualQAViaCDP reuses the singleton headless CDP browser session with a dedicated temporary
// target/tab so screenshots avoid cold-starting Chrome and never hijack the user's active tab.
func captureVisualQAViaCDP(ctx context.Context, targetURL string, width, height int) ([]byte, string, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	session, err := getOrCreateBrowserSession(true)
	if err != nil {
		return nil, "", err
	}

	session.mu.Lock()
	defer session.mu.Unlock()

	if session.closed || session.conn == nil || session.port <= 0 {
		return nil, "", errors.New("cdp browser session is unavailable")
	}

	createTimeout, err := boundedDuration(ctx, 5*time.Second)
	if err != nil {
		return nil, "", err
	}
	createRes, err := session.call("Target.createTarget", map[string]any{"url": "about:blank"}, createTimeout)
	if err != nil {
		return nil, "", fmt.Errorf("Target.createTarget failed: %w", err)
	}
	targetID, _ := createRes["targetId"].(string)
	if targetID == "" {
		return nil, "", errors.New("Target.createTarget returned empty targetId")
	}
	defer func() {
		_, _ = session.call("Target.closeTarget", map[string]any{"targetId": targetID}, 3*time.Second)
	}()

	tabWSURL, err := lookupTargetWSURL(ctx, session.port, targetID)
	if err != nil {
		return nil, "", err
	}

	dialTimeout, err := boundedDuration(ctx, 5*time.Second)
	if err != nil {
		return nil, "", err
	}
	tabConn, err := dialCDP(tabWSURL, dialTimeout)
	if err != nil {
		return nil, "", fmt.Errorf("failed to dial temp tab websocket: %w", err)
	}
	defer func() {
		if tabConn.conn != nil {
			_ = tabConn.conn.Close()
		}
	}()

	if t, err := boundedDuration(ctx, 3*time.Second); err == nil {
		_, _ = tabConn.call("Page.enable", nil, t)
	} else {
		return nil, "", err
	}
	if t, err := boundedDuration(ctx, 3*time.Second); err == nil {
		_, _ = tabConn.call("Runtime.enable", nil, t)
	} else {
		return nil, "", err
	}

	metricsTimeout, err := boundedDuration(ctx, 3*time.Second)
	if err != nil {
		return nil, "", err
	}
	if _, err := tabConn.call("Emulation.setDeviceMetricsOverride", map[string]any{
		"width":             width,
		"height":            height,
		"deviceScaleFactor": 1,
		"mobile":            false,
		"screenWidth":       width,
		"screenHeight":      height,
	}, metricsTimeout); err != nil {
		return nil, "", fmt.Errorf("Emulation.setDeviceMetricsOverride failed: %w", err)
	}

	navTimeout, err := boundedDuration(ctx, 10*time.Second)
	if err != nil {
		return nil, "", err
	}
	navRes, err := tabConn.call("Page.navigate", map[string]any{"url": targetURL}, navTimeout)
	if err != nil {
		return nil, "", fmt.Errorf("Page.navigate failed: %w", err)
	}
	if errText, ok := navRes["errorText"].(string); ok && strings.TrimSpace(errText) != "" {
		return nil, "", fmt.Errorf("Page.navigate error: %s", errText)
	}

	if err := sleepWithContext(ctx, 200*time.Millisecond); err != nil {
		return nil, "", err
	}

	loadDeadline := time.Now().Add(8 * time.Second)
	if ctxDL, ok := ctx.Deadline(); ok && ctxDL.Before(loadDeadline) {
		loadDeadline = ctxDL
	}
	for time.Now().Before(loadDeadline) {
		evalTimeout, bErr := boundedDuration(ctx, 2*time.Second)
		if bErr != nil {
			return nil, "", bErr
		}
		res, evalErr := tabConn.call("Runtime.evaluate", map[string]any{
			"expression":    "document.readyState",
			"returnByValue": true,
		}, evalTimeout)
		if evalErr == nil {
			if rObj, ok := res["result"].(map[string]any); ok {
				if state, ok := rObj["value"].(string); ok && state == "complete" {
					break
				}
			}
		} else if isVisualQATimeoutOrCancel(evalErr) {
			return nil, "", evalErr
		}
		if err := sleepWithContext(ctx, 150*time.Millisecond); err != nil {
			return nil, "", err
		}
	}

	if err := sleepWithContext(ctx, 200*time.Millisecond); err != nil {
		return nil, "", err
	}

	shotTimeout, err := boundedDuration(ctx, 10*time.Second)
	if err != nil {
		return nil, "", err
	}
	ssRes, err := tabConn.call("Page.captureScreenshot", map[string]any{"format": "png"}, shotTimeout)
	if err != nil {
		return nil, "", fmt.Errorf("Page.captureScreenshot failed: %w", err)
	}
	b64Str, _ := ssRes["data"].(string)
	if b64Str == "" {
		return nil, "", errors.New("Page.captureScreenshot returned empty data")
	}
	pngBytes, err := base64.StdEncoding.DecodeString(b64Str)
	if err != nil || len(pngBytes) == 0 {
		return nil, "", fmt.Errorf("invalid screenshot payload from CDP: %w", err)
	}
	return pngBytes, "cdp-tab", nil
}

// IsSupportedImageExtension returns true if the file extension is an image format supported for Vision inspection.
func IsSupportedImageExtension(filePath string) bool {
	ext := strings.ToLower(strings.TrimSpace(filepath.Ext(filePath)))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif", ".bmp":
		return true
	default:
		return false
	}
}

func findAllHeadlessBrowsers() []string {
	var rawCandidates []string

	// Prioritize Chrome/Chromium first (faster headless startup and avoids Windows 11 Edge Startup Boost / WebView2 contention)
	pathNames := []string{"chrome", "google-chrome", "chromium", "chromium-browser", "brave", "msedge"}
	for _, name := range pathNames {
		if p, err := exec.LookPath(name); err == nil {
			rawCandidates = append(rawCandidates, p)
		}
	}

	if runtime.GOOS == "windows" {
		rawCandidates = append(rawCandidates,
			`C:\Program Files\Google\Chrome\Application\chrome.exe`,
			`C:\Program Files (x86)\Google\Chrome\Application\chrome.exe`,
		)
		if localAppData := os.Getenv("LOCALAPPDATA"); localAppData != "" {
			rawCandidates = append(rawCandidates,
				filepath.Join(localAppData, `Google\Chrome\Application\chrome.exe`),
				filepath.Join(localAppData, `BraveSoftware\Brave-Browser\Application\brave.exe`),
			)
		}
		if pf := os.Getenv("ProgramFiles"); pf != "" {
			rawCandidates = append(rawCandidates,
				filepath.Join(pf, `Google\Chrome\Application\chrome.exe`),
				filepath.Join(pf, `BraveSoftware\Brave-Browser\Application\brave.exe`),
			)
		}
		if pfx86 := os.Getenv("ProgramFiles(x86)"); pfx86 != "" {
			rawCandidates = append(rawCandidates,
				filepath.Join(pfx86, `Google\Chrome\Application\chrome.exe`),
			)
		}
		// Fallback to Edge after Chrome/Brave
		rawCandidates = append(rawCandidates,
			`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`,
			`C:\Program Files\Microsoft\Edge\Application\msedge.exe`,
		)
		if localAppData := os.Getenv("LOCALAPPDATA"); localAppData != "" {
			rawCandidates = append(rawCandidates,
				filepath.Join(localAppData, `Microsoft\Edge\Application\msedge.exe`),
			)
		}
		if pf := os.Getenv("ProgramFiles"); pf != "" {
			rawCandidates = append(rawCandidates,
				filepath.Join(pf, `Microsoft\Edge\Application\msedge.exe`),
			)
		}
		if pfx86 := os.Getenv("ProgramFiles(x86)"); pfx86 != "" {
			rawCandidates = append(rawCandidates,
				filepath.Join(pfx86, `Microsoft\Edge\Application\msedge.exe`),
			)
		}
	} else {
		rawCandidates = append(rawCandidates,
			"/usr/bin/google-chrome",
			"/usr/bin/chromium",
			"/usr/bin/chromium-browser",
			"/snap/bin/chromium",
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Brave Browser.app/Contents/MacOS/Brave Browser",
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
		)
	}

	seen := make(map[string]bool)
	var available []string
	for _, c := range rawCandidates {
		norm := strings.ToLower(filepath.Clean(c))
		if seen[norm] {
			continue
		}
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			seen[norm] = true
			available = append(available, c)
		}
	}
	return available
}

func findHeadlessBrowser() string {
	browsers := findAllHeadlessBrowsers()
	if len(browsers) > 0 {
		return browsers[0]
	}
	return ""
}

// resizeImageBilinear downscales src to newW x newH using bilinear interpolation onto an opaque white/dark background.
func resizeImageBilinear(src image.Image, newW, newH int) *image.RGBA {
	b := src.Bounds()
	srcW := b.Dx()
	srcH := b.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, newW, newH))
	if srcW <= 0 || srcH <= 0 || newW <= 0 || newH <= 0 {
		return dst
	}

	xRatio := float64(srcW) / float64(newW)
	yRatio := float64(srcH) / float64(newH)

	for y := 0; y < newH; y++ {
		sy := (float64(y)+0.5)*yRatio - 0.5
		if sy < 0 {
			sy = 0
		}
		y0 := int(sy)
		y1 := y0 + 1
		if y1 >= srcH {
			y1 = srcH - 1
		}
		wy := sy - float64(y0)

		for x := 0; x < newW; x++ {
			sx := (float64(x)+0.5)*xRatio - 0.5
			if sx < 0 {
				sx = 0
			}
			x0 := int(sx)
			x1 := x0 + 1
			if x1 >= srcW {
				x1 = srcW - 1
			}
			wx := sx - float64(x0)

			r00, g00, b00, a00 := src.At(b.Min.X+x0, b.Min.Y+y0).RGBA()
			r10, g10, b10, a10 := src.At(b.Min.X+x1, b.Min.Y+y0).RGBA()
			r01, g01, b01, a01 := src.At(b.Min.X+x0, b.Min.Y+y1).RGBA()
			r11, g11, b11, a11 := src.At(b.Min.X+x1, b.Min.Y+y1).RGBA()

			w00 := (1 - wx) * (1 - wy)
			w10 := wx * (1 - wy)
			w01 := (1 - wx) * wy
			w11 := wx * wy

			rf := (float64(r00)*w00 + float64(r10)*w10 + float64(r01)*w01 + float64(r11)*w11) / 257.0
			gf := (float64(g00)*w00 + float64(g10)*w10 + float64(g01)*w01 + float64(g11)*w11) / 257.0
			bf := (float64(b00)*w00 + float64(b10)*w10 + float64(b01)*w01 + float64(b11)*w11) / 257.0
			af := (float64(a00)*w00 + float64(a10)*w10 + float64(a01)*w01 + float64(a11)*w11) / 257.0

			if af < 255 {
				// Composite translucent pixels over dark neutral background (#111115) for JPEG encoding
				alpha := af / 255.0
				rf = rf*alpha + 17.0*(1.0-alpha)
				gf = gf*alpha + 17.0*(1.0-alpha)
				bf = bf*alpha + 21.0*(1.0-alpha)
			}

			dst.SetRGBA(x, y, color.RGBA{
				R: uint8(clampByte(rf)),
				G: uint8(clampByte(gf)),
				B: uint8(clampByte(bf)),
				A: 255,
			})
		}
	}
	return dst
}

func clampByte(v float64) int {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return int(v + 0.5)
}

// LoadAndOptimizeImageForVision loads an image file from disk, automatically downscales high-resolution
// images (e.g. 4K / 2752x1536 / >450KB) to <= maxDim (default 1568px) JPEG at 85% quality so Vision LLMs
// (Ollama Cloud, Anthropic, Gemini, OpenAI, Qwen) receive compact, fast, standards-compliant base64 payloads.
func LoadAndOptimizeImageForVision(filePath string, maxDim int) (dataURI string, mimeType string, width int, height int, origBytes int, optBytes int, err error) {
	if maxDim <= 0 {
		maxDim = 1568
	}

	rawData, readErr := os.ReadFile(filePath)
	if readErr != nil {
		return "", "", 0, 0, 0, 0, fmt.Errorf("failed to read image file %s: %w", filePath, readErr)
	}
	if len(rawData) == 0 {
		return "", "", 0, 0, 0, 0, fmt.Errorf("image file %s is empty (0 bytes)", filePath)
	}
	origBytes = len(rawData)

	ext := strings.ToLower(filepath.Ext(filePath))
	switch ext {
	case ".png":
		mimeType = "image/png"
	case ".jpg", ".jpeg":
		mimeType = "image/jpeg"
	case ".webp":
		mimeType = "image/webp"
	case ".gif":
		mimeType = "image/gif"
	case ".bmp":
		mimeType = "image/bmp"
	default:
		mimeType = "image/jpeg"
	}

	// Attempt to decode via standard library (supports jpeg, png, gif)
	img, format, decErr := image.Decode(bytes.NewReader(rawData))
	if decErr == nil && img != nil {
		b := img.Bounds()
		w := b.Dx()
		h := b.Dy()
		if w > 0 && h > 0 {
			switch format {
			case "png":
				mimeType = "image/png"
			case "jpeg":
				mimeType = "image/jpeg"
			case "gif":
				mimeType = "image/gif"
			}

			// Downscale or re-encode as compact JPEG if dimensions exceed maxDim or raw size > 450 KB
			if w > maxDim || h > maxDim || origBytes > 450*1024 {
				newW := w
				newH := h
				if w > maxDim || h > maxDim {
					if w >= h {
						newW = maxDim
						newH = int(float64(h) * float64(maxDim) / float64(w))
					} else {
						newH = maxDim
						newW = int(float64(w) * float64(maxDim) / float64(h))
					}
					if newW < 1 {
						newW = 1
					}
					if newH < 1 {
						newH = 1
					}
				}
				resized := resizeImageBilinear(img, newW, newH)
				var jpgBuf bytes.Buffer
				if encErr := jpeg.Encode(&jpgBuf, resized, &jpeg.Options{Quality: 85}); encErr == nil && jpgBuf.Len() > 0 {
					b64 := base64.StdEncoding.EncodeToString(jpgBuf.Bytes())
					return "data:image/jpeg;base64," + b64, "image/jpeg", newW, newH, origBytes, jpgBuf.Len(), nil
				}
				var pngBuf bytes.Buffer
				if encErr := png.Encode(&pngBuf, resized); encErr == nil && pngBuf.Len() > 0 {
					b64 := base64.StdEncoding.EncodeToString(pngBuf.Bytes())
					return "data:image/png;base64," + b64, "image/png", newW, newH, origBytes, pngBuf.Len(), nil
				}
			}

			// Image is already compact and within maxDim
			b64 := base64.StdEncoding.EncodeToString(rawData)
			return fmt.Sprintf("data:%s;base64,%s", mimeType, b64), mimeType, w, h, origBytes, origBytes, nil
		}
	}

	// Fallback for formats not decoded by stdlib (e.g., .webp): return raw base64
	b64 := base64.StdEncoding.EncodeToString(rawData)
	return fmt.Sprintf("data:%s;base64,%s", mimeType, b64), mimeType, 0, 0, origBytes, origBytes, nil
}

// CaptureVisualQA captures a rendered screenshot of a web page or local HTML file via headless browser,
// or loads and optimizes an existing local image file (.png, .jpg, .jpeg, .webp, .gif) directly into Vision input.
func CaptureVisualQA(ctx context.Context, wsPath, targetURLOrFile string, width, height int) (base64DataURI string, metaReport string, err error) {
	if width <= 0 {
		width = 1280
	}
	if height <= 0 {
		height = 800
	}

	// Resolve local path if not an http/https URL
	trimmedTarget := strings.TrimSpace(targetURLOrFile)
	isHTTP := strings.HasPrefix(trimmedTarget, "http://") || strings.HasPrefix(trimmedTarget, "https://")
	var localFullPath string
	if !isHTTP {
		rawLocal := trimmedTarget
		if strings.HasPrefix(rawLocal, "file:///") {
			rawLocal = strings.TrimPrefix(rawLocal, "file:///")
		} else if strings.HasPrefix(rawLocal, "file://") {
			rawLocal = strings.TrimPrefix(rawLocal, "file://")
		}
		if filepath.IsAbs(rawLocal) {
			localFullPath = rawLocal
		} else if wsPath != "" {
			localFullPath = filepath.Join(wsPath, rawLocal)
		} else {
			localFullPath, _ = filepath.Abs(rawLocal)
		}

		// If the target is a local image file (.png, .jpg, .jpeg, .webp, .gif, .bmp), load & optimize it directly!
		if IsSupportedImageExtension(localFullPath) {
			dataURI, mimeType, imgW, imgH, origSz, optSz, loadErr := LoadAndOptimizeImageForVision(localFullPath, 1568)
			if loadErr != nil {
				return "", "", loadErr
			}
			dimInfo := ""
			if imgW > 0 && imgH > 0 {
				dimInfo = fmt.Sprintf(", %dx%d px", imgW, imgH)
			}
			metaReport = fmt.Sprintf("Image loaded from disk and attached to your Vision input (%s%s, %d KB -> %d KB optimized): %s — you can now see and inspect this image directly.",
				mimeType, dimInfo, origSz/1024, optSz/1024, localFullPath)
			return dataURI, metaReport, nil
		}
	}

	targetURL := trimmedTarget
	if !isHTTP && !strings.HasPrefix(targetURL, "file://") {
		if _, statErr := os.Stat(localFullPath); statErr != nil {
			return "", "", fmt.Errorf("target file not found: %s", localFullPath)
		}
		cleanPath := filepath.ToSlash(localFullPath)
		if !strings.HasPrefix(cleanPath, "/") {
			cleanPath = "/" + cleanPath
		}
		targetURL = "file://" + cleanPath
	}

	if isHTTP {
		if err := validateBrowserTargetURL(ctx, targetURL); err != nil {
			return "", "", err
		}
	}

	// Serialize headless screenshots (max 1 concurrent capture) respecting ctx cancellation.
	releaseSlot, err := acquireVisualQASlot(ctx)
	if err != nil {
		return "", "", fmt.Errorf("visual QA cancelled while waiting for browser slot: %w", err)
	}
	defer releaseSlot()

	tmpFile, err := os.CreateTemp("", "unjess_vqa_*.png")
	if err != nil {
		return "", "", fmt.Errorf("failed to create temp file for screenshot: %w", err)
	}
	tmpPNG := tmpFile.Name()
	_ = tmpFile.Close()
	// Remove the pre-created 0-byte file so Chrome/Edge writes a brand-new PNG file cleanly
	_ = os.Remove(tmpPNG)
	defer os.Remove(tmpPNG)

	var usedBrowser string
	var cdpErr error

	// Primary path: reuse the singleton CDP browser session via a dedicated temporary target/tab.
	if pngBytes, viaLabel, err := captureVisualQAViaCDP(ctx, targetURL, width, height); err == nil && len(pngBytes) > 0 {
		if writeErr := os.WriteFile(tmpPNG, pngBytes, 0600); writeErr == nil {
			usedBrowser = viaLabel
		} else {
			cdpErr = fmt.Errorf("failed writing CDP screenshot to temp file: %w", writeErr)
		}
	} else {
		cdpErr = err
	}

	// Do not fall back to spawning a standalone CLI browser if the caller cancelled or the page timed out.
	if usedBrowser == "" && (ctx.Err() != nil || isVisualQATimeoutOrCancel(cdpErr)) {
		return "", "", fmt.Errorf("headless browser screenshot timed out or cancelled: %w", cdpErr)
	}

	// Fallback path: single-browser smart CLI --screenshot= (no blind browsers x flags loop).
	if usedBrowser == "" {
		browsers := findAllHeadlessBrowsers()
		if len(browsers) == 0 {
			if cdpErr != nil {
				return "", "", fmt.Errorf("headless browser (chrome/msedge) not found on system (CDP error: %v)", cdpErr)
			}
			return "", "", fmt.Errorf("headless browser (chrome/msedge) not found on system")
		}

		defaultDisableGPU := visualQAShouldDisableGPU(runtime.GOOS, os.Getenv("UNJESS_HEADLESS_DISABLE_GPU"), false)
		attempts := buildVisualQACLIAttempts(browsers, defaultDisableGPU)
		var lastOut string
		var lastErr error

		usedBrowser, lastOut, lastErr = runVisualQACLIAttempts(ctx, attempts, func(runCtx context.Context, attempt visualQACLIAttempt) (string, error, bool) {
			_ = os.Remove(tmpPNG)
			tmpProfileDir, pErr := os.MkdirTemp("", "unjess_vqa_profile_*")
			if pErr != nil {
				return "", pErr, false
			}
			defer removeTempDirWithRetry(tmpProfileDir)

			captureCtx, cancel := context.WithTimeout(runCtx, 15*time.Second)
			defer cancel()

			args := buildVisualQACLIArgs(attempt.headlessFlag, tmpProfileDir, width, height, tmpPNG, targetURL, attempt.forceDisableGPU)
			cmd := exec.CommandContext(captureCtx, attempt.browserPath, args...)
			setupProcessTreeKill(cmd)
			var outBuf bytes.Buffer
			cmd.Stdout = &outBuf
			cmd.Stderr = &outBuf
			runErr := cmd.Run()
			if errors.Is(captureCtx.Err(), context.DeadlineExceeded) {
				runErr = context.DeadlineExceeded
			} else if errors.Is(captureCtx.Err(), context.Canceled) {
				runErr = context.Canceled
			}

			fi, statErr := os.Stat(tmpPNG)
			hasOutput := statErr == nil && fi.Size() > 0
			return outBuf.String(), runErr, hasOutput
		})

		if usedBrowser == "" {
			if lastErr != nil {
				return "", "", fmt.Errorf("headless browser screenshot failed (%v): %s", lastErr, lastOut)
			}
			return "", "", fmt.Errorf("screenshot file is empty or unreadable (output: %s)", lastOut)
		}
		usedBrowser = filepath.Base(usedBrowser)
	}

	// Optimize captured screenshot PNG via LoadAndOptimizeImageForVision so large viewports (e.g. 1400x2400)
	// are automatically scaled to <= 1568px JPEG for reliable Vision LLM ingestion.
	dataURI, mimeType, imgW, imgH, origSz, optSz, optErr := LoadAndOptimizeImageForVision(tmpPNG, 1568)
	if optErr != nil {
		data, err := os.ReadFile(tmpPNG)
		if err != nil || len(data) == 0 {
			return "", "", fmt.Errorf("failed reading captured screenshot: %v", err)
		}
		b64 := base64.StdEncoding.EncodeToString(data)
		dataURI = "data:image/png;base64," + b64
		metaReport = fmt.Sprintf("Visual QA Screenshot captured: %dx%d (%d KB) via %s for %s — attached to your Vision input for visual inspection.",
			width, height, len(data)/1024, usedBrowser, targetURL)
		return dataURI, metaReport, nil
	}

	metaReport = fmt.Sprintf("Visual QA Screenshot captured and optimized (%s, %dx%d px, %d KB -> %d KB) via %s for %s — attached to your Vision input for visual inspection.",
		mimeType, imgW, imgH, origSz/1024, optSz/1024, usedBrowser, targetURL)

	return dataURI, metaReport, nil
}
