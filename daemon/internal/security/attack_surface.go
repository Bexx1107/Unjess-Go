package security

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// -----------------------------------------------------------------------------
// Pillar 1: #19 Shadow API & Hidden Route Discovery
// -----------------------------------------------------------------------------

var sensitivePathKeywords = []string{
	"/debug", "/pprof", "/admin", "/internal", "/unsafe", "/eval",
	"/test/exec", "/system/status", "/actuator", "/metrics", "/env",
}

var authKeywordsRegex = regexp.MustCompile(`(?i)(auth|jwt|token|bearer|protect|session|permission|apikey|role|authorized|login|guard|middleware)`)

var corsWildcardRegex = regexp.MustCompile(`(?i)(Access-Control-Allow-Origin["']?\s*[:=,]\s*["']\*["']|allow_origins\s*=\s*\[\s*["']\*["']\s*\]|cors\.(?:Default|AllowAll)\(\)|origin:\s*["']\*["'])`)

var spoofableHeadersRegex = regexp.MustCompile(`(?i)["'](X-Forwarded-For|X-Real-IP|X-Admin|X-Original-URL|X-Custom-Auth)["']`)

// ScanAttackSurface walks all source files in wsPath and detects HTTP routes,
// handlers, WebSocket endpoints, middleware, and flags security-sensitive patterns.
func ScanAttackSurface(wsPath string) (map[string]any, string, error) {
	var routes []RouteInfo
	var securityFlags []SecurityFlag

	// Track OWASP defensive headers across all scanned server/middleware files
	var (
		hasCSP                 bool
		hasXContentTypeOptions bool
		hasHSTS                bool
		hasXFrameOptions       bool
		hasReferrerPolicy      bool
		hasPermissionsPolicy   bool
		serverFilesFound       []string
		leakyHeadersFound      = make(map[string]bool)
	)

	// Regexes for routes across Go, JS/TS, Python, Rust
	goHandleFuncRegex := regexp.MustCompile(`(?i)\b(?:http|mux|r|router|api|server|e|app)\.(HandleFunc|Handle)\(\s*["']([^"']+)["']`)
	goMethodsRegex := regexp.MustCompile(`(?i)\b(?:r|router|api|e|app|v1|v2|grp|group)\.(GET|POST|PUT|DELETE|PATCH|OPTIONS|HEAD)\(\s*["']([^"']+)["']`)
	goHttpDirectRegex := regexp.MustCompile(`(?i)\bhttp\.(Get|Post|Put|Delete)\(\s*["']([^"']+)["']`)

	jsRouteRegex := regexp.MustCompile(`(?i)\b(?:app|router|server|api|fastify)\.(get|post|put|delete|patch|options|head|all)\(\s*["']([^"']+)["']`)
	jsNextRouteRegex := regexp.MustCompile(`(?i)\bexport\s+(?:async\s+)?function\s+(GET|POST|PUT|DELETE|PATCH|OPTIONS|HEAD)\b`)

	pyRouteRegex := regexp.MustCompile(`(?i)@(?:app|api|router|blueprint)\.(route|get|post|put|delete|patch)\(\s*["']([^"']+)["']`)
	pyMethodsAttrRegex := regexp.MustCompile(`(?i)methods\s*=\s*\[([^\]]+)\]`)
	pyWsRegex := regexp.MustCompile(`(?i)@(?:app|router)\.websocket\(\s*["']([^"']+)["']`)

	rsRouteRegex := regexp.MustCompile(`(?i)\.route\(\s*["']([^"']+)["']\s*,\s*(?:web::)?(get|post|put|delete|patch)`)
	rsMacroRegex := regexp.MustCompile(`(?i)#\[(get|post|put|delete|patch)\(\s*["']([^"']+)["']\)\]`)

	err := filepath.WalkDir(wsPath, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if shouldSkipDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if !isSupportedSourceFile(path) {
			return nil
		}

		contentBytes, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		contentStr := string(contentBytes)
		contentLower := strings.ToLower(contentStr)
		lines := strings.Split(contentStr, "\n")
		relFile := relativeOrClean(wsPath, path)
		ext := strings.ToLower(filepath.Ext(path))

		fileHasRoutes := false
		fileHasHttpIndicators := false

		// Check if this file contains HTTP server/middleware/handler indicators
		if strings.Contains(contentStr, "http.ResponseWriter") ||
			strings.Contains(contentStr, ".Header().") ||
			strings.Contains(contentStr, "res.setHeader") ||
			strings.Contains(contentStr, "res.set(") ||
			strings.Contains(contentStr, "res.header") ||
			strings.Contains(contentStr, "c.Header(") ||
			strings.Contains(contentStr, "c.Response().Header()") ||
			strings.Contains(contentStr, "app.use(") ||
			strings.Contains(contentStr, "express()") ||
			strings.Contains(contentStr, "FastAPI(") ||
			strings.Contains(contentStr, "Flask(") {
			fileHasHttpIndicators = true
		}

		// Track OWASP defensive headers in HTTP files
		if strings.Contains(contentLower, "content-security-policy") || strings.Contains(contentLower, "helmet.contentsecuritypolicy") {
			hasCSP = true
		}
		if strings.Contains(contentLower, "x-content-type-options") && strings.Contains(contentLower, "nosniff") {
			hasXContentTypeOptions = true
		}
		if strings.Contains(contentLower, "strict-transport-security") || (strings.Contains(contentLower, "hsts") && !strings.Contains(contentLower, "thsts")) {
			hasHSTS = true
		}
		if strings.Contains(contentLower, "x-frame-options") && (strings.Contains(contentLower, "deny") || strings.Contains(contentLower, "sameorigin")) {
			hasXFrameOptions = true
		}
		if strings.Contains(contentLower, "referrer-policy") {
			hasReferrerPolicy = true
		}
		if strings.Contains(contentLower, "permissions-policy") || strings.Contains(contentLower, "feature-policy") {
			hasPermissionsPolicy = true
		}

		for idx, line := range lines {
			lineNum := idx + 1
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "#") {
				continue
			}

			// 1. Check Security Flags on any line
			if corsWildcardRegex.MatchString(trimmed) {
				securityFlags = append(securityFlags, SecurityFlag{
					Kind:     "CORS_WILDCARD",
					File:     relFile,
					Line:     lineNum,
					Detail:   "Wildcard Access-Control-Allow-Origin: * allows untrusted cross-origin access",
					Snippet:  trimmed,
					Severity: "HIGH",
				})
			}
			if match := spoofableHeadersRegex.FindStringSubmatch(trimmed); len(match) > 1 {
				securityFlags = append(securityFlags, SecurityFlag{
					Kind:     "SPOOFABLE_HEADER",
					File:     relFile,
					Line:     lineNum,
					Detail:   fmt.Sprintf("Referencing potentially spoofable header '%s' without upstream proxy verification", match[1]),
					Snippet:  trimmed,
					Severity: "MEDIUM",
				})
			}

			trimmedLower := strings.ToLower(trimmed)

			// OWASP Leaky Headers / Information Disclosure
			if strings.Contains(trimmedLower, "x-powered-by") &&
				!strings.Contains(trimmedLower, "disable") &&
				!strings.Contains(trimmedLower, "remove") &&
				!strings.Contains(trimmedLower, "del") {
				securityFlags = append(securityFlags, SecurityFlag{
					Kind:     "OWASP_HEADER_RISK",
					File:     relFile,
					Line:     lineNum,
					Detail:   "Information disclosure: Leaking backend technology stack via X-Powered-By header (OWASP Secure Headers Project)",
					Snippet:  trimmed,
					Severity: "LOW",
				})
				leakyHeadersFound["X-Powered-By"] = true
			}
			if strings.Contains(trimmedLower, "x-aspnet-version") || strings.Contains(trimmedLower, "x-aspnetmvc-version") {
				securityFlags = append(securityFlags, SecurityFlag{
					Kind:     "OWASP_HEADER_RISK",
					File:     relFile,
					Line:     lineNum,
					Detail:   "Information disclosure: Leaking ASP.NET runtime version via X-AspNet-Version header",
					Snippet:  trimmed,
					Severity: "LOW",
				})
				leakyHeadersFound["X-AspNet-Version"] = true
			}
			if (strings.Contains(trimmed, `.Set("Server"`) || strings.Contains(trimmed, `setHeader("Server"`) || strings.Contains(trimmed, `header("Server"`)) && !strings.Contains(trimmedLower, `""`) {
				securityFlags = append(securityFlags, SecurityFlag{
					Kind:     "OWASP_HEADER_RISK",
					File:     relFile,
					Line:     lineNum,
					Detail:   "Information disclosure: Revealing detailed server/proxy version in Server response header banner",
					Snippet:  trimmed,
					Severity: "LOW",
				})
				leakyHeadersFound["Server"] = true
			}

			// Insecure CSP
			if strings.Contains(trimmedLower, "content-security-policy") &&
				(strings.Contains(trimmed, "unsafe-inline") || strings.Contains(trimmed, "unsafe-eval")) {
				securityFlags = append(securityFlags, SecurityFlag{
					Kind:     "OWASP_HEADER_RISK",
					File:     relFile,
					Line:     lineNum,
					Detail:   "Insecure Content-Security-Policy: allowing 'unsafe-inline' or 'unsafe-eval' enables Cross-Site Scripting (XSS) bypasses",
					Snippet:  trimmed,
					Severity: "HIGH",
				})
			}

			// Insecure CORS credentials with wildcard
			if strings.Contains(trimmedLower, "access-control-allow-credentials") && strings.Contains(trimmedLower, "true") {
				if strings.Contains(contentStr, "Access-Control-Allow-Origin") && (strings.Contains(contentStr, `*`) || corsWildcardRegex.MatchString(contentStr)) {
					securityFlags = append(securityFlags, SecurityFlag{
						Kind:     "OWASP_HEADER_RISK",
						File:     relFile,
						Line:     lineNum,
						Detail:   "Insecure CORS: Access-Control-Allow-Credentials: true combined with wildcard origin exposes authenticated sessions to CSRF/data leakage",
						Snippet:  trimmed,
						Severity: "HIGH",
					})
				}
			}

			// Context window for auth check (surrounding lines)
			startCtx := idx - 2
			if startCtx < 0 {
				startCtx = 0
			}
			endCtx := idx + 3
			if endCtx > len(lines) {
				endCtx = len(lines)
			}
			contextBlock := strings.Join(lines[startCtx:endCtx], " ")
			hasAuth := authKeywordsRegex.MatchString(contextBlock)

			// Helper to evaluate route
			evaluateRoute := func(method, routePath, framework string) {
				fileHasRoutes = true
				method = strings.ToUpper(method)
				isSensitive := false
				for _, kw := range sensitivePathKeywords {
					if strings.Contains(strings.ToLower(routePath), kw) {
						isSensitive = true
						break
					}
				}

				var warnings []string
				if isSensitive {
					warnings = append(warnings, fmt.Sprintf("Sensitive/administrative endpoint detected: %s", routePath))
				}
				// Flag missing auth on state-mutating methods
				isMutating := method == "POST" || method == "PUT" || method == "DELETE" || method == "PATCH"
				if isMutating && !hasAuth {
					warnings = append(warnings, fmt.Sprintf("Missing authentication indicator on mutating HTTP %s route", method))
				}

				routes = append(routes, RouteInfo{
					Method:        method,
					Path:          routePath,
					File:          relFile,
					Line:          lineNum,
					Framework:     framework,
					AuthIndicated: hasAuth,
					IsSensitive:   isSensitive,
					Warnings:      warnings,
				})
			}

			// 2. Go route matching
			if ext == ".go" {
				if m := goMethodsRegex.FindStringSubmatch(trimmed); len(m) > 2 {
					evaluateRoute(m[1], m[2], "Go")
				} else if m := goHandleFuncRegex.FindStringSubmatch(trimmed); len(m) > 2 {
					evaluateRoute("ALL", m[2], "Go")
				} else if m := goHttpDirectRegex.FindStringSubmatch(trimmed); len(m) > 2 {
					evaluateRoute(m[1], m[2], "Go")
				}
			}

			// 3. JS / TS route matching
			if ext == ".js" || ext == ".ts" || ext == ".jsx" || ext == ".tsx" {
				if m := jsRouteRegex.FindStringSubmatch(trimmed); len(m) > 2 {
					evaluateRoute(m[1], m[2], "Express/Node")
				} else if m := jsNextRouteRegex.FindStringSubmatch(trimmed); len(m) > 1 {
					routePath := "/" + relFile
					evaluateRoute(m[1], routePath, "Next.js App Route")
				}
			}

			// 4. Python route matching
			if ext == ".py" {
				if m := pyRouteRegex.FindStringSubmatch(trimmed); len(m) > 2 {
					method := strings.ToUpper(m[1])
					routePath := m[2]
					if method == "ROUTE" {
						if sub := pyMethodsAttrRegex.FindStringSubmatch(trimmed); len(sub) > 1 {
							method = strings.Trim(strings.ToUpper(strings.ReplaceAll(sub[1], "'", "")), ` "`)
						} else {
							method = "GET"
						}
					}
					evaluateRoute(method, routePath, "Flask/FastAPI")
				} else if m := pyWsRegex.FindStringSubmatch(trimmed); len(m) > 1 {
					evaluateRoute("WS", m[1], "FastAPI WebSocket")
				}
			}

			// 5. Rust route matching
			if ext == ".rs" {
				if m := rsRouteRegex.FindStringSubmatch(trimmed); len(m) > 2 {
					evaluateRoute(m[2], m[1], "Actix/Axum")
				} else if m := rsMacroRegex.FindStringSubmatch(trimmed); len(m) > 2 {
					evaluateRoute(m[1], m[2], "Actix-Web")
				}
			}
		}

		if fileHasRoutes || fileHasHttpIndicators {
			serverFilesFound = append(serverFilesFound, relFile)
		}

		return nil
	})

	if err != nil {
		return nil, "", err
	}

	// OWASP Secure Headers Audit (OWASP/secure-headers-project)
	isServerProject := len(routes) > 0 || len(serverFilesFound) > 0
	defensiveHeaders := []struct {
		Name    string
		Present bool
		Detail  string
	}{
		{"Content-Security-Policy", hasCSP, "Restricts resource loading and mitigates XSS/data injection attacks"},
		{"X-Content-Type-Options", hasXContentTypeOptions, "Prevents MIME type sniffing (must be set to 'nosniff')"},
		{"Strict-Transport-Security", hasHSTS, "Enforces secure HTTPS connections and prevents SSL stripping"},
		{"X-Frame-Options", hasXFrameOptions, "Prevents clickjacking attacks (DENY or SAMEORIGIN)"},
		{"Referrer-Policy", hasReferrerPolicy, "Controls how much referrer information is included with requests"},
		{"Permissions-Policy", hasPermissionsPolicy, "Restricts browser features like camera, microphone, geolocation"},
	}

	var presentHeaders []string
	var missingHeaders []string
	for _, dh := range defensiveHeaders {
		if dh.Present {
			presentHeaders = append(presentHeaders, dh.Name)
		} else {
			missingHeaders = append(missingHeaders, dh.Name)
		}
	}
	compliancePct := 0
	if len(defensiveHeaders) > 0 {
		compliancePct = (len(presentHeaders) * 100) / len(defensiveHeaders)
	}

	if isServerProject && len(missingHeaders) > 0 {
		primaryFile := "server"
		if len(serverFilesFound) > 0 {
			primaryFile = serverFilesFound[0]
		} else if len(routes) > 0 {
			primaryFile = routes[0].File
		}
		securityFlags = append(securityFlags, SecurityFlag{
			Kind:     "MISSING_OWASP_SECURITY_HEADERS",
			File:     primaryFile,
			Line:     1,
			Detail:   fmt.Sprintf("Server defines HTTP endpoints but lacks recommended OWASP defensive headers: %s (OWASP Secure Headers Project)", strings.Join(missingHeaders, ", ")),
			Severity: "MEDIUM",
		})
	}

	var leakyList []string
	for k := range leakyHeadersFound {
		leakyList = append(leakyList, k)
	}
	sort.Strings(leakyList)

	// Statistics
	mutatingWithoutAuthCount := 0
	sensitiveRoutesCount := 0
	for _, r := range routes {
		if (r.Method == "POST" || r.Method == "PUT" || r.Method == "DELETE" || r.Method == "PATCH") && !r.AuthIndicated {
			mutatingWithoutAuthCount++
		}
		if r.IsSensitive {
			sensitiveRoutesCount++
		}
	}

	resultMap := map[string]any{
		"endpoints_count": len(routes),
		"routes":          routes,
		"security_flags":  securityFlags,
		"stats": map[string]any{
			"total_routes":          len(routes),
			"mutating_without_auth": mutatingWithoutAuthCount,
			"sensitive_routes":      sensitiveRoutesCount,
			"security_flags_count":  len(securityFlags),
		},
		"owasp_headers_audit": map[string]any{
			"server_detected": isServerProject,
			"present_headers": presentHeaders,
			"missing_headers": missingHeaders,
			"leaky_headers":   leakyList,
			"compliance_pct":  compliancePct,
		},
	}

	// Generate Markdown report
	var sb strings.Builder
	sb.WriteString("<attack_surface_report>\n")
	sb.WriteString("# Shadow API & Hidden Route Discovery Report\n\n")
	sb.WriteString(fmt.Sprintf("- **Workspace:** `%s`\n", wsPath))
	sb.WriteString(fmt.Sprintf("- **Total Endpoints Discovered:** %d\n", len(routes)))
	sb.WriteString(fmt.Sprintf("- **Mutating Endpoints Lacking Auth Indicators:** %d\n", mutatingWithoutAuthCount))
	sb.WriteString(fmt.Sprintf("- **Sensitive / Administrative Endpoints:** %d\n", sensitiveRoutesCount))
	sb.WriteString(fmt.Sprintf("- **Security Configuration Flags:** %d\n\n", len(securityFlags)))

	sb.WriteString("## Discovered API Endpoints\n\n")
	if len(routes) == 0 {
		sb.WriteString("_No HTTP or WebSocket endpoints detected in supported source files._\n\n")
	} else {
		sb.WriteString("| Method | Path | Framework | Auth Indicator | Sensitive | Location |\n")
		sb.WriteString("|--------|------|-----------|----------------|-----------|----------|\n")
		for _, r := range routes {
			authStr := "Yes"
			if !r.AuthIndicated {
				authStr = "**Missing**"
			}
			sensStr := "No"
			if r.IsSensitive {
				sensStr = "**YES**"
			}
			sb.WriteString(fmt.Sprintf("| `%s` | `%s` | %s | %s | %s | `%s:%d` |\n",
				r.Method, r.Path, r.Framework, authStr, sensStr, r.File, r.Line))
		}
		sb.WriteString("\n")
	}

	sb.WriteString("## OWASP Secure Headers Audit (OWASP/secure-headers-project)\n\n")
	if isServerProject {
		sb.WriteString(fmt.Sprintf("- **HTTP Server Infrastructure Detected:** Yes (%d endpoints)\n", len(routes)))
		sb.WriteString(fmt.Sprintf("- **OWASP Header Compliance:** %d%% (%d/6 defensive headers configured)\n", compliancePct, len(presentHeaders)))
		if len(leakyList) > 0 {
			sb.WriteString(fmt.Sprintf("- **Information Disclosure Risk:** %s\n", strings.Join(leakyList, ", ")))
		}
		sb.WriteString("\n| Defensive Header | Status | OWASP Recommendation |\n")
		sb.WriteString("|------------------|--------|----------------------|\n")
		for _, dh := range defensiveHeaders {
			statusStr := "**MISSING**"
			if dh.Present {
				statusStr = "Configured"
			}
			sb.WriteString(fmt.Sprintf("| `%s` | %s | %s |\n", dh.Name, statusStr, dh.Detail))
		}
		sb.WriteString("\n")
	} else {
		sb.WriteString("_No HTTP server or routing infrastructure detected in scanned source files._\n\n")
	}

	if len(securityFlags) > 0 {
		sb.WriteString("## Security Flags & Header Warnings\n\n")
		sb.WriteString("| Severity | Kind | Location | Details |\n")
		sb.WriteString("|----------|------|----------|---------|\n")
		for _, sf := range securityFlags {
			sb.WriteString(fmt.Sprintf("| %s | `%s` | `%s:%d` | %s |\n",
				sf.Severity, sf.Kind, sf.File, sf.Line, sf.Detail))
		}
		sb.WriteString("\n")
	}

	sb.WriteString("</attack_surface_report>")

	return resultMap, sb.String(), nil
}
