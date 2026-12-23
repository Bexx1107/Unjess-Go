package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

// Transport and payload bounds.
const (
	DefaultCallTimeout    = 60 * time.Second
	DefaultConnectTimeout = 20 * time.Second
	DefaultStdioTimeout   = 45 * time.Second
	MaxResponseBytes      = 16 << 20 // 16 MiB cap on HTTP/stdio MCP responses
	MaxStderrBytes        = 64 << 10 // 64 KiB tail cap on stdio stderr buffer
)

var errResponseTooLarge = errors.New("MCP response exceeded maximum allowed size")

// truncateUTF8 slices s to at most maxBytes without splitting a multi-byte UTF-8 rune.
func truncateUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) == 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// cappedBuffer is a concurrency-safe tail buffer bounded to max bytes.
type cappedBuffer struct {
	mu  sync.Mutex
	max int
	buf []byte
}

func newCappedBuffer(max int) *cappedBuffer {
	return &cappedBuffer{max: max}
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(p)
	if b.max <= 0 {
		return n, nil
	}
	if len(p) >= b.max {
		b.buf = append(b.buf[:0], p[len(p)-b.max:]...)
		return n, nil
	}
	if excess := len(b.buf) + len(p) - b.max; excess > 0 {
		copy(b.buf, b.buf[excess:])
		b.buf = b.buf[:len(b.buf)-excess]
	}
	b.buf = append(b.buf, p...)
	return n, nil
}

func (b *cappedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := string(b.buf)
	// Drop any partial leading UTF-8 continuation bytes after tail eviction.
	i := 0
	for i < len(s) && !utf8.RuneStart(s[i]) {
		i++
	}
	return s[i:]
}

func (b *cappedBuffer) Reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = b.buf[:0]
}

func readBoundedBody(r io.Reader, limit int64) ([]byte, error) {
	if limit <= 0 {
		limit = MaxResponseBytes
	}
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%w (%d bytes)", errResponseTooLarge, limit)
	}
	return data, nil
}

func readLineBounded(r *bufio.Reader, maxBytes int) (string, error) {
	var buf []byte
	for {
		frag, err := r.ReadSlice('\n')
		if len(buf)+len(frag) > maxBytes {
			// Discard the remainder of the oversized line so framing can recover cleanly.
			for errors.Is(err, bufio.ErrBufferFull) {
				_, err = r.ReadSlice('\n')
			}
			if err != nil && !errors.Is(err, io.EOF) {
				return "", err
			}
			return "", fmt.Errorf("%w (%d bytes)", errResponseTooLarge, maxBytes)
		}
		buf = append(buf, frag...)
		if err == nil {
			return string(buf), nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) && len(buf) > 0 {
			return string(buf), nil
		}
		return "", err
	}
}

func formatRPCErrorJSON(code int, message string) string {
	resp := RPCResponse{
		JSONRPC: "2.0",
		Error: &RPCError{
			Code:    code,
			Message: message,
		},
	}
	b, err := json.Marshal(resp)
	if err != nil {
		return `{"jsonrpc":"2.0","error":{"code":-32603,"message":"HTTP transport error"}}`
	}
	return string(b)
}

func extractRPCID(message string) string {
	var env struct {
		ID json.RawMessage `json:"id"`
	}
	if err := json.Unmarshal([]byte(message), &env); err != nil {
		return ""
	}
	trimmed := bytes.TrimSpace(env.ID)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	return string(trimmed)
}

func parseEnvelopeIDAndMethod(line string) (id string, method string, ok bool) {
	var env struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
	}
	if err := json.Unmarshal([]byte(line), &env); err != nil {
		return "", "", false
	}
	trimmed := bytes.TrimSpace(env.ID)
	if len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null")) {
		id = string(trimmed)
	}
	return id, env.Method, true
}

func withDefaultTimeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); hasDeadline {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, d)
}

func mergeContext(parent, life context.Context) (context.Context, context.CancelFunc) {
	if parent == nil {
		parent = context.Background()
	}
	if life == nil {
		return parent, func() {}
	}
	ctx, cancel := context.WithCancel(parent)
	stop := context.AfterFunc(life, cancel)
	return ctx, func() {
		stop()
		cancel()
	}
}

func cloneStringMap(src map[string]string) map[string]string {
	if src == nil {
		return nil
	}
	dst := make(map[string]string, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func cloneAny(v any) any {
	switch val := v.(type) {
	case map[string]any:
		cp := make(map[string]any, len(val))
		for k, item := range val {
			cp[k] = cloneAny(item)
		}
		return cp
	case []any:
		cp := make([]any, len(val))
		for i, item := range val {
			cp[i] = cloneAny(item)
		}
		return cp
	default:
		return v
	}
}

func cloneMap(src map[string]any) map[string]any {
	if src == nil {
		return nil
	}
	dst := make(map[string]any, len(src))
	for k, v := range src {
		dst[k] = cloneAny(v)
	}
	return dst
}

// ---------------------------------------------------------------------------
// JSON-RPC Models
// ---------------------------------------------------------------------------

// RPCRequest represents a JSON-RPC 2.0 request or notification.
type RPCRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      any    `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

// RPCResponse represents a JSON-RPC 2.0 response.
type RPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

// RPCError represents a JSON-RPC error object.
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// ToolInfo describes an available MCP tool.
type ToolInfo struct {
	Name         string         `json:"name"`
	PrefixedName string         `json:"prefixed_name"`
	Server       string         `json:"server"`
	Description  string         `json:"description"`
	Parameters   map[string]any `json:"parameters"`
}

// ---------------------------------------------------------------------------
// Transports (HTTP & Stdio)
// ---------------------------------------------------------------------------

// Transport defines the communication channel for an MCP server.
type Transport interface {
	Start() error
	Send(ctx context.Context, message string) (string, error)
	SendNotification(message string) error
	Close() error
	IsRunning() bool
	GetStderr() string
}

// HTTPTransport sends JSON-RPC 2.0 requests over HTTP POST and handles SSE responses.
type HTTPTransport struct {
	url       string
	headers   map[string]string
	timeout   time.Duration
	maxBytes  int64
	client    *http.Client
	baseCtx   context.Context
	cancel    context.CancelFunc
	mu        sync.Mutex
	running   bool
	lastError string
}

// NewHTTPTransport creates a new HTTP transport instance.
func NewHTTPTransport(url string, headers map[string]string) *HTTPTransport {
	hdrs := make(map[string]string, len(headers))
	for k, v := range headers {
		hdrs[k] = v
	}
	return &HTTPTransport{
		url:      strings.TrimSpace(url),
		headers:  hdrs,
		timeout:  DefaultCallTimeout,
		maxBytes: MaxResponseBytes,
	}
}

// Start initializes the HTTP client.
func (t *HTTPTransport) Start() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.cancel != nil {
		t.cancel()
	}
	t.baseCtx, t.cancel = context.WithCancel(context.Background())
	// Timeout is enforced per-request via context so caller deadlines and cancellation work cleanly.
	t.client = &http.Client{}
	t.running = true
	t.lastError = ""
	return nil
}

func (t *HTTPTransport) setLastError(msg string) {
	t.mu.Lock()
	t.lastError = msg
	t.mu.Unlock()
}

// Send sends a JSON-RPC message via HTTP POST and parses application/json or text/event-stream.
func (t *HTTPTransport) Send(ctx context.Context, message string) (string, error) {
	t.mu.Lock()
	if !t.running || t.client == nil {
		t.mu.Unlock()
		return "", fmt.Errorf("HTTP MCP transport is not running")
	}
	client := t.client
	url := t.url
	headers := cloneStringMap(t.headers)
	lifeCtx := t.baseCtx
	timeout := t.timeout
	if timeout <= 0 {
		timeout = DefaultCallTimeout
	}
	maxBytes := t.maxBytes
	if maxBytes <= 0 {
		maxBytes = MaxResponseBytes
	}
	t.mu.Unlock()

	reqCtx, cancelLife := mergeContext(ctx, lifeCtx)
	defer cancelLife()
	reqCtx, cancelTimeout := withDefaultTimeout(reqCtx, timeout)
	defer cancelTimeout()

	req, err := http.NewRequestWithContext(reqCtx, "POST", url, strings.NewReader(message))
	if err != nil {
		t.setLastError(err.Error())
		return "", err
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	resp, err := client.Do(req)
	if err != nil {
		t.setLastError(err.Error())
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		msg := fmt.Sprintf("HTTP %d: Unauthorized - please verify your token in Settings", resp.StatusCode)
		t.setLastError(msg)
		return formatRPCErrorJSON(-32000, fmt.Sprintf("Authentication failed (%d): Valid token required. Configure in Settings -> API Keys / MCP.", resp.StatusCode)), nil
	}

	bodyBytes, err := readBoundedBody(resp.Body, maxBytes)
	if err != nil {
		t.setLastError(err.Error())
		return "", err
	}

	if resp.StatusCode >= 400 {
		snippet := truncateUTF8(strings.TrimSpace(string(bodyBytes)), 1024)
		t.setLastError(fmt.Sprintf("HTTP %d: %s", resp.StatusCode, snippet))
		return formatRPCErrorJSON(-32603, fmt.Sprintf("HTTP transport error (%d): %s", resp.StatusCode, snippet)), nil
	}

	text := strings.TrimSpace(string(bodyBytes))
	contentType := resp.Header.Get("Content-Type")

	// Parse Server-Sent Events (SSE) format if returned
	if strings.Contains(contentType, "text/event-stream") || strings.HasPrefix(text, "data:") {
		lines := strings.Split(text, "\n")
		for i := len(lines) - 1; i >= 0; i-- {
			line := strings.TrimSpace(lines[i])
			if strings.HasPrefix(line, "data:") {
				payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
				if payload != "" && payload != "[DONE]" {
					return payload, nil
				}
			}
		}
	}

	return text, nil
}

// SendNotification sends a fire-and-forget notification via HTTP POST.
func (t *HTTPTransport) SendNotification(message string) error {
	t.mu.Lock()
	if !t.running || t.client == nil {
		t.mu.Unlock()
		return nil
	}
	client := t.client
	url := t.url
	headers := cloneStringMap(t.headers)
	lifeCtx := t.baseCtx
	t.mu.Unlock()

	if lifeCtx == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(lifeCtx, 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, "POST", url, strings.NewReader(message))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err == nil && resp != nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}
	return nil
}

// Close shuts down the HTTP transport and cancels any in-flight requests.
func (t *HTTPTransport) Close() error {
	t.mu.Lock()
	cancel := t.cancel
	client := t.client
	t.cancel = nil
	t.baseCtx = nil
	t.client = nil
	t.running = false
	t.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if client != nil {
		client.CloseIdleConnections()
	}
	return nil
}

// IsRunning reports whether the transport is active.
func (t *HTTPTransport) IsRunning() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.running
}

// GetStderr returns the last diagnostic error string.
func (t *HTTPTransport) GetStderr() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.lastError
}

type stdioReadResult struct {
	line string
	err  error
}

// StdioTransport executes an MCP server as a subprocess and communicates via stdin/stdout.
type StdioTransport struct {
	command    string
	args       []string
	cwd        string
	env        map[string]string
	maxBytes   int
	cmd        *exec.Cmd
	stdin      io.WriteCloser
	stdoutPipe io.ReadCloser
	stdoutCh   chan stdioReadResult
	stopCh     chan struct{}
	readerDone chan struct{}
	sendMu     sync.Mutex
	mu         sync.Mutex
	running    bool
	stderrBuf  *cappedBuffer
}

// NewStdioTransport creates a new StdioTransport instance.
func NewStdioTransport(command string, args []string, cwd string, env map[string]string) *StdioTransport {
	var argsCopy []string
	if args != nil {
		argsCopy = make([]string, len(args))
		copy(argsCopy, args)
	}
	return &StdioTransport{
		command:   command,
		args:      argsCopy,
		cwd:       cwd,
		env:       cloneStringMap(env),
		maxBytes:  MaxResponseBytes,
		stderrBuf: newCappedBuffer(MaxStderrBytes),
	}
}

// resolveExecutable attempts to resolve command path, handling Windows extensions like .cmd or .bat.
func resolveExecutable(cmd string) string {
	if runtime.GOOS == "windows" {
		if lp, err := exec.LookPath(cmd); err == nil {
			return lp
		}
		if !strings.Contains(cmd, ".") {
			for _, ext := range []string{".cmd", ".exe", ".bat"} {
				if lp, err := exec.LookPath(cmd + ext); err == nil {
					return lp
				}
			}
		}
	} else {
		if lp, err := exec.LookPath(cmd); err == nil {
			return lp
		}
	}
	return cmd
}

// Start launches the MCP server subprocess.
func (s *StdioTransport) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.running && s.cmd != nil && s.cmd.Process != nil {
		return nil
	}

	execPath := resolveExecutable(s.command)
	cmd := exec.Command(execPath, s.args...)
	if s.cwd != "" {
		cmd.Dir = s.cwd
	}

	cmd.SysProcAttr = sysProcAttr()

	// Merge system environment with custom env
	if len(s.env) > 0 {
		envMap := make(map[string]string)
		for _, e := range os.Environ() {
			if idx := strings.Index(e, "="); idx > 0 {
				envMap[e[:idx]] = e[idx+1:]
			}
		}
		for k, v := range s.env {
			envMap[k] = v
		}
		merged := make([]string, 0, len(envMap))
		for k, v := range envMap {
			merged = append(merged, fmt.Sprintf("%s=%s", k, v))
		}
		cmd.Env = merged
	}

	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("failed creating stdin pipe: %w", err)
	}

	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdinPipe.Close()
		return fmt.Errorf("failed creating stdout pipe: %w", err)
	}

	if s.stderrBuf == nil {
		s.stderrBuf = newCappedBuffer(MaxStderrBytes)
	} else {
		s.stderrBuf.Reset()
	}
	cmd.Stderr = s.stderrBuf

	if err := cmd.Start(); err != nil {
		_ = stdinPipe.Close()
		_ = stdoutPipe.Close()
		return fmt.Errorf("failed to start MCP server (%s): %w", s.command, err)
	}

	maxBytes := s.maxBytes
	if maxBytes <= 0 {
		maxBytes = MaxResponseBytes
	}

	stopCh := make(chan struct{})
	stdoutCh := make(chan stdioReadResult, 16)
	readerDone := make(chan struct{})
	reader := bufio.NewReaderSize(stdoutPipe, 64*1024)

	go func() {
		defer close(readerDone)
		defer close(stdoutCh)
		for {
			line, err := readLineBounded(reader, maxBytes)
			if err != nil {
				select {
				case stdoutCh <- stdioReadResult{err: err}:
				case <-stopCh:
				}
				return
			}
			trimmed := strings.TrimSpace(line)
			if trimmed == "" {
				continue
			}
			// Skip logging lines that don't look like JSON
			if !strings.HasPrefix(trimmed, "{") {
				continue
			}
			select {
			case stdoutCh <- stdioReadResult{line: trimmed}:
			case <-stopCh:
				return
			}
		}
	}()

	s.cmd = cmd
	s.stdin = stdinPipe
	s.stdoutPipe = stdoutPipe
	s.stdoutCh = stdoutCh
	s.stopCh = stopCh
	s.readerDone = readerDone
	s.running = true
	return nil
}

// Send sends a newline-delimited JSON-RPC string over stdin and reads a response line from stdout.
func (s *StdioTransport) Send(ctx context.Context, message string) (string, error) {
	s.sendMu.Lock()
	defer s.sendMu.Unlock()

	s.mu.Lock()
	if !s.running || s.stdin == nil || s.stdoutCh == nil || s.stopCh == nil {
		s.mu.Unlock()
		return "", fmt.Errorf("stdio MCP transport is not running")
	}
	stdin := s.stdin
	stdoutCh := s.stdoutCh
	stopCh := s.stopCh
	s.mu.Unlock()

	reqCtx, cancel := withDefaultTimeout(ctx, DefaultStdioTimeout)
	defer cancel()

	if err := reqCtx.Err(); err != nil {
		return "", err
	}

	// Write message + newline
	if _, err := io.WriteString(stdin, message+"\n"); err != nil {
		return "", fmt.Errorf("failed writing to MCP server stdin: %w", err)
	}

	reqID := extractRPCID(message)

	for {
		select {
		case res, ok := <-stdoutCh:
			if !ok {
				return "", fmt.Errorf("stdio MCP transport closed")
			}
			if res.err != nil {
				return "", fmt.Errorf("error reading from MCP server: %w", res.err)
			}
			if reqID != "" {
				respID, respMethod, parsed := parseEnvelopeIDAndMethod(res.line)
				if parsed {
					// Skip unsolicited notifications and late responses from previously cancelled calls.
					if (respID != "" && respID != reqID) || (respID == "" && respMethod != "") {
						continue
					}
				}
			}
			return res.line, nil
		case <-stopCh:
			return "", fmt.Errorf("stdio MCP transport closed")
		case <-reqCtx.Done():
			if errors.Is(reqCtx.Err(), context.DeadlineExceeded) {
				if _, hasDeadline := ctxDeadline(ctx); !hasDeadline {
					return "", fmt.Errorf("timeout waiting for MCP server response after %s", DefaultStdioTimeout)
				}
			}
			return "", reqCtx.Err()
		}
	}
}

func ctxDeadline(ctx context.Context) (time.Time, bool) {
	if ctx == nil {
		return time.Time{}, false
	}
	return ctx.Deadline()
}

// SendNotification writes a notification to stdin without waiting for a response.
func (s *StdioTransport) SendNotification(message string) error {
	s.sendMu.Lock()
	defer s.sendMu.Unlock()

	s.mu.Lock()
	if !s.running || s.stdin == nil {
		s.mu.Unlock()
		return nil
	}
	stdin := s.stdin
	s.mu.Unlock()

	_, err := io.WriteString(stdin, message+"\n")
	return err
}

// Close terminates the subprocess cleanly (including child processes).
func (s *StdioTransport) Close() error {
	s.mu.Lock()
	cmd := s.cmd
	stdin := s.stdin
	stdoutPipe := s.stdoutPipe
	stopCh := s.stopCh
	readerDone := s.readerDone
	s.running = false
	s.cmd = nil
	s.stdin = nil
	s.stdoutPipe = nil
	s.stdoutCh = nil
	s.stopCh = nil
	s.readerDone = nil
	s.mu.Unlock()

	if stopCh != nil {
		close(stopCh)
	}
	if stdin != nil {
		_ = stdin.Close()
	}

	if cmd != nil && cmd.Process != nil {
		terminateProcessTree(cmd, readerDone)
	}

	if readerDone != nil {
		timer := time.NewTimer(2 * time.Second)
		select {
		case <-readerDone:
			timer.Stop()
		case <-timer.C:
			if stdoutPipe != nil {
				_ = stdoutPipe.Close()
			}
			<-readerDone
		}
	} else if stdoutPipe != nil {
		_ = stdoutPipe.Close()
	}

	if cmd != nil && cmd.Process != nil {
		_ = cmd.Wait()
	}
	return nil
}

// IsRunning reports whether the process is alive.
func (s *StdioTransport) IsRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running && s.cmd != nil && s.cmd.Process != nil
}

// GetStderr returns captured stderr (bounded to the most recent MaxStderrBytes).
func (s *StdioTransport) GetStderr() string {
	s.mu.Lock()
	buf := s.stderrBuf
	s.mu.Unlock()
	if buf == nil {
		return ""
	}
	return buf.String()
}

// ---------------------------------------------------------------------------
// MCP Protocol Client
// ---------------------------------------------------------------------------

// Client handles JSON-RPC 2.0 message framing over a Transport.
type Client struct {
	transport   Transport
	serverName  string
	initialized atomic.Bool
	reqCounter  int64
}

// IsInitialized reports whether the MCP initialize handshake has completed.
func (c *Client) IsInitialized() bool {
	return c != nil && c.initialized.Load()
}

// NewClient creates a new MCP client.
func NewClient(transport Transport, serverName string) *Client {
	return &Client{
		transport:  transport,
		serverName: serverName,
	}
}

func (c *Client) nextID() int64 {
	return atomic.AddInt64(&c.reqCounter, 1)
}

// Initialize performs the MCP handshake.
func (c *Client) Initialize(ctx context.Context) error {
	req := RPCRequest{
		JSONRPC: "2.0",
		ID:      c.nextID(),
		Method:  "initialize",
		Params: map[string]any{
			"protocolVersion": "2024-11-05",
			"capabilities":    map[string]any{},
			"clientInfo": map[string]any{
				"name":    "unjess",
				"version": "0.1.0",
			},
		},
	}

	reqBytes, err := json.Marshal(req)
	if err != nil {
		return err
	}

	rawResp, err := c.transport.Send(ctx, string(reqBytes))
	if err != nil {
		return err
	}

	var resp RPCResponse
	if err := json.Unmarshal([]byte(rawResp), &resp); err != nil {
		return fmt.Errorf("invalid MCP initialize response: %w", err)
	}

	if resp.Error != nil {
		return fmt.Errorf("MCP initialize error: %s (code %d)", resp.Error.Message, resp.Error.Code)
	}

	c.initialized.Store(true)

	// Send notifications/initialized notification
	notify := RPCRequest{
		JSONRPC: "2.0",
		Method:  "notifications/initialized",
	}
	if nBytes, err := json.Marshal(notify); err == nil {
		_ = c.transport.SendNotification(string(nBytes))
	}

	return nil
}

// ListTools queries tools/list on the server.
func (c *Client) ListTools(ctx context.Context) ([]ToolInfo, error) {
	req := RPCRequest{
		JSONRPC: "2.0",
		ID:      c.nextID(),
		Method:  "tools/list",
	}

	reqBytes, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}

	rawResp, err := c.transport.Send(ctx, string(reqBytes))
	if err != nil {
		return nil, err
	}

	var resp RPCResponse
	if err := json.Unmarshal([]byte(rawResp), &resp); err != nil {
		return nil, fmt.Errorf("invalid tools/list response: %w", err)
	}

	if resp.Error != nil {
		return nil, fmt.Errorf("tools/list error: %s", resp.Error.Message)
	}

	var listData struct {
		Tools []struct {
			Name        string         `json:"name"`
			Description string         `json:"description"`
			InputSchema map[string]any `json:"inputSchema"`
		} `json:"tools"`
	}

	if err := json.Unmarshal(resp.Result, &listData); err != nil {
		return nil, fmt.Errorf("failed parsing tools list: %w", err)
	}

	tools := make([]ToolInfo, 0, len(listData.Tools))
	for _, t := range listData.Tools {
		schema := t.InputSchema
		if schema == nil {
			schema = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		tools = append(tools, ToolInfo{
			Name:         t.Name,
			PrefixedName: fmt.Sprintf("mcp_%s_%s", c.serverName, t.Name),
			Server:       c.serverName,
			Description:  t.Description,
			Parameters:   schema,
		})
	}

	return tools, nil
}

// CallTool executes tools/call on the server.
func (c *Client) CallTool(ctx context.Context, name string, arguments map[string]any) (string, error) {
	if arguments == nil {
		arguments = map[string]any{}
	}
	req := RPCRequest{
		JSONRPC: "2.0",
		ID:      c.nextID(),
		Method:  "tools/call",
		Params: map[string]any{
			"name":      name,
			"arguments": arguments,
		},
	}

	reqBytes, err := json.Marshal(req)
	if err != nil {
		return "", err
	}

	rawResp, err := c.transport.Send(ctx, string(reqBytes))
	if err != nil {
		return "", err
	}

	var resp RPCResponse
	if err := json.Unmarshal([]byte(rawResp), &resp); err != nil {
		return "", fmt.Errorf("invalid tools/call response: %w", err)
	}

	if resp.Error != nil {
		return "", fmt.Errorf("MCP tool call error: %s", resp.Error.Message)
	}

	var callData struct {
		Content []struct {
			Type     string         `json:"type"`
			Text     string         `json:"text"`
			Data     string         `json:"data"`
			MimeType string         `json:"mimeType"`
			Resource map[string]any `json:"resource"`
		} `json:"content"`
	}

	if err := json.Unmarshal(resp.Result, &callData); err == nil && len(callData.Content) > 0 {
		var parts []string
		for _, item := range callData.Content {
			if item.Text != "" {
				parts = append(parts, item.Text)
			} else if item.Data != "" {
				mime := item.MimeType
				if mime == "" {
					mime = "application/octet-stream"
				}
				parts = append(parts, fmt.Sprintf("data:%s;base64,%s", mime, item.Data))
			} else if item.Resource != nil {
				if rBytes, err := json.Marshal(item.Resource); err == nil {
					parts = append(parts, string(rBytes))
				}
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, "\n"), nil
		}
	}

	return string(resp.Result), nil
}

// Close shuts down the client and underlying transport.
func (c *Client) Close() error {
	c.initialized.Store(false)
	return c.transport.Close()
}
