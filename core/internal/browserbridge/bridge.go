// Package browserbridge lets an agent CLI that can only launch MCP servers as
// processes reach the agent browser the core hosts. The CLI starts
// `agent-host mcp-browser`, which relays the MCP stdio stream, byte for byte,
// to a socket the core listens on. The core answers MCP itself, so the relay
// knows nothing of the protocol and never talks to the desktop app.
//
// The socket is a Unix socket in a private directory (0700) made for this
// process; nothing listens on a network port. Every connection opens with a
// token naming one session, minted per session and per core process, so a
// relay reaches only the browser of the session it was started for.
package browserbridge

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Environment the relay reads: where the core listens and which session it serves.
const (
	SocketEnv = "PALADIN_BROWSER_SOCKET"
	TokenEnv  = "PALADIN_BROWSER_TOKEN"
	// Command is the agent-host subcommand that runs the relay.
	Command = "mcp-browser"
)

// maxLine bounds one MCP message from a relay. A browser upload's arguments
// are paths, not bytes, so a megabyte is generous.
const maxLine = 1 << 20

// Handler answers one MCP JSON-RPC message for a session. A nil reply sends
// nothing (a notification). ctx ends when the connection or the bridge closes.
type Handler func(ctx context.Context, sessionID string, message []byte) []byte

// Bridge is the core's side: the listener and the sessions it may serve.
type Bridge struct {
	dir, path string
	ln        net.Listener
	handle    Handler
	ctx       context.Context
	cancel    context.CancelFunc
	wg        sync.WaitGroup

	mu     sync.Mutex
	tokens map[string]string // token -> session
	minted map[string]string // session -> token
	conns  map[net.Conn]struct{}
	closed bool
}

// Start listens on a new private socket. The caller owns the bridge and must
// Close it.
func Start(handle Handler) (*Bridge, error) {
	dir, err := os.MkdirTemp("", "paladin-browser-")
	if err != nil {
		return nil, fmt.Errorf("browser bridge: %w", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		_ = os.RemoveAll(dir)
		return nil, fmt.Errorf("browser bridge: %w", err)
	}
	path := filepath.Join(dir, "b.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, fmt.Errorf("browser bridge: %w", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = ln.Close()
		_ = os.RemoveAll(dir)
		return nil, fmt.Errorf("browser bridge: %w", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	b := &Bridge{dir: dir, path: path, ln: ln, handle: handle, ctx: ctx, cancel: cancel,
		tokens: map[string]string{}, minted: map[string]string{}, conns: map[net.Conn]struct{}{}}
	b.wg.Add(1)
	go b.accept()
	return b, nil
}

// Path is the socket a relay connects to.
func (b *Bridge) Path() string { return b.path }

// Token is the session's token, minted on first use and kept for the life of
// the bridge.
func (b *Bridge) Token(sessionID string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if t, ok := b.minted[sessionID]; ok {
		return t
	}
	raw := make([]byte, 32)
	_, _ = rand.Read(raw)
	t := hex.EncodeToString(raw)
	b.minted[sessionID], b.tokens[t] = t, sessionID
	return t
}

// Close stops listening, ends every connection and waits for their handlers.
func (b *Bridge) Close() {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.closed = true
	for c := range b.conns {
		_ = c.Close()
	}
	b.mu.Unlock()
	b.cancel()
	_ = b.ln.Close()
	b.wg.Wait()
	_ = os.RemoveAll(b.dir)
}

func (b *Bridge) accept() {
	defer b.wg.Done()
	for {
		c, err := b.ln.Accept()
		if err != nil {
			return
		}
		b.mu.Lock()
		if b.closed {
			b.mu.Unlock()
			_ = c.Close()
			return
		}
		b.conns[c] = struct{}{}
		b.wg.Add(1)
		b.mu.Unlock()
		go b.serve(c)
	}
}

// session is the session a token names, compared in constant time.
func (b *Bridge) session(token string) (string, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for t, id := range b.tokens {
		if subtle.ConstantTimeCompare([]byte(t), []byte(token)) == 1 {
			return id, true
		}
	}
	return "", false
}

func (b *Bridge) serve(c net.Conn) {
	defer b.wg.Done()
	defer func() {
		b.mu.Lock()
		delete(b.conns, c)
		b.mu.Unlock()
		_ = c.Close()
	}()
	sc := bufio.NewScanner(c)
	sc.Buffer(make([]byte, 0, 64*1024), maxLine)
	// The token comes first, and soon: a connection that says nothing is dropped.
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	if !sc.Scan() {
		return
	}
	sessionID, ok := b.session(string(sc.Bytes()))
	if !ok {
		return
	}
	_ = c.SetReadDeadline(time.Time{})
	ctx, cancel := context.WithCancel(b.ctx)
	defer cancel()
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		reply := b.handle(ctx, sessionID, append([]byte(nil), line...))
		if reply == nil {
			continue
		}
		if _, err := c.Write(append(reply, '\n')); err != nil {
			return
		}
	}
}

// Relay connects stdin and stdout to the core's socket: the MCP server Codex
// launched is this relay. It returns when either side closes.
func Relay(in io.Reader, out io.Writer, socket, token string) error {
	if socket == "" || token == "" {
		return errors.New("browser relay: " + SocketEnv + " and " + TokenEnv + " are required")
	}
	c, err := net.Dial("unix", socket)
	if err != nil {
		return fmt.Errorf("browser relay: the Paladin core is not reachable: %w", err)
	}
	defer c.Close()
	if _, err := io.WriteString(c, token+"\n"); err != nil {
		return fmt.Errorf("browser relay: %w", err)
	}
	done := make(chan error, 2)
	go func() {
		_, err := io.Copy(c, in)
		// The CLI closed stdin: tell the core this side is done writing.
		if uc, ok := c.(*net.UnixConn); ok {
			_ = uc.CloseWrite()
		}
		done <- err
	}()
	go func() {
		_, err := io.Copy(out, c)
		done <- err
	}()
	err = <-done
	if errors.Is(err, net.ErrClosed) {
		err = nil
	}
	return err
}
