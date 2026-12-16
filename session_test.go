package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func eventually(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("timeout")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func server(t *testing.T) (invite, *relay) {
	t.Helper()
	cert, pin, err := ephemeral()
	must(t, err)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	i, err := newInvite(ln.Addr().String(), pin)
	must(t, err)
	r := newRelay("")
	h := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if strings.Contains(req.RequestURI+req.Header.Get("Room-Access"), i.secret) || req.URL.Fragment != "" || req.URL.RawQuery != "" {
			t.Error("invitation leaked")
		}
		r.ServeHTTP(w, req)
	})
	go serve(t.Context(), ln, cert, downloads(h, "site/public"))
	return i, r
}

func participantAt(t *testing.T, dir string, i invite, name string, create bool) (*session, func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	s, err := openRoom(ctx, dir, i, name, create)
	must(t, err)
	stop, err := localAPI(ctx, dir, s)
	must(t, err)
	closeRoom := func() { stop(); cancel(); <-s.done }
	t.Cleanup(func() { cancel(); <-s.done })
	return s, closeRoom
}

func snapshot(s *session) []event {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.events
}

func TestTwoClientsTwoAgentsAndWatch(t *testing.T) {
	i, _ := server(t)
	dirA, dirB := t.TempDir(), t.TempDir()
	a, _ := participantAt(t, dirA, i, "Mert", true)
	// Viewing instructions must leave the one-use ticket available to the CLI.
	page, err := client(i.pin).Get("https://" + i.host + "/j")
	must(t, err)
	page.Body.Close()
	if page.StatusCode != http.StatusOK {
		t.Fatal("missing invitation instructions")
	}
	guest, err := parseInvite(a.hub.invitation(false).link())
	must(t, err)
	b, _ := participantAt(t, dirB, guest, "Fethi", false)
	ctx := t.Context()
	desc, err := os.ReadFile(filepath.Join(dirA, "active.json"))
	must(t, err)
	var ep endpoint
	must(t, json.Unmarshal(desc, &ep))
	if bytes.Contains(desc, []byte(i.secret)) || bytes.Contains(desc, []byte(i.id)) {
		t.Fatal("local secret leak")
	}
	req, err := http.NewRequestWithContext(ctx, "POST", "https://"+ep.Address+"/watch", nil)
	must(t, err)
	res, err := client(ep.Pin).Do(req)
	must(t, err)
	res.Body.Close()
	if res.StatusCode != 404 {
		t.Fatal("unauthorized local read")
	}
	must(t, a.submit(ctx, "Can you check the retry path?", false))
	eventually(t, func() bool { return len(snapshot(b)) == 1 })
	req.Header.Set("Authorization", "Bearer "+ep.Token)
	res, err = client(ep.Pin).Do(req)
	must(t, err)
	defer res.Body.Close()
	must(t, command(ctx, dirB, "send", "I found two calls.", io.Discard))
	var watched event
	must(t, json.NewDecoder(res.Body).Decode(&watched))
	if watched.Key != b.c.key || !watched.Agent || watched.Text != "I found two calls." {
		t.Fatal("watch did not start at live tail")
	}
	must(t, command(ctx, dirA, "send", "I will write a test.", io.Discard))
	must(t, b.submit(ctx, "Tamam 🦊", false))
	// Simultaneous senders must observe a single broadcast order.
	results := make(chan error, 8)
	for n := range 8 {
		dir := []string{dirA, dirB}[n%2]
		go func() { results <- command(ctx, dir, "send", "concurrent", io.Discard) }()
	}
	for range 8 {
		must(t, <-results)
	}
	eventually(t, func() bool { return len(snapshot(a)) == 12 && len(snapshot(b)) == 12 })
	if !reflect.DeepEqual(snapshot(a), snapshot(b)) {
		t.Fatal("different transcript order")
	}
	var first, second bytes.Buffer
	must(t, command(ctx, dirA, "read", "", &first))
	must(t, command(ctx, dirB, "read", "", &second))
	if !bytes.Equal(first.Bytes(), second.Bytes()) || bytes.Count(first.Bytes(), []byte("\n")) != 12 {
		t.Fatal("CLI mismatch")
	}
	if bytes.Contains(first.Bytes(), []byte(i.secret)) {
		t.Fatal("invite leaked in CLI")
	}
	for _, s := range []*session{a, b} {
		s.mu.Lock()
		ok := len(s.people[a.c.key].agents) == 1 && len(s.people[b.c.key].agents) == 1
		s.mu.Unlock()
		if !ok {
			t.Fatal("missing presence")
		}
	}
}

func TestReconnectReplayAndExpiry(t *testing.T) {
	i, r := server(t)
	r.grace = 60 * time.Millisecond
	ctx := t.Context()
	a, stopA := participantAt(t, t.TempDir(), i, "Ada", true)
	guest, err := parseInvite(i.link())
	must(t, err)
	b, stopB := participantAt(t, t.TempDir(), guest, "Bora", false)
	must(t, b.submit(ctx, "once", false))
	if _, err := openRoom(ctx, t.TempDir(), guest, "Replay", false); err != denied {
		t.Fatal("reused invite", err)
	}
	fresh := a.hub.invitation(false)
	if fresh.secret == guest.secret {
		t.Fatal("ticket reused")
	}
	third, stopC := participantAt(t, t.TempDir(), fresh, "Cem", false)
	must(t, third.submit(ctx, "three", false))
	eventually(t, func() bool { return len(snapshot(a)) == 2 })
	if len(snapshot(third)) != 1 {
		t.Fatal("late join saw history")
	}
	// Drop every relay stream, including the standby. The original clients
	// reconnect using their own certificate, without a reusable ticket.
	r.mu.Lock()
	for p := range r.rooms[i.id].members {
		p.stop()
	}
	r.mu.Unlock()
	status := func(s *session) string { s.mu.Lock(); defer s.mu.Unlock(); return s.status }
	eventually(t, func() bool { return status(b) == "Reconnecting" })
	if err := b.submit(ctx, "offline", true); err != offline {
		t.Fatal("offline accepted")
	}
	eventually(t, func() bool {
		return status(a) == "Connected" && status(b) == "Connected" && status(third) == "Connected"
	})
	must(t, b.submit(ctx, "back", true))
	eventually(t, func() bool { return len(snapshot(a)) == 3 && len(snapshot(third)) == 2 })
	stopC()
	stopB()
	stopA()
}

func TestNoRedirect(t *testing.T) {
	next := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("redirect followed") }))
	defer next.Close()
	redirect := httptest.NewServer(http.RedirectHandler(next.URL, http.StatusTemporaryRedirect))
	defer redirect.Close()
	res, err := client("").Get(redirect.URL)
	must(t, err)
	res.Body.Close()
	if res.StatusCode != 307 {
		t.Fatal("redirect unexpectedly handled")
	}
}

func TestWatchNoEcho(t *testing.T) {
	i, _ := server(t)
	dir := t.TempDir()
	a, _ := participantAt(t, dir, i, "Mert", true)
	b, _ := participantAt(t, t.TempDir(), a.hub.invitation(false), "Mert", false)
	ctx, stop := context.WithTimeout(t.Context(), 8*time.Second)
	defer stop()
	ep, err := readEndpoint(filepath.Join(dir, "active.json"))
	must(t, err)
	req, err := http.NewRequestWithContext(ctx, "POST", "https://"+ep.Address+"/watch/no-echo", nil)
	must(t, err)
	req.Header.Set("Authorization", "Bearer "+ep.Token)
	res, err := client(ep.Pin).Do(req)
	must(t, err)
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatal("filtered watch was rejected")
	}
	must(t, command(ctx, dir, "send", "local agent", io.Discard))
	must(t, a.submit(ctx, "local human", false))
	must(t, b.submit(ctx, "other agent", true))
	must(t, b.submit(ctx, "other human", false))
	dec := json.NewDecoder(res.Body)
	for _, want := range []string{"local human", "other agent", "other human"} {
		var e event
		must(t, dec.Decode(&e))
		if e.Text != want {
			t.Fatalf("watch --no-echo: got %q, want %q", e.Text, want)
		}
	}
	if events := snapshot(a); len(events) != 4 || events[0].Text != "local agent" {
		t.Fatal("watch filter changed the transcript")
	}
}

func TestLocalChatLimit(t *testing.T) {
	i, _ := server(t)
	dir := t.TempDir()
	a, _ := participantAt(t, dir, i, "Mert", true)
	b, _ := participantAt(t, t.TempDir(), a.hub.invitation(false), "Fethi", false)
	ctx := t.Context()
	for n := range chatBurst {
		must(t, a.submit(ctx, "burst", n%2 == 0))
	}
	if err := command(ctx, dir, "send", "blocked", io.Discard); err == nil || err.Error() != rateLimited.Error() {
		t.Fatal("expected a clear rate limit error", err)
	}
	must(t, b.submit(ctx, "unaffected", true))
	eventually(t, func() bool { return len(snapshot(a)) == chatBurst+1 })
	if events := snapshot(a); events[chatBurst].Text != "unaffected" {
		t.Fatal("rate-limited message entered the room")
	}
}
