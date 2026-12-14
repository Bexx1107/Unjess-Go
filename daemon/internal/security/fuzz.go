package security

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// -----------------------------------------------------------------------------
// Pillar 3: #18 LLM-Guided Smart Fuzzing & Microsecond Concurrency Race Tester
// -----------------------------------------------------------------------------

type smartPayload struct {
	Category string
	Payload  string
	IsHeader bool
}

var defaultSmartPayloads = []smartPayload{
	// SQLi / NoSQLi
	{Category: "SQLi / NoSQLi", Payload: "' OR '1'='1' --"},
	{Category: "SQLi / NoSQLi", Payload: "1; DROP TABLE users; --"},
	{Category: "SQLi / NoSQLi", Payload: `{"$gt": ""}`},
	{Category: "SQLi / NoSQLi", Payload: `{"$ne": null}`},
	{Category: "SQLi / NoSQLi", Payload: "admin'--"},

	// Path Traversal
	{Category: "Path Traversal", Payload: "../../../../etc/passwd"},
	{Category: "Path Traversal", Payload: "..\\..\\..\\Windows\\win.ini"},
	{Category: "Path Traversal", Payload: "%2e%2e%2f%2e%2e%2fetc%2fpasswd"},
	{Category: "Path Traversal", Payload: "....//....//etc/passwd"},

	// Prototype Pollution / JSON Edge Cases
	{Category: "Prototype Pollution", Payload: `{"__proto__":{"isAdmin":true}}`},
	{Category: "Prototype Pollution", Payload: `{"constructor":{"prototype":{"admin":true}}}`},
	{Category: "Numeric Overflow", Payload: `{"id": -1, "amount": -99999999}`},
	{Category: "Numeric Overflow", Payload: `{"overflow": 999999999999999999999999999999}`},

	// Unicode Homoglyphs & Null Byte
	{Category: "Unicode / Null Byte", Payload: "admin\u0000"},
	{Category: "Unicode Homoglyph", Payload: "аdmin"}, // Cyrillic 'а' (U+0430)
	{Category: "Unicode / Null Byte", Payload: "%00admin"},
	{Category: "Bidi Override", Payload: "\u202Ereversed"},

	// Header Bypasses
	{Category: "Header Bypass", Payload: "X-Forwarded-For: 127.0.0.1", IsHeader: true},
	{Category: "Header Bypass", Payload: "X-Real-IP: 127.0.0.1", IsHeader: true},
	{Category: "Header Bypass", Payload: "X-Original-URL: /admin", IsHeader: true},
	{Category: "Header Bypass", Payload: "Authorization: Bearer eyJhbGciOiJub25lIn0.eyJyb2xlIjoiYWRtaW4ifQ.", IsHeader: true},
	{Category: "Header Bypass", Payload: "X-Admin: true", IsHeader: true},
}

// RunSmartFuzz executes a dual-phase assessment:
// 1. A microsecond-burst concurrency race test using barrier synchronization to uncover race conditions,
// 2. An adversarial payload injection test verifying input sanitization against SQLi, Path Traversal, and Header Bypasses.
func RunSmartFuzz(ctx context.Context, targetURL string, method string, concurrency int, customPayloads []string) (map[string]any, string, error) {
	if targetURL == "" {
		return nil, "", fmt.Errorf("targetURL cannot be empty")
	}
	if method == "" {
		method = "GET"
	}
	method = strings.ToUpper(method)

	if concurrency <= 0 {
		concurrency = 25
	} else if concurrency > 100 {
		concurrency = 100
	}

	parsedURL, err := url.Parse(targetURL)
	if err != nil {
		return nil, "", fmt.Errorf("invalid target URL: %w", err)
	}

	transport := &http.Transport{
		MaxIdleConns:        100,
		MaxIdleConnsPerHost: 100,
		IdleConnTimeout:     30 * time.Second,
	}
	httpClient := &http.Client{
		Transport: transport,
		Timeout:   10 * time.Second,
	}

	// -------------------------------------------------------------
	// Phase A: Microsecond Race Condition Burst
	// -------------------------------------------------------------
	type burstSample struct {
		statusCode    int
		contentLength int64
		duration      time.Duration
		err           error
	}

	samples := make([]burstSample, concurrency)
	startGate := make(chan struct{})
	var readyWg sync.WaitGroup
	var doneWg sync.WaitGroup

	readyWg.Add(concurrency)
	doneWg.Add(concurrency)

	for i := 0; i < concurrency; i++ {
		go func(idx int) {
			readyWg.Done() // Signal ready at barrier
			<-startGate    // Barrier release: fire all at the exact same microsecond!

			req, reqErr := http.NewRequestWithContext(ctx, method, targetURL, nil)
			if reqErr != nil {
				samples[idx] = burstSample{err: reqErr}
				doneWg.Done()
				return
			}

			t0 := time.Now()
			resp, respErr := httpClient.Do(req)
			dur := time.Since(t0)

			if respErr != nil {
				samples[idx] = burstSample{duration: dur, err: respErr}
			} else {
				var bodyLen int64
				if resp.Body != nil {
					b, _ := io.ReadAll(resp.Body)
					bodyLen = int64(len(b))
					resp.Body.Close()
				}
				samples[idx] = burstSample{
					statusCode:    resp.StatusCode,
					contentLength: bodyLen,
					duration:      dur,
				}
			}
			doneWg.Done()
		}(i)
	}

	readyWg.Wait()   // Guarantee all goroutines are ready and blocked on startGate
	close(startGate) // Release barrier!
	doneWg.Wait()    // Wait for all to finish

	// Analyze Burst Statistics
	statusCounts := make(map[string]int)
	var durations []time.Duration
	lengthSet := make(map[int64]int)
	serverErrors := 0
	clientErrors := 0
	successCount := 0
	connErrors := 0

	for _, s := range samples {
		if s.err != nil {
			connErrors++
			statusCounts["error"]++
			continue
		}
		durations = append(durations, s.duration)
		scGroup := fmt.Sprintf("%dxx", s.statusCode/100)
		statusCounts[scGroup]++

		if s.statusCode >= 200 && s.statusCode < 300 {
			successCount++
			lengthSet[s.contentLength]++
		} else if s.statusCode >= 400 && s.statusCode < 500 {
			clientErrors++
		} else if s.statusCode >= 500 {
			serverErrors++
		}
	}

	// Calculate P95 latency
	var p95Latency float64
	if len(durations) > 0 {
		sort.Slice(durations, func(i, j int) bool {
			return durations[i] < durations[j]
		})
		p95Idx := int(float64(len(durations)) * 0.95)
		if p95Idx >= len(durations) {
			p95Idx = len(durations) - 1
		}
		p95Latency = float64(durations[p95Idx].Microseconds()) / 1000.0 // in ms
	}

	// Race condition heuristic: varying response lengths on identical successful requests,
	// or unexpected 5xx crashes during concurrent access
	raceSuspected := len(lengthSet) > 1 || (serverErrors > 0 && successCount > 0)

	// -------------------------------------------------------------
	// Phase B: Smart Adversarial Payload Fuzzing
	// -------------------------------------------------------------
	var payloadsToTest []smartPayload
	if len(customPayloads) > 0 {
		for _, cp := range customPayloads {
			isHdr := strings.Contains(cp, ": ")
			payloadsToTest = append(payloadsToTest, smartPayload{
				Category: "Custom",
				Payload:  cp,
				IsHeader: isHdr,
			})
		}
	} else {
		payloadsToTest = defaultSmartPayloads
	}

	type payloadFinding struct {
		Category       string `json:"category"`
		Payload        string `json:"payload"`
		StatusCode     int    `json:"status_code"`
		Flagged        bool   `json:"flagged"`
		Vulnerability  string `json:"vulnerability,omitempty"`
		ResponseSample string `json:"response_sample,omitempty"`
	}

	var payloadResults []payloadFinding

	for _, p := range payloadsToTest {
		select {
		case <-ctx.Done():
			break
		default:
		}

		var req *http.Request
		var reqErr error

		if p.IsHeader {
			parts := strings.SplitN(p.Payload, ": ", 2)
			req, reqErr = http.NewRequestWithContext(ctx, method, targetURL, nil)
			if reqErr == nil && len(parts) == 2 {
				req.Header.Set(parts[0], parts[1])
			}
		} else if method == "POST" || method == "PUT" || method == "PATCH" {
			bodyData := p.Payload
			if !strings.HasPrefix(p.Payload, "{") {
				jsonBytes, _ := json.Marshal(map[string]string{"input": p.Payload})
				bodyData = string(jsonBytes)
			}
			req, reqErr = http.NewRequestWithContext(ctx, method, targetURL, bytes.NewBufferString(bodyData))
			if reqErr == nil {
				req.Header.Set("Content-Type", "application/json")
			}
		} else {
			// Query parameter fuzzing for GET / HEAD
			qURL := *parsedURL
			q := qURL.Query()
			q.Set("fuzz", p.Payload)
			qURL.RawQuery = q.Encode()
			req, reqErr = http.NewRequestWithContext(ctx, method, qURL.String(), nil)
		}

		if reqErr != nil {
			continue
		}

		resp, respErr := httpClient.Do(req)
		if respErr != nil {
			payloadResults = append(payloadResults, payloadFinding{
				Category:   p.Category,
				Payload:    p.Payload,
				StatusCode: 0,
				Flagged:    false,
			})
			continue
		}

		bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		bodyStr := string(bodyBytes)

		// Vulnerability signature matching
		flagged := false
		vulnNote := ""

		if resp.StatusCode == 500 {
			flagged = true
			vulnNote = "HTTP 500 Internal Server Error (Unhandled exception or crash)"
		} else if strings.Contains(bodyStr, "syntax error") || strings.Contains(bodyStr, "sqlite3.") ||
			strings.Contains(bodyStr, "pg_query") || strings.Contains(bodyStr, "mysql_") {
			flagged = true
			vulnNote = "Potential SQL Injection (SQL error message reflected in body)"
		} else if strings.Contains(bodyStr, "root:") || strings.Contains(bodyStr, "[extensions]") ||
			strings.Contains(bodyStr, "[fonts]") {
			flagged = true
			vulnNote = "Path Traversal (System file disclosure signature detected)"
		} else if p.IsHeader && resp.StatusCode == 200 {
			// Header bypass succeeded with 200 OK
			flagged = true
			vulnNote = "Potential Header Authentication Bypass (200 OK with spoofed header)"
		}

		sample := bodyStr
		if len(sample) > 120 {
			sample = sample[:120] + "..."
		}

		payloadResults = append(payloadResults, payloadFinding{
			Category:       p.Category,
			Payload:        p.Payload,
			StatusCode:     resp.StatusCode,
			Flagged:        flagged,
			Vulnerability:  vulnNote,
			ResponseSample: sample,
		})
	}

	resultMap := map[string]any{
		"target_url": targetURL,
		"method":     method,
		"concurrency": map[string]any{
			"workers":                 concurrency,
			"success_2xx":             successCount,
			"client_errors_4xx":       clientErrors,
			"server_errors_5xx":       serverErrors,
			"connection_errors":       connErrors,
			"status_distribution":     statusCounts,
			"p95_latency_ms":          p95Latency,
			"distinct_length_count":   len(lengthSet),
			"race_condition_detected": raceSuspected,
		},
		"payload_results": payloadResults,
	}

	// Generate Markdown report
	var sb strings.Builder
	sb.WriteString("<smart_fuzz_report>\n")
	sb.WriteString("# Smart Fuzzing & Microsecond Concurrency Race Report\n\n")
	sb.WriteString(fmt.Sprintf("- **Target URL:** `%s`\n", targetURL))
	sb.WriteString(fmt.Sprintf("- **Method:** `%s`\n", method))
	sb.WriteString(fmt.Sprintf("- **Microsecond Barrier Concurrency:** %d simultaneous requests\n\n", concurrency))

	sb.WriteString("## Concurrency Race Condition Burst\n\n")
	sb.WriteString(fmt.Sprintf("- **2xx Successes:** %d\n", successCount))
	sb.WriteString(fmt.Sprintf("- **4xx Client Errors:** %d\n", clientErrors))
	sb.WriteString(fmt.Sprintf("- **5xx Server Errors (Crashes):** %d\n", serverErrors))
	sb.WriteString(fmt.Sprintf("- **Connection Errors:** %d\n", connErrors))
	sb.WriteString(fmt.Sprintf("- **P95 Latency:** %.2f ms\n", p95Latency))
	if raceSuspected {
		sb.WriteString("- **Race Condition Assessment:** [WARN] **SUSPECTED** (Inconsistent response lengths or status codes observed under simultaneous execution)\n\n")
	} else {
		sb.WriteString("- **Race Condition Assessment:** [PASS] **STABLE** (Deterministic responses across all simultaneous threads)\n\n")
	}

	sb.WriteString("## Smart Adversarial Payload Fuzzing\n\n")
	sb.WriteString("| Category | Payload | Status | Flagged | Note |\n")
	sb.WriteString("|----------|---------|--------|---------|------|\n")
	for _, pr := range payloadResults {
		flagStr := "No"
		if pr.Flagged {
			flagStr = "[WARN] **YES**"
		}
		sb.WriteString(fmt.Sprintf("| %s | `%s` | %d | %s | %s |\n",
			pr.Category, pr.Payload, pr.StatusCode, flagStr, pr.Vulnerability))
	}
	sb.WriteString("\n")

	sb.WriteString("</smart_fuzz_report>")

	return resultMap, sb.String(), nil
}
