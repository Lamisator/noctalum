package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// TestClientStart_LongHistory connects a browser whose initial state is far
// longer than its send queue, as happens in a contest with a busy chat. Every
// message must arrive, in order, followed by what was broadcast while the
// client was still connecting, and the connection must stay usable.
// Before client.start the history went through the 64-entry queue: the client
// got 62 messages and was then disconnected, over and over.
func TestClientStart_LongHistory(t *testing.T) {
	const history = 500
	hub := NewHub(nil, nil, nil)
	started := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade: %v", err)
			return
		}
		c := newBrowserClient(hub, 0, 64)
		c.conn = conn
		hub.add(c)
		var initial [][]byte
		for i := 0; i < history; i++ {
			initial = append(initial, []byte(fmt.Sprintf("history %d", i)))
		}
		hub.Broadcast(Event{Type: "while_connecting"})
		c.start(initial)
		close(started)
	}))
	defer srv.Close()

	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	read := func() string {
		t.Helper()
		_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
		_, b, err := ws.ReadMessage()
		if err != nil {
			t.Fatalf("connection dropped: %v", err)
		}
		return string(b)
	}

	for i := 0; i < history; i++ {
		if got, want := read(), fmt.Sprintf("history %d", i); got != want {
			t.Fatalf("message %d = %q, want %q", i, got, want)
		}
	}
	if got := read(); !strings.Contains(got, "while_connecting") {
		t.Fatalf("after the history got %q, want the event broadcast while connecting", got)
	}
	<-started
	hub.Broadcast(Event{Type: "live"})
	if got := read(); !strings.Contains(got, `"live"`) {
		t.Fatalf("got %q, want the live event", got)
	}
}

// A browser that vanishes while its history is being written must not stay
// registered as a connected operator.
func TestClientStart_PeerGoneIsUnregistered(t *testing.T) {
	gone := make(chan struct{})
	hub := NewHub(nil, func(string, string) { close(gone) }, nil)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade: %v", err)
			return
		}
		c := newBrowserClient(hub, 0, 64)
		c.conn = conn
		hub.add(c)
		_ = conn.Close()
		c.start([][]byte{[]byte("a"), []byte("b")})
	}))
	defer srv.Close()
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	select {
	case <-gone:
	case <-time.After(5 * time.Second):
		t.Fatal("client still registered after its connection closed")
	}
}
