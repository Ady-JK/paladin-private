package browserbridge

import (
	"bufio"
	"context"
	"io"
	"net"
	"os"
	"strings"
	"testing"
	"time"
)

// A relay with its session's token reaches the core's handler for that
// session; a wrong token reaches nothing, and the socket is private.
func TestRelayReachesOnlyItsSession(t *testing.T) {
	got := make(chan string, 4)
	b, err := Start(func(_ context.Context, sessionID string, message []byte) []byte {
		got <- sessionID + " " + string(message)
		return []byte(`{"echo":` + string(message) + `}`)
	})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if st, err := os.Stat(b.Path()); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("socket mode %v %v", st.Mode(), err)
	}

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- Relay(inR, outW, b.Path(), b.Token("s1")) }()
	if _, err := io.WriteString(inW, `{"id":1}`+"\n"); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(outR).ReadString('\n')
	if err != nil || strings.TrimSpace(line) != `{"echo":{"id":1}}` {
		t.Fatalf("reply %q %v", line, err)
	}
	if s := <-got; s != `s1 {"id":1}` {
		t.Fatalf("handler saw %q", s)
	}
	_ = inW.Close()
	if err := <-done; err != nil {
		t.Fatalf("relay: %v", err)
	}

	// A connection with an unknown token is dropped before any message is handled.
	c, err := net.Dial("unix", b.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_, _ = io.WriteString(c, "not-a-token\n"+`{"id":2}`+"\n")
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	if n, _ := c.Read(make([]byte, 16)); n != 0 {
		t.Fatal("a wrong token got an answer")
	}
	select {
	case s := <-got:
		t.Fatalf("a wrong token reached the handler: %q", s)
	default:
	}
}

// Closing the bridge ends open relays and removes the socket.
func TestCloseEndsRelays(t *testing.T) {
	b, err := Start(func(context.Context, string, []byte) []byte { return nil })
	if err != nil {
		t.Fatal(err)
	}
	inR, _ := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- Relay(inR, io.Discard, b.Path(), b.Token("s1")) }()
	time.Sleep(100 * time.Millisecond)
	b.Close()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the relay outlived the bridge")
	}
	if _, err := os.Stat(b.Path()); !os.IsNotExist(err) {
		t.Fatalf("socket left behind: %v", err)
	}
	if err := Relay(strings.NewReader(""), io.Discard, b.Path(), "x"); err == nil {
		t.Fatal("a relay reached a closed bridge")
	}
}
