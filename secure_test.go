package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"sync"
	"testing"
	"time"
)

func TestAtomicRedemption(t *testing.T) {
	i, _ := server(t)
	a, _ := participantAt(t, t.TempDir(), i, "Host", true)
	guest := a.hub.invitation(false)
	ctx := t.Context()
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, name := range []string{"One", "Two"} {
		wg.Go(func() {
			s := &session{c: newCodec(guest, name)}
			conn, err := s.dial(ctx, true)
			if conn != nil {
				defer conn.CloseNow()
			}
			results <- err
		})
	}
	wg.Wait()
	wins := 0
	for range 2 {
		err := <-results
		if err == nil {
			wins++
		} else if err != denied {
			t.Fatal(err)
		}
	}
	if wins != 1 {
		t.Fatal("ticket did not admit exactly one client")
	}
	prev := a.hub.invitation(false)
	next := a.hub.invitation(true)
	if a.hub.current(prev.secret) || next.secret == prev.secret {
		t.Fatal("rotation did not revoke ticket")
	}
	s := &session{c: newCodec(prev, "Old")}
	if _, err := s.dial(ctx, true); err != denied {
		t.Fatal("expected replaced ticket rejection", err)
	}
	a.hub.mu.Lock()
	a.hub.until = time.Now().Add(-time.Second)
	a.hub.mu.Unlock()
	s.c = newCodec(next, "Late")
	if _, err := s.dial(ctx, true); err != denied {
		t.Fatal("expected expired ticket rejection", err)
	}
}

func TestFreshTLSAndBinding(t *testing.T) {
	i, r := server(t)
	a, stop := participantAt(t, t.TempDir(), i, "Owner", true)
	ctx := t.Context()
	guest := a.hub.invitation(false)
	s := &session{c: newCodec(guest, "First")}
	dial := func(first bool) (*link, []byte) {
		l, err := s.dial(ctx, first)
		must(t, err)
		cs := l.stream.ConnectionState()
		if cs.Version != tls.VersionTLS13 || cs.DidResume || cs.CurveID == 0 {
			t.Fatal("expected a full ephemeral TLS handshake")
		}
		binding, err := cs.ExportKeyingMaterial("room-test", nil, 32)
		must(t, err)
		return l, binding
	}
	l, x := dial(true)
	msg, _, err := s.c.sign("chat", "only once", false)
	must(t, err)
	must(t, l.send(msg))
	must(t, l.send(msg))
	eventually(t, func() bool { return len(snapshot(a)) == 1 })
	forged, _, err := newCodec(guest, "Other").sign("chat", "wrong connection", false)
	must(t, err)
	must(t, l.send(forged))
	eventually(t, func() bool { a.hub.mu.Lock(); defer a.hub.mu.Unlock(); return a.hub.online[s.c.key] == nil })
	l.CloseNow()
	s.c.inv.secret = b64.EncodeToString(random(32))
	l, y := dial(false)
	if bytes.Equal(x, y) {
		t.Fatal("session secrets reused")
	}
	must(t, l.send(msg))
	next, _, err := s.c.sign("chat", "next", false)
	must(t, err)
	must(t, l.send(next))
	eventually(t, func() bool { return len(snapshot(a)) >= 2 })
	if events := snapshot(a); len(events) != 2 || events[1].Text != "next" {
		t.Fatal("wrong key or replay accepted")
	}
	l.CloseNow()
	r.mu.Lock()
	r.grace = 40 * time.Millisecond
	r.mu.Unlock()
	stop()
	eventually(t, func() bool { r.mu.Lock(); defer r.mu.Unlock(); return len(r.rooms) == 0 })
}

func TestWrongCreator(t *testing.T) {
	i, _ := server(t)
	impostor, _, err := ephemeral()
	must(t, err)
	i.owner = &impostor
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	if _, err := openRoom(ctx, t.TempDir(), i, "Host", true); err != handshakeError {
		t.Fatal("unpinned TLS creator accepted", err)
	}
}

func TestChatRateRefill(t *testing.T) {
	var r chatRate
	now := time.Now()
	for range chatBurst {
		if !r.allow(now, chatBurst) {
			t.Fatal("early rate limit")
		}
	}
	if r.allow(now.Add(time.Second-time.Nanosecond), chatBurst) || !r.allow(now.Add(time.Second), chatBurst) || r.allow(now.Add(time.Second), chatBurst) {
		t.Fatal("expected exactly one new slot per second")
	}
	for range chatBurst {
		if !r.allow(now.Add(time.Hour), chatBurst) {
			t.Fatal("did not recover after idle")
		}
	}
}

func TestCreatorEnforcesChatLimit(t *testing.T) {
	i := invitation(t)
	c := newCodec(i, "Mert")
	h := newCoordinator(c)
	q := h.enroll(c.key, nil)
	send := func(kind, text string, agent bool) bool {
		frame, _, err := c.sign(kind, text, agent)
		must(t, err)
		return h.dispatch(c.key, q, frame)
	}
	for n := range chatBurst + 1 {
		if !send("here", "", false) || !send("chat", "burst", n%2 == 0) {
			t.Fatal("presence should not count as a message")
		}
	}
	h.disconnect(c.key, q)
	q = h.enroll(c.key, nil)
	defer h.disconnect(c.key, q)
	if !send("hello", "", false) || send("chat", "over quota", true) || len(q) != 1 {
		t.Fatal("reconnect reset quota or blocked presence")
	}
}
