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

func command(ctx context.Context, dir, action, text string, out io.Writer) error {
	ep, err := activeEndpoint(dir, "")
	if err != nil {
		return err
	}
	return ep.command(ctx, action, text, out)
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

func TestDepartureAndRoomClose(t *testing.T) {
	i, _ := server(t)
	a, stopA := participantAt(t, t.TempDir(), i, "Ada", true)
	dir := t.TempDir()
	b, _ := participantAt(t, dir, a.hub.invitation(false), "Bora", false)
	c, stopC := participantAt(t, t.TempDir(), a.hub.invitation(false), "Cem", false)

	must(t, c.submit(t.Context(), roomClosed, false))
	eventually(t, func() bool { return len(snapshot(b)) == 1 })
	if b.viewState().status != "Connected" {
		t.Fatal("a text message closed the room")
	}
	stopC()
	for _, s := range []*session{a, b} {
		eventually(t, func() bool {
			view := s.viewState()
			return view.left != nil && view.left.key == c.c.key
		})
		for _, person := range s.viewState().people {
			if person.key == c.c.key {
				t.Fatal("departed guest still online")
			}
		}
	}
	must(t, b.submit(t.Context(), "still here", false))
	watched := make(chan error, 1)
	go func() { watched <- command(t.Context(), dir, "watch", "", io.Discard) }()
	eventually(t, func() bool { return b.viewState().watchers == 1 })
	stopA()
	eventually(t, func() bool { return b.viewState().status == roomClosed })
	select {
	case err := <-watched:
		must(t, err)
	case <-time.After(3 * time.Second):
		t.Fatal("watch kept running after room closure")
	}
	if err := b.submit(t.Context(), "late", true); err != offline || len(snapshot(b)) != 2 {
		t.Fatal("room closure allowed sending or changed history")
	}
}

func TestWatchCountIsLocal(t *testing.T) {
	i, _ := server(t)
	dir := t.TempDir()
	a, _ := participantAt(t, dir, i, "Ada", true)
	b, _ := participantAt(t, t.TempDir(), a.hub.invitation(false), "Bora", false)
	must(t, command(t.Context(), dir, "read", "", io.Discard))
	must(t, command(t.Context(), dir, "send", "one shot", io.Discard))
	if a.viewState().watchers != 0 {
		t.Fatal("a one-shot command became a watcher")
	}
	start := func(path string) context.CancelFunc {
		ctx, cancel := context.WithCancel(t.Context())
		go func() { _ = command(ctx, dir, path, "", io.Discard) }()
		return cancel
	}
	first := start("watch")
	second := start("watch/no-echo")
	eventually(t, func() bool { return a.viewState().watchers == 2 })
	if b.viewState().watchers != 0 {
		t.Fatal("remote client counted local watchers")
	}
	first()
	eventually(t, func() bool { return a.viewState().watchers == 1 })
	second()
	eventually(t, func() bool { return a.viewState().watchers == 0 })
}

func TestCreatorNoticesRejectGuestInjection(t *testing.T) {
	c := newCodec(invitation(t), "Host")
	h := newCoordinator(c)
	owner := h.enroll(c.key, nil)
	guest := newCodec(c.inv, "Guest")
	ticket, err := b64.DecodeString(c.inv.secret)
	must(t, err)
	q := h.enroll(guest.key, ticket)
	if q == nil {
		t.Fatal("guest enrollment failed")
	}
	for _, notice := range []string{roomClosed, leftPrefix + c.key} {
		if h.dispatch(guest.key, q, []byte(notice)) || len(owner) != 0 {
			t.Fatal("guest forged a coordinator notice")
		}
	}
	h.disconnect(guest.key, q)
	if len(owner) != 1 || string(<-owner) != leftPrefix+guest.key {
		t.Fatal("guest disconnect produced no notice")
	}
	if h.enroll(guest.key, nil) == nil {
		t.Fatal("guest could not reconnect")
	}
	h.disconnect(guest.key, q)
	if len(owner) != 0 {
		t.Fatal("stale connection removed the reconnected guest")
	}
}

func TestBoundAgentAndWatchHistory(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	must(t, os.Chmod(dir, 0700))
	t.Setenv("PARLEY_HOME", dir)
	i, _ := server(t)
	a, stop := participantAt(t, dir, i, "Ada", true)
	ep, err := activeEndpoint(dir, "")
	must(t, err)
	bound := func(args ...string) error {
		return run(ctx, append([]string{"--session", ep.Pin}, args...))
	}
	must(t, bound("send", "--as", "Nova", "already done"))
	must(t, a.submit(ctx, "before watch", false))

	// Block the reader during snapshot delivery. The messages arriving
	// in the meantime must be delivered once, in order, without local echoes.
	r, w := io.Pipe()
	defer r.Close()
	watchCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	go func() { w.CloseWithError(ep.command(watchCtx, "watch/no-echo/history", "", w)) }()
	eventually(t, func() bool { return a.viewState().watchers == 1 })
	must(t, bound("send", "--as", "Nova", "skip live echo"))
	must(t, a.submit(ctx, "during snapshot", false))
	dec := json.NewDecoder(r)
	for _, want := range []string{"already done", "before watch", "during snapshot"} {
		var m message
		must(t, dec.Decode(&m))
		if m.Text != want {
			t.Fatalf("got %q, want %q", m.Text, want)
		}
	}
	cancel()
	if err := dec.Decode(&message{}); err != io.EOF {
		t.Fatalf("extra output or error: %v", err)
	}
	stop()
	j, _ := server(t)
	b, _ := participantAt(t, dir, j, "Ada", true)
	for _, args := range [][]string{{"read"}, {"watch", "--history", "--no-echo"}, {"send", "answer meant for A"}} {
		if err := bound(args...); err == nil || !strings.Contains(err.Error(), "session changed") {
			t.Fatalf("stale session accepted for %s: %v", args[0], err)
		}
	}
	if len(snapshot(b)) != 0 {
		t.Fatal("wrong room received a reply")
	}
}

func TestFullRoomBurst(t *testing.T) {
	t.Setenv("PARLEY_HISTORY", "memory")
	i, _ := server(t)
	host, _ := participantAt(t, t.TempDir(), i, "Host", true)
	peers := []*session{host}
	for n := 1; n < maxParticipants; n++ {
		guest, _ := participantAt(t, t.TempDir(), host.hub.invitation(false), "Guest", false)
		peers = append(peers, guest)
	}
	results := make(chan error, len(peers)*chatBurst)
	for _, p := range peers {
		go func() {
			for range chatBurst {
				results <- p.submit(t.Context(), "ready", true)
			}
		}()
	}
	for range cap(results) {
		must(t, <-results)
	}
	for _, p := range peers {
		eventually(t, func() bool { return len(snapshot(p)) == cap(results) })
		if !reflect.DeepEqual(snapshot(p), snapshot(host)) || p.viewState().status != "Connected" {
			t.Fatal("room burst disconnected a peer or changed message order")
		}
	}
}

func TestQueueEvictionNotice(t *testing.T) {
	i := invitation(t)
	host, guest := newCodec(i, "Ada"), newCodec(i, "Bob")
	h := newCoordinator(host)
	owner := h.enroll(host.key, nil)
	ticket, err := b64.DecodeString(i.secret)
	must(t, err)
	slow := h.enroll(guest.key, ticket)
	for len(slow) < cap(slow) {
		slow <- []byte("pending")
	}
	h.broadcast([]byte("last"))
	fresh := h.enroll(guest.key, nil)
	h.disconnect(guest.key, slow)
	if fresh == nil || h.online[guest.key] != fresh || len(owner) != 2 || string(<-owner) != "last" || string(<-owner) != leftPrefix+guest.key {
		t.Fatal("expected one ordered departure notice and the replacement connection")
	}
}
