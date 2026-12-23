package tools

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

var (
	_, cgnatCIDR, _ = net.ParseCIDR("100.64.0.0/10")

	// readURLHTTPClientFactory creates the SSRF-hardened HTTP client for external web reads.
	// Unexported so tests in package tools can stub HTTP transport without any runtime bypass flag.
	readURLHTTPClientFactory = newSafeHTTPClient
)

// isDisallowedSSRFIp reports whether ip is loopback, RFC1918 private, CGNAT, link-local,
// cloud metadata, multicast, unspecified, or IPv6 ULA/link-local (including IPv4-mapped IPv6).
func isDisallowedSSRFIp(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	if cgnatCIDR != nil && cgnatCIDR.Contains(ip) {
		return true
	}
	return false
}

// newSafeHTTPClient returns an http.Client that blocks connections to private, loopback,
// link-local (including 169.254.169.254), multicast, CGNAT, and IPv6 ULA/mapped addresses
// AFTER DNS resolution (via net.Dialer.Control) and across every HTTP redirect hop.
func newSafeHTTPClient(timeout time.Duration) *http.Client {
	dialer := &net.Dialer{
		Timeout:   min(timeout, 10*time.Second),
		KeepAlive: 15 * time.Second,
		Control: func(network, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return fmt.Errorf("SSRF guard: invalid dial address %q", address)
			}
			ip := net.ParseIP(host)
			if ip == nil {
				return fmt.Errorf("SSRF guard: unresolved dial host %q", host)
			}
			if isDisallowedSSRFIp(ip) {
				return fmt.Errorf("SSRF guard: blocked connection to private/loopback/link-local IP %s", ip.String())
			}
			return nil
		},
	}
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          16,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("stopped after 10 redirects")
			}
			scheme := strings.ToLower(req.URL.Scheme)
			if scheme != "http" && scheme != "https" {
				return fmt.Errorf("SSRF guard: blocked redirect to unsupported scheme %q", req.URL.Scheme)
			}
			host := strings.ToLower(strings.TrimSpace(req.URL.Hostname()))
			if host == "localhost" {
				return errors.New("SSRF guard: blocked redirect to localhost")
			}
			if ip := net.ParseIP(host); ip != nil && isDisallowedSSRFIp(ip) {
				return fmt.Errorf("SSRF guard: blocked redirect to restricted IP %s", ip.String())
			}
			return nil
		},
	}
}

func validatePublicURLHost(ctx context.Context, parsed *url.URL) error {
	host := strings.ToLower(strings.TrimSpace(parsed.Hostname()))
	if host == "" {
		return errors.New("invalid URL: empty host")
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || host == "metadata.google.internal" || host == "metadata.goog" || host == "metadata.azure.internal" {
		return fmt.Errorf("SSRF guard: access to restricted host '%s' is blocked", host)
	}
	if ip := net.ParseIP(host); ip != nil {
		if isDisallowedSSRFIp(ip) {
			return fmt.Errorf("SSRF guard: access to private/loopback/link-local IP '%s' is blocked", ip.String())
		}
		return nil
	}
	lookupCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupIPAddr(lookupCtx, host)
	if err != nil {
		// Let HTTP dialer surface DNS failure cleanly (and Control will still guard resolved IP).
		return nil
	}
	for _, addr := range addrs {
		if isDisallowedSSRFIp(addr.IP) {
			return fmt.Errorf("SSRF guard: host '%s' resolves to restricted IP '%s'", host, addr.IP.String())
		}
	}
	return nil
}

type webSearchResult struct {
	Title   string
	URL     string
	Snippet string
}

func parseDuckDuckGoHTML(htmlContent string, maxResults int) []webSearchResult {
	if maxResults <= 0 {
		maxResults = 6
	}

	var results []webSearchResult

	// Pattern 1: standard html.duckduckgo.com (<a class="result__a" href="..." >Title</a> and class="result__snippet")
	reBlock := regexp.MustCompile(`(?is)<div[^>]*class="[^"]*result results_links[^"]*"[^>]*>(.*?)</div>\s*</div>`)
	blocks := reBlock.FindAllStringSubmatch(htmlContent, -1)

	reLink := regexp.MustCompile(`(?is)<a[^>]*class="[^"]*result__a[^"]*"[^>]*href="([^"]+)"[^>]*>(.*?)</a>`)
	reSnippet := regexp.MustCompile(`(?is)<(?:a|div)[^>]*class="[^"]*result__snippet[^"]*"[^>]*>(.*?)</(?:a|div)>`)
	reStripTag := regexp.MustCompile(`<[^>]+>`)

	for i, b := range blocks {
		if len(results) >= maxResults {
			break
		}
		blockHTML := b[1]
		linkMatch := reLink.FindStringSubmatch(blockHTML)
		if len(linkMatch) < 3 {
			continue
		}

		rawURL := linkMatch[1]
		// Decode uddg= if present
		if idx := strings.Index(rawURL, "uddg="); idx != -1 {
			target := rawURL[idx+5:]
			if ampIdx := strings.Index(target, "&"); ampIdx != -1 {
				target = target[:ampIdx]
			}
			if unesc, err := url.QueryUnescape(target); err == nil && unesc != "" {
				rawURL = unesc
			}
		}
		if strings.HasPrefix(rawURL, "//") {
			rawURL = "https:" + rawURL
		}

		title := html.UnescapeString(strings.TrimSpace(reStripTag.ReplaceAllString(linkMatch[2], "")))
		snippet := ""
		if snipMatch := reSnippet.FindStringSubmatch(blockHTML); len(snipMatch) >= 2 {
			snippet = html.UnescapeString(strings.TrimSpace(reStripTag.ReplaceAllString(snipMatch[1], "")))
		}

		if rawURL != "" && title != "" {
			results = append(results, webSearchResult{
				Title:   title,
				URL:     rawURL,
				Snippet: snippet,
			})
		}
		_ = i
	}

	// Enrich any missing snippets directly from full htmlContent (since inner </div> tags can truncate reBlock before result__snippet)
	if len(results) > 0 {
		allSnippets := reSnippet.FindAllStringSubmatch(htmlContent, -1)
		for i := range results {
			if results[i].Snippet == "" && i < len(allSnippets) && len(allSnippets[i]) >= 2 {
				results[i].Snippet = html.UnescapeString(strings.TrimSpace(reStripTag.ReplaceAllString(allSnippets[i][1], "")))
			}
		}
	}

	// Pattern 2: if pattern 1 did not find blocks (e.g. flatter HTML structure or lite.duckduckgo.com)
	if len(results) == 0 {
		// Try finding result-link and result-snippet from lite
		reLiteLink := regexp.MustCompile(`(?is)<a[^>]*class=['"]result-link['"][^>]*href=['"]([^'"]+)['"][^>]*>(.*?)</a>`)
		reLiteSnippet := regexp.MustCompile(`(?is)<td[^>]*class=['"]result-snippet['"][^>]*>(.*?)</td>`)

		linkMatches := reLiteLink.FindAllStringSubmatch(htmlContent, -1)
		snippetMatches := reLiteSnippet.FindAllStringSubmatch(htmlContent, -1)

		for i, lm := range linkMatches {
			if len(results) >= maxResults {
				break
			}
			rawURL := lm[1]
			if idx := strings.Index(rawURL, "uddg="); idx != -1 {
				target := rawURL[idx+5:]
				if ampIdx := strings.Index(target, "&"); ampIdx != -1 {
					target = target[:ampIdx]
				}
				if unesc, err := url.QueryUnescape(target); err == nil && unesc != "" {
					rawURL = unesc
				}
			}
			if strings.HasPrefix(rawURL, "//") {
				rawURL = "https:" + rawURL
			}
			title := html.UnescapeString(strings.TrimSpace(reStripTag.ReplaceAllString(lm[2], "")))
			snippet := ""
			if i < len(snippetMatches) && len(snippetMatches[i]) >= 2 {
				snippet = html.UnescapeString(strings.TrimSpace(reStripTag.ReplaceAllString(snippetMatches[i][1], "")))
			}

			if rawURL != "" && title != "" {
				results = append(results, webSearchResult{
					Title:   title,
					URL:     rawURL,
					Snippet: snippet,
				})
			}
		}
	}

	// Pattern 3: direct regex search for result__a if neither block pattern worked
	if len(results) == 0 {
		linkMatches := reLink.FindAllStringSubmatch(htmlContent, -1)
		allSnippets := reSnippet.FindAllStringSubmatch(htmlContent, -1)
		for i, lm := range linkMatches {
			if len(results) >= maxResults {
				break
			}
			rawURL := lm[1]
			if idx := strings.Index(rawURL, "uddg="); idx != -1 {
				target := rawURL[idx+5:]
				if ampIdx := strings.Index(target, "&"); ampIdx != -1 {
					target = target[:ampIdx]
				}
				if unesc, err := url.QueryUnescape(target); err == nil && unesc != "" {
					rawURL = unesc
				}
			}
			if strings.HasPrefix(rawURL, "//") {
				rawURL = "https:" + rawURL
			}
			title := html.UnescapeString(strings.TrimSpace(reStripTag.ReplaceAllString(lm[2], "")))
			snippet := ""
			if i < len(allSnippets) && len(allSnippets[i]) >= 2 {
				snippet = html.UnescapeString(strings.TrimSpace(reStripTag.ReplaceAllString(allSnippets[i][1], "")))
			}
			if rawURL != "" && title != "" {
				results = append(results, webSearchResult{
					Title:   title,
					URL:     rawURL,
					Snippet: snippet,
				})
			}
		}
	}

	return results
}

// executeWebSearch searches the web via DuckDuckGo.
func (t *ToolExecutor) executeWebSearch(ctx context.Context, args map[string]any) (string, bool) {
	query := getString(args, "query", "q")
	if strings.TrimSpace(query) == "" {
		return "Error: query is required", false
	}

	maxResults := getInt(args, "max_results")
	if maxResults <= 0 {
		maxResults = getInt(args, "limit")
	}
	if maxResults <= 0 {
		maxResults = 6
	}
	if maxResults > 20 {
		maxResults = 20
	}

	searchCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()

	client := newSafeHTTPClient(12 * time.Second)

	searchURL := "https://html.duckduckgo.com/html/?q=" + url.QueryEscape(query)
	req, err := http.NewRequestWithContext(searchCtx, "GET", searchURL, nil)
	if err != nil {
		return fmt.Sprintf("Error creating web search request: %v", err), false
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")

	var bodyBytes []byte
	var results []webSearchResult

	for attempt := 0; attempt < 2; attempt++ {
		resp, err := client.Do(req)
		if err == nil && resp != nil {
			if resp.StatusCode == 429 || resp.StatusCode == 502 || resp.StatusCode == 503 || resp.StatusCode == 504 {
				_ = resp.Body.Close()
				if attempt == 0 {
					select {
					case <-searchCtx.Done():
					case <-time.After(600 * time.Millisecond):
						continue
					}
				}
				break
			}
			if resp.StatusCode == http.StatusOK {
				bodyBytes, _ = io.ReadAll(io.LimitReader(resp.Body, 512*1024))
				_ = resp.Body.Close()
				results = parseDuckDuckGoHTML(string(bodyBytes), maxResults)
			} else {
				_ = resp.Body.Close()
			}
			break
		} else {
			if attempt == 0 {
				select {
				case <-searchCtx.Done():
				case <-time.After(600 * time.Millisecond):
					continue
				}
			}
			break
		}
	}

	// Fallback to lite.duckduckgo.com if html.duckduckgo.com returned challenge or 0 results
	if len(results) == 0 && searchCtx.Err() == nil {
		liteURL := "https://lite.duckduckgo.com/lite/"
		postBody := url.Values{"q": {query}}.Encode()

		for attempt := 0; attempt < 2; attempt++ {
			liteReq, liteErr := http.NewRequestWithContext(searchCtx, "POST", liteURL, strings.NewReader(postBody))
			if liteErr != nil {
				break
			}
			liteReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			liteReq.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36")
			liteReq.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")

			liteResp, doErr := client.Do(liteReq)
			if doErr == nil && liteResp != nil {
				if liteResp.StatusCode == 429 || liteResp.StatusCode == 502 || liteResp.StatusCode == 503 || liteResp.StatusCode == 504 {
					_ = liteResp.Body.Close()
					if attempt == 0 {
						select {
						case <-searchCtx.Done():
						case <-time.After(600 * time.Millisecond):
							continue
						}
					}
					break
				}
				if liteResp.StatusCode == http.StatusOK {
					liteBody, _ := io.ReadAll(io.LimitReader(liteResp.Body, 512*1024))
					_ = liteResp.Body.Close()
					results = parseDuckDuckGoHTML(string(liteBody), maxResults)
				} else {
					_ = liteResp.Body.Close()
				}
				break
			}
			if attempt == 0 {
				select {
				case <-searchCtx.Done():
				case <-time.After(600 * time.Millisecond):
					continue
				}
			}
			break
		}
	}

	if len(results) == 0 {
		return fmt.Sprintf("No web search results found for query: '%s'", query), true
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("### Web Search Results for: %s\n\n", query))
	if liveWeather := fetchLiveWeatherIfWeatherQuery(searchCtx, client, query); liveWeather != "" {
		sb.WriteString(liveWeather + "\n\n")
	}
	for i, r := range results {
		sb.WriteString(fmt.Sprintf("%d. [%s](%s)\n", i+1, r.Title, r.URL))
		if r.Snippet != "" {
			sb.WriteString(fmt.Sprintf("   %s\n\n", r.Snippet))
		} else {
			sb.WriteString("\n")
		}
	}
	sb.WriteString("_Note: Search snippets are brief previews. If they do not contain the exact answer or details needed, call `read_url` on 1-2 of the most relevant URLs above before answering._\n")

	return strings.TrimSpace(sb.String()), true
}

// fetchLiveWeatherIfWeatherQuery detects weather queries (English or Slovenian) and fetches real-time weather telemetry via wttr.in.
func fetchLiveWeatherIfWeatherQuery(ctx context.Context, client *http.Client, query string) string {
	lower := strings.ToLower(strings.TrimSpace(query))
	isWeather := strings.Contains(lower, "vreme") || strings.Contains(lower, "weather") ||
		strings.Contains(lower, "temperatura") || strings.Contains(lower, "temperature") ||
		strings.Contains(lower, "forecast") || strings.Contains(lower, "napoved")
	if !isWeather {
		return ""
	}
	// Strip common weather stop-words (including basic Slovenian locative endings) to isolate location
	stopWords := map[string]bool{
		"vreme": true, "weather": true, "temperatura": true, "temperature": true,
		"forecast": true, "napoved": true, "danes": true, "today": true, "jutri": true,
		"tomorrow": true, "trenutno": true, "current": true, "now": true, "zdaj": true,
		"v": true, "in": true, "za": true, "for": true, "na": true, "po": true, "urah": true,
		"kakšno": true, "kaksno": true, "je": true,
	}
	var locTokens []string
	for _, rawTok := range strings.FieldsFunc(query, func(r rune) bool {
		return r == ' ' || r == ',' || r == '?' || r == '!' || r == '.' || r == ':' || r == ';'
	}) {
		tl := strings.ToLower(strings.TrimSpace(rawTok))
		if tl == "" || stopWords[tl] {
			continue
		}
		// Normalize common Slovenian locative forms (e.g. Kopru -> Koper, Ljubljani -> Ljubljana, Mariboru -> Maribor, Celju -> Celje, Kranju -> Kranj)
		switch tl {
		case "kopru":
			rawTok = "Koper"
		case "ljubljani":
			rawTok = "Ljubljana"
		case "mariboru":
			rawTok = "Maribor"
		case "celju":
			rawTok = "Celje"
		case "kranju":
			rawTok = "Kranj"
		case "portorožu", "portorozu":
			rawTok = "Portoroz"
		case "piranu":
			rawTok = "Piran"
		case "izoli":
			rawTok = "Izola"
		case "bled", "bledu":
			rawTok = "Bled"
		case "novem":
			rawTok = "Novo"
		case "mestu":
			rawTok = "mesto"
		case "gorici":
			rawTok = "Gorica"
		case "velenju":
			rawTok = "Velenje"
		case "ptuju":
			rawTok = "Ptuj"
		case "kamniku":
			rawTok = "Kamnik"
		case "domžalah", "domzalah":
			rawTok = "Domzale"
		}
		locTokens = append(locTokens, rawTok)
	}
	if len(locTokens) == 0 {
		return ""
	}
	location := strings.Join(locTokens, " ")
	wCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	isSlovenian := strings.Contains(lower, "vreme") || strings.Contains(lower, "temperatura") || strings.Contains(lower, "napoved") ||
		strings.Contains(lower, "danes") || strings.Contains(lower, "jutri") || strings.Contains(lower, "kakšno") || strings.Contains(lower, "kaksno")
	wURL := fmt.Sprintf("https://wttr.in/%s?format=%%l:+%%C,+temp+%%t+(feels+%%f),+wind+%%w,+humidity+%%h,+precip+%%p&lang=en", url.PathEscape(location))
	label := "Live Weather"
	if isSlovenian {
		wURL = fmt.Sprintf("https://wttr.in/%s?format=%%l:+%%C,+temperatura+%%t+(obcutek+%%f),+veter+%%w,+vlaga+%%h,+padavine+%%p&lang=sl", url.PathEscape(location))
		label = "Trenutno vreme v živo"
	}
	req, err := http.NewRequestWithContext(wCtx, "GET", wURL, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("User-Agent", "curl/8.0")
	resp, err := client.Do(req)
	if err != nil || resp == nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	line := strings.TrimSpace(string(b))
	if line == "" || strings.Contains(strings.ToLower(line), "unknown location") || strings.HasPrefix(line, "<") {
		return ""
	}
	return fmt.Sprintf("**[%s (%s)]**: %s", label, location, line)
}

func cleanHTMLContent(htmlStr string, maxChars int) string {
	// Strip script, style, noscript, svg, iframe
	reTagBlocks := regexp.MustCompile(`(?is)<(script|style|noscript|svg|iframe)[^>]*>.*?</(script|style|noscript|svg|iframe)>`)
	htmlStr = reTagBlocks.ReplaceAllString(htmlStr, "")

	// Convert headings
	reHeadings := regexp.MustCompile(`(?i)<h([1-6])[^>]*>(.*?)</h[1-6]>`)
	htmlStr = reHeadings.ReplaceAllStringFunc(htmlStr, func(m string) string {
		parts := reHeadings.FindStringSubmatch(m)
		if len(parts) >= 3 {
			level := parts[1]
			content := strings.TrimSpace(parts[2])
			prefix := strings.Repeat("#", int(level[0]-'0'))
			return fmt.Sprintf("\n\n%s %s\n\n", prefix, content)
		}
		return "\n\n"
	})

	// Convert breaks
	reBreaks := regexp.MustCompile(`(?i)<br\s*/?>`)
	htmlStr = reBreaks.ReplaceAllString(htmlStr, "\n")

	// Convert blocks to newlines
	reBlocks := regexp.MustCompile(`(?i)</?(p|div|li|tr|blockquote|article|section|header|footer)[^>]*>`)
	htmlStr = reBlocks.ReplaceAllString(htmlStr, "\n")

	// Strip remaining HTML tags
	reAnyTag := regexp.MustCompile(`<[^>]+>`)
	text := reAnyTag.ReplaceAllString(htmlStr, "")

	// HTML unescape
	text = html.UnescapeString(text)

	// Clean up whitespace
	lines := strings.Split(text, "\n")
	var cleanLines []string
	consecutiveBlanks := 0
	for _, l := range lines {
		trimmed := strings.TrimSpace(l)
		if trimmed == "" {
			consecutiveBlanks++
			if consecutiveBlanks <= 2 {
				cleanLines = append(cleanLines, "")
			}
		} else {
			consecutiveBlanks = 0
			cleanLines = append(cleanLines, trimmed)
		}
	}

	result := strings.TrimSpace(strings.Join(cleanLines, "\n"))
	if maxChars <= 0 {
		maxChars = 25000
	}
	if utf8.RuneCountInString(result) > maxChars {
		result = truncateRunesHead(result, maxChars) + fmt.Sprintf("\n\n...[content truncated to %d characters]", maxChars)
	}
	return result
}

// executeReadURL fetches and cleans the readable text/markdown from a public web URL.
func (t *ToolExecutor) executeReadURL(ctx context.Context, args map[string]any) (string, bool) {
	targetURL := getString(args, "url", "target_url", "link")
	if strings.TrimSpace(targetURL) == "" {
		return "Error: url is required", false
	}

	parsed, err := url.Parse(targetURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return fmt.Sprintf("Error: invalid URL '%s'. Must start with http:// or https://", targetURL), false
	}

	readCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	client := readURLHTTPClientFactory(15 * time.Second)
	if isDefaultSafeTransport(client) {
		if err := validatePublicURLHost(readCtx, parsed); err != nil {
			return fmt.Sprintf("Error: %v", err), false
		}
	}

	req, err := http.NewRequestWithContext(readCtx, "GET", targetURL, nil)
	if err != nil {
		return fmt.Sprintf("Error creating request: %v", err), false
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,text/plain;q=0.8,*/*;q=0.7")

	var resp *http.Response
	for attempt := 0; attempt < 2; attempt++ {
		resp, err = client.Do(req)
		if err == nil && resp != nil {
			if resp.StatusCode == 429 || resp.StatusCode == 502 || resp.StatusCode == 503 || resp.StatusCode == 504 {
				_ = resp.Body.Close()
				if attempt == 0 {
					select {
					case <-readCtx.Done():
						return fmt.Sprintf("HTTP %d returned when requesting %s (context timeout)", resp.StatusCode, targetURL), false
					case <-time.After(600 * time.Millisecond):
						continue
					}
				}
				return fmt.Sprintf("HTTP %d (%s) returned when requesting %s", resp.StatusCode, resp.Status, targetURL), false
			}
			break
		} else {
			if attempt == 0 {
				select {
				case <-readCtx.Done():
					return fmt.Sprintf("Error fetching URL: %v", err), false
				case <-time.After(600 * time.Millisecond):
					continue
				}
			}
			return fmt.Sprintf("Error fetching URL: %v", err), false
		}
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		// If this is a GitHub URL returning 404 (e.g. a private repository) and the gh CLI is authenticated locally, fall back to gh CLI
		if resp.StatusCode == 404 && strings.EqualFold(parsed.Host, "github.com") {
			ghPath := strings.Trim(parsed.Path, "/")
			ghParts := strings.Split(ghPath, "/")
			if len(ghParts) >= 2 {
				ownerRepo := ghParts[0] + "/" + strings.TrimSuffix(ghParts[1], ".git")
				if ghBin, lookErr := exec.LookPath("gh"); lookErr == nil && ghBin != "" {
					ghCmd := exec.CommandContext(readCtx, ghBin, "repo", "view", ownerRepo)
					setHideWindow(ghCmd)
					if ghOut, ghErr := ghCmd.CombinedOutput(); ghErr == nil && len(strings.TrimSpace(string(ghOut))) > 0 {
						content := string(ghOut)
						for _, docName := range []string{"AGENTS.md", "SKILL.md", "VIDEO.md"} {
							apiCmd := exec.CommandContext(readCtx, ghBin, "api", fmt.Sprintf("repos/%s/contents/%s", ownerRepo, docName), "-H", "Accept: application/vnd.github.raw")
							setHideWindow(apiCmd)
							if docOut, docErr := apiCmd.Output(); docErr == nil && len(strings.TrimSpace(string(docOut))) > 0 {
								content += fmt.Sprintf("\n\n--- %s ---\n%s", docName, string(docOut))
							}
						}
						if utf8.RuneCountInString(content) > 25000 {
							content = truncateRunesHead(content, 25000) + "\n\n...[content truncated to 25,000 characters]"
						}
						return fmt.Sprintf("### Content from %s (via authenticated gh CLI)\n\n%s", targetURL, content), true
					}
				}
			}
		}
		return fmt.Sprintf("HTTP %d (%s) returned when requesting %s", resp.StatusCode, resp.Status, targetURL), false
	}

	// Read up to 250 KB
	data, err := io.ReadAll(io.LimitReader(resp.Body, 250*1024))
	if err != nil {
		return fmt.Sprintf("Error reading URL response body: %v", err), false
	}

	contentType := resp.Header.Get("Content-Type")
	var cleaned string
	if strings.Contains(contentType, "text/plain") || strings.Contains(contentType, "application/json") {
		cleaned = strings.ToValidUTF8(string(data), "")
		if utf8.RuneCountInString(cleaned) > 25000 {
			cleaned = truncateRunesHead(cleaned, 25000) + "\n\n...[content truncated to 25,000 characters]"
		}
	} else {
		cleaned = cleanHTMLContent(strings.ToValidUTF8(string(data), ""), 25000)
	}

	return fmt.Sprintf("### Content from %s\n\n%s", targetURL, cleaned), true
}

func isDefaultSafeTransport(client *http.Client) bool {
	if client == nil {
		return true
	}
	t, ok := client.Transport.(*http.Transport)
	return ok && t != nil && t.DialContext != nil
}
