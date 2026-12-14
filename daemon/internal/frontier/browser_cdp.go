package frontier

import (
	"bufio"
	"bytes"
	cryptoRand "crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// cdpConn manages a raw RFC-6455 WebSocket connection over net.Conn to a Chrome/Edge DevTools target.
type cdpConn struct {
	conn   net.Conn
	br     *bufio.Reader
	mu     sync.Mutex
	nextID int64
}

// dialCDP performs the HTTP WebSocket handshake and returns an active cdpConn.
func dialCDP(wsURL string, timeout time.Duration) (*cdpConn, error) {
	u, err := url.Parse(wsURL)
	if err != nil {
		return nil, fmt.Errorf("invalid websocket URL %q: %w", wsURL, err)
	}
	host := u.Host
	path := u.RequestURI()
	if path == "" {
		path = "/"
	}

	conn, err := net.DialTimeout("tcp", host, timeout)
	if err != nil {
		return nil, fmt.Errorf("failed to dial websocket %s: %w", host, err)
	}

	nonce := make([]byte, 16)
	if _, err := io.ReadFull(cryptoRand.Reader, nonce); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("failed to generate websocket key: %w", err)
	}
	secKey := base64.StdEncoding.EncodeToString(nonce)

	req := fmt.Sprintf("GET %s HTTP/1.1\r\n"+
		"Host: %s\r\n"+
		"Upgrade: websocket\r\n"+
		"Connection: Upgrade\r\n"+
		"Sec-WebSocket-Key: %s\r\n"+
		"Sec-WebSocket-Version: 13\r\n\r\n", path, host, secKey)

	if _, err := conn.Write([]byte(req)); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("failed to write websocket upgrade: %w", err)
	}

	br := bufio.NewReader(conn)
	statusLine, err := br.ReadString('\n')
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("failed to read websocket handshake response: %w", err)
	}
	if !strings.Contains(statusLine, "101") {
		_ = conn.Close()
		return nil, fmt.Errorf("unexpected websocket handshake status: %s", strings.TrimSpace(statusLine))
	}

	for {
		line, err := br.ReadString('\n')
		if err != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("error reading handshake headers: %w", err)
		}
		if strings.TrimRight(line, "\r\n") == "" {
			break
		}
	}

	return &cdpConn{
		conn: conn,
		br:   br,
	}, nil
}

// writeMessage writes an RFC-6455 masked text message frame to the server.
func (c *cdpConn) writeMessage(payload []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	var header []byte
	length := len(payload)
	b0 := byte(0x81) // FIN (0x80) | text opcode (0x1)

	if length < 126 {
		header = []byte{b0, byte(0x80 | length)}
	} else if length <= 65535 {
		header = make([]byte, 4)
		header[0] = b0
		header[1] = byte(0x80 | 126)
		binary.BigEndian.PutUint16(header[2:4], uint16(length))
	} else {
		header = make([]byte, 10)
		header[0] = b0
		header[1] = byte(0x80 | 127)
		binary.BigEndian.PutUint64(header[2:10], uint64(length))
	}

	var mask [4]byte
	if _, err := io.ReadFull(cryptoRand.Reader, mask[:]); err != nil {
		return err
	}

	masked := make([]byte, length)
	for i := 0; i < length; i++ {
		masked[i] = payload[i] ^ mask[i%4]
	}

	if _, err := c.conn.Write(header); err != nil {
		return err
	}
	if _, err := c.conn.Write(mask[:]); err != nil {
		return err
	}
	if _, err := c.conn.Write(masked); err != nil {
		return err
	}
	return nil
}

// writePong responds to incoming Ping frames.
func (c *cdpConn) writePong(payload []byte) {
	length := len(payload)
	if length > 125 {
		length = 125
		payload = payload[:125]
	}
	var mask [4]byte
	_, _ = cryptoRand.Read(mask[:])
	header := []byte{0x8A, byte(0x80 | length)}
	masked := make([]byte, length)
	for i := 0; i < length; i++ {
		masked[i] = payload[i] ^ mask[i%4]
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_, _ = c.conn.Write(header)
	_, _ = c.conn.Write(mask[:])
	_, _ = c.conn.Write(masked)
}

// readMessage reads an entire WebSocket message, supporting fragmented, 16-bit, and 64-bit frames.
func (c *cdpConn) readMessage() ([]byte, error) {
	var messageBuf bytes.Buffer

	for {
		b0, err := c.br.ReadByte()
		if err != nil {
			return nil, err
		}
		fin := (b0 & 0x80) != 0
		opcode := b0 & 0x0F

		if opcode == 0x8 { // Close frame
			return nil, io.EOF
		}

		b1, err := c.br.ReadByte()
		if err != nil {
			return nil, err
		}
		masked := (b1 & 0x80) != 0
		len7 := int(b1 & 0x7F)

		var payloadLen int64
		if len7 < 126 {
			payloadLen = int64(len7)
		} else if len7 == 126 {
			var b [2]byte
			if _, err := io.ReadFull(c.br, b[:]); err != nil {
				return nil, err
			}
			payloadLen = int64(binary.BigEndian.Uint16(b[:]))
		} else {
			var b [8]byte
			if _, err := io.ReadFull(c.br, b[:]); err != nil {
				return nil, err
			}
			payloadLen = int64(binary.BigEndian.Uint64(b[:]))
		}

		if payloadLen > 100*1024*1024 {
			return nil, fmt.Errorf("websocket frame exceeds 100MB limit: %d bytes", payloadLen)
		}

		var maskKey [4]byte
		if masked {
			if _, err := io.ReadFull(c.br, maskKey[:]); err != nil {
				return nil, err
			}
		}

		frameData := make([]byte, payloadLen)
		if _, err := io.ReadFull(c.br, frameData); err != nil {
			return nil, err
		}

		if masked {
			for i := range frameData {
				frameData[i] ^= maskKey[i%4]
			}
		}

		if opcode == 0x9 { // Ping
			c.writePong(frameData)
			continue
		}
		if opcode == 0xA { // Pong
			continue
		}

		messageBuf.Write(frameData)
		if fin {
			break
		}
	}

	return messageBuf.Bytes(), nil
}

// call sends a JSON-RPC request to CDP and synchronously waits for the response matching the request id.
func (c *cdpConn) call(method string, params map[string]any, timeout time.Duration) (map[string]any, error) {
	id := atomic.AddInt64(&c.nextID, 1)
	reqObj := map[string]any{
		"id":     id,
		"method": method,
	}
	if params != nil {
		reqObj["params"] = params
	}
	reqBytes, err := json.Marshal(reqObj)
	if err != nil {
		return nil, err
	}

	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	_ = c.conn.SetDeadline(time.Now().Add(timeout))
	defer func() {
		_ = c.conn.SetDeadline(time.Time{})
	}()

	if err := c.writeMessage(reqBytes); err != nil {
		return nil, fmt.Errorf("failed to send cdp message (%s): %w", method, err)
	}

	for {
		data, err := c.readMessage()
		if err != nil {
			return nil, fmt.Errorf("failed to read cdp response for %s (id %d): %w", method, id, err)
		}

		var resp struct {
			ID     int64          `json:"id"`
			Method string         `json:"method"`
			Result map[string]any `json:"result"`
			Error  *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}

		if err := json.Unmarshal(data, &resp); err != nil {
			continue
		}

		if resp.ID == id {
			if resp.Error != nil {
				return nil, fmt.Errorf("cdp error in %s: %s (code %d)", method, resp.Error.Message, resp.Error.Code)
			}
			if resp.Result == nil {
				resp.Result = make(map[string]any)
			}
			return resp.Result, nil
		}
	}
}
