package server

import (
	"fmt"
	"sync"
	"testing"
)

// newBrowserClient returns a registered-ready browser client in contest 1.
func newBrowserClient(hub *Hub, i, queue int) *client {
	sess := &Session{
		ID:       fmt.Sprintf("sess-%d", i),
		UserID:   int64(i + 1),
		Username: fmt.Sprintf("op%d", i),
		Callsign: fmt.Sprintf("CALL%d", i),
	}
	sess.SetSelectedRig("rig-0")
	sess.SetContest(1, "open", "STATION", "Test Contest", "",
		"", "", "", false, "open", 0, "", "", "", true, "kHz")
	return &client{hub: hub, role: RoleBrowser, session: sess, send: make(chan []byte, queue)}
}

// The two broadcasts below collect their recipients, release h.mu to build the
// payload, and only then deliver. Disconnecting a recipient from inside the
// payload callback puts the disconnect exactly into that gap, so the tests are
// deterministic: before the membership check in Hub.deliver each one panicked
// with "send on closed channel", which in production killed the server.

func TestBroadcastRigs_RecipientLeavesMidBroadcast(t *testing.T) {
	hub := NewHub(nil, nil, nil)
	gone, stays := newBrowserClient(hub, 0, 8), newBrowserClient(hub, 1, 8)
	hub.add(gone)
	hub.add(stays)

	hub.BroadcastRigs(func(int64) []Rig {
		hub.remove(gone)
		return nil
	})

	if n := len(stays.send); n != 1 {
		t.Fatalf("remaining client got %d messages, want 1", n)
	}
}

func TestBroadcastOperators_RecipientLeavesMidBroadcast(t *testing.T) {
	hub := NewHub(nil, nil, nil)
	gone, stays := newBrowserClient(hub, 0, 8), newBrowserClient(hub, 1, 8)
	hub.add(gone)
	hub.add(stays)

	hub.BroadcastOperators(func(string) string {
		hub.remove(gone)
		return ""
	})

	if n := len(stays.send); n != 1 {
		t.Fatalf("remaining client got %d messages, want 1", n)
	}
}

// trySend is what the connect handler uses for the initial state push.
func TestTrySend_AfterDisconnectAndOnFullQueue(t *testing.T) {
	hub := NewHub(nil, nil, nil)
	c := newBrowserClient(hub, 0, 1)
	hub.add(c)

	hub.trySend(c, []byte("a"))
	hub.trySend(c, []byte("b")) // full queue: dropped, client kept
	if _, ok := hub.clients[c]; !ok || len(c.send) != 1 {
		t.Fatalf("full queue: registered=%v queued=%d, want true and 1", ok, len(c.send))
	}

	hub.remove(c)
	hub.trySend(c, []byte("c")) // must not panic
}

// TestMassDisconnect_NoPanic mirrors the field case: a hotspot drops and every
// operator disappears at once, while each departure triggers the same
// re-broadcast the server does in onBrowserGone.
func TestMassDisconnect_NoPanic(t *testing.T) {
	const rounds, clients = 40, 50
	rigs := NewRigRegistry()
	rigs.AddDummy("rig-0", 14000000)

	for r := 0; r < rounds; r++ {
		var hub *Hub
		hub = NewHub(nil, func(string, string) {
			hub.BroadcastOperators(nil)
			hub.BroadcastRigs(func(cid int64) []Rig {
				return rigs.AllForContest(func(name string) ([]string, []string) {
					return hub.RigUsageForContest(name, cid)
				})
			})
		}, nil)
		cs := make([]*client, clients)
		for i := range cs {
			cs[i] = newBrowserClient(hub, i, 4*clients)
			hub.add(cs[i])
		}
		var wg sync.WaitGroup
		for _, c := range cs {
			wg.Add(1)
			go func(c *client) {
				defer wg.Done()
				hub.remove(c)
			}(c)
		}
		wg.Wait()
		if n := len(hub.clients); n != 0 {
			t.Fatalf("round %d: %d clients still registered", r, n)
		}
	}
}
