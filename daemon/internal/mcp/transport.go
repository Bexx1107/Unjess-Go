package mcp

import (
	"bufio"
	"context"
	"encoding/json"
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
)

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
	client    *http.Client
	mu        sync.Mutex
	running   bool
	lastError string
}

// NewHTTPTransport creates a new HTTP transport instance.
func NewHTTPTransport(url string, headers map[string]string) *HTTPTransport {
	hdrs := make(map[string]string)
	for k, v := range headers {
		hdrs[k] = v
	}
	return &HTTPTransport{
		url:     strings.TrimSpace(url),
		headers: hdrs,
		timeout: 60 * time.Second,
	}
}

// Start initializes the HTTP client.
func (t *HTTPTransport) Start() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.client = &http.Client{Timeout: t.timeout}
	t.running = true
	t.lastError = ""
	return nil
}

// Send sends a JSON-RPC message via HTTP POST and parses application/json or text/event-stream.
func (t *HTTPTransport) Send(ctx context.Context, message string) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if !t.running || t.client == nil {
		return "", fmt.Errorf("HTTP MCP transport is not running")
	}

	req, err := http.NewRequestWithContext(ctx, "POST", t.url, strings.NewReader(message))
	if err != nil {
		t.lastError = err.Error()
		return "", err
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for k, v := range t.headers {
		req.Header.Set(k, v)
	}

	resp, err := t.client.Do(req)
	if err != nil {
		t.lastError = err.Error()
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		t.lastError = fmt.Sprintf("HTTP %d: Unauthorized - please verify your token in Settings", resp.StatusCode)
		return fmt.Sprintf(`{"jsonrpc":"2.0","error":{"code":-32000,"message":"Authentication failed (%d): Valid token required. Configure in Settings -> API Keys / MCP."}}`, resp.StatusCode), nil
	}

	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		t.lastError = err.Error()
		return "", err
	}

	if resp.StatusCode >= 400 {
		t.lastError = fmt.Sprintf("HTTP %d: %s", resp.StatusCode, string(bodyBytes))
		return fmt.Sprintf(`{"jsonrpc":"2.0","error":{"code":-32603,"message":"HTTP transport error (%d): %s"}}`, resp.StatusCode, strings.TrimSpace(string(bodyBytes))), nil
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
	defer t.mu.Unlock()
	if !t.running || t.client == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, "POST", t.url, strings.NewReader(message))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range t.headers {
		req.Header.Set(k, v)
	}
	resp, err := t.client.Do(req)
	if err == nil && resp != nil {
		_ = resp.Body.Close()
	}
	return nil
}

// Close shuts down the HTTP transport.
func (t *HTTPTransport) Close() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.running = false
	t.client = nil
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

// StdioTransport executes an MCP server as a subprocess and communicates via stdin/stdout.
type StdioTransport struct {
	command   string
	args      []string
	cwd       string
	env       map[string]string
	cmd       *exec.Cmd
	stdin     io.WriteCloser
	stdout    *bufio.Reader
	mu        sync.Mutex
	running   bool
	stderrBuf strings.Builder
}

// NewStdioTransport creates a new StdioTransport instance.
func NewStdioTransport(command string, args []string, cwd string, env map[string]string) *StdioTransport {
	return &StdioTransport{
		command: command,
		args:    args,
		cwd:     cwd,
		env:     env,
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
		return fmt.Errorf("failed creating stdout pipe: %w", err)
	}

	cmd.Stderr = &s.stderrBuf

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("failed to start MCP server (%s): %w", s.command, err)
	}

	s.cmd = cmd
	s.stdin = stdinPipe
	s.stdout = bufio.NewReader(stdoutPipe)
	s.running = true
	return nil
}

// Send sends a newline-delimited JSON-RPC string over stdin and reads a response line from stdout.
func (s *StdioTransport) Send(ctx context.Context, message string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.running || s.stdin == nil || s.stdout == nil {
		return "", fmt.Errorf("stdio MCP transport is not running")
	}

	// Write message + newline
	if _, err := io.WriteString(s.stdin, message+"\n"); err != nil {
		return "", fmt.Errorf("failed writing to MCP server stdin: %w", err)
	}

	type readResult struct {
		line string
		err  error
	}

	ch := make(chan readResult, 1)
	go func() {
		for {
			line, err := s.stdout.ReadString('\n')
			if err != nil {
				ch <- readResult{"", err}
				return
			}
			trimmed := strings.TrimSpace(line)
			if trimmed == "" {
				continue
			}
			// Skip logging lines that don't look like JSON
			if strings.HasPrefix(trimmed, "{") {
				ch <- readResult{trimmed, nil}
				return
			}
		}
	}()

	select {
	case res := <-ch:
		if res.err != nil {
			return "", fmt.Errorf("error reading from MCP server: %w", res.err)
		}
		return res.line, nil
	case <-time.After(45 * time.Second):
		return "", fmt.Errorf("timeout waiting for MCP server response after 45s")
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// SendNotification writes a notification to stdin without waiting for a response.
func (s *StdioTransport) SendNotification(message string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.running || s.stdin == nil {
		return nil
	}
	_, err := io.WriteString(s.stdin, message+"\n")
	return err
}

// Close terminates the subprocess.
func (s *StdioTransport) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stdin != nil {
		_ = s.stdin.Close()
	}
	if s.cmd != nil && s.cmd.Process != nil {
		_ = s.cmd.Process.Kill()
		_ = s.cmd.Wait()
	}
	s.running = false
	s.cmd = nil
	s.stdin = nil
	s.stdout = nil
	return nil
}

// IsRunning reports whether the process is alive.
func (s *StdioTransport) IsRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running && s.cmd != nil && s.cmd.Process != nil
}

// GetStderr returns captured stderr.
func (s *StdioTransport) GetStderr() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stderrBuf.String()
}

// ---------------------------------------------------------------------------
// MCP Protocol Client
// ---------------------------------------------------------------------------

// Client handles JSON-RPC 2.0 message framing over a Transport.
type Client struct {
	transport   Transport
	serverName  string
	initialized bool
	reqCounter  int64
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

	c.initialized = true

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
	c.initialized = false
	return c.transport.Close()
}
