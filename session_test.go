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

	"github.com/coder/websocket"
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
	go serve(t.Context(), ln, cert, h)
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
	b, _ := participantAt(t, dirB, i, "Fethi", false)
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
		ok := s.people[a.c.key].agent && s.people[b.c.key].agent
		s.mu.Unlock()
		if !ok {
			t.Fatal("missing presence")
		}
	}
}

func TestReconnectReplayAndExpiry(t *testing.T) {
	i, r := server(t)
	r.grace = 2 * time.Second
	dir := t.TempDir()
	s, stop := participantAt(t, dir, i, "Mert", true)
	ctx := t.Context()
	bad := i
	bad.pin = b64.EncodeToString(random(32))
	if c, err := (&session{c: newCodec(bad, "Test")}).dial(ctx, false); err == nil {
		c.CloseNow()
		t.Fatal("bad pin accepted")
	}
	wrong := i
	wrong.secret = b64.EncodeToString(random(32))
	if _, err := (&session{c: newCodec(wrong, "Test")}).dial(ctx, false); err != expired {
		t.Fatal("wrong admission key accepted")
	}
	publisher := &session{c: newCodec(i, "Peer")}
	send := func(c *websocket.Conn, b []byte) {
		timeout, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		must(t, c.Write(timeout, websocket.MessageBinary, b))
	}
	conn, err := publisher.dial(ctx, false)
	must(t, err)
	b, _, err := publisher.c.seal("chat", "once", false)
	must(t, err)
	send(conn, b)
	send(conn, b)
	eventually(t, func() bool { return len(snapshot(s)) == 1 })
	r.mu.Lock()
	for p := range r.rooms[i.id].members {
		p.stop()
	}
	r.mu.Unlock()
	conn.CloseNow()
	status := func() string { s.mu.Lock(); defer s.mu.Unlock(); return s.status }
	eventually(t, func() bool { return status() == "Reconnecting" })
	if err = s.submit(ctx, "offline", true); err != offline {
		t.Fatal("offline send queued")
	}
	eventually(t, func() bool { return status() == "Connected" })
	conn, err = publisher.dial(ctx, false)
	must(t, err)
	send(conn, b)
	must(t, s.submit(ctx, "after reconnect", true))
	if len(snapshot(s)) != 2 {
		t.Fatal("replay accepted after reconnect")
	}
	stop()
	s, stop = participantAt(t, dir, i, "Mert", false)
	send(conn, b)
	newer, _, err := publisher.c.seal("chat", "after restart", true)
	must(t, err)
	send(conn, newer)
	eventually(t, func() bool { return len(snapshot(s)) >= 3 })
	if events := snapshot(s); len(events) != 3 || events[2].Text != "after restart" {
		t.Fatal("replay after restart")
	}
	r.mu.Lock()
	r.grace = 40 * time.Millisecond
	r.mu.Unlock()
	stop()
	conn.CloseNow()
	eventually(t, func() bool { r.mu.Lock(); defer r.mu.Unlock(); return len(r.rooms) == 0 })
	if _, err := publisher.dial(ctx, false); err != expired {
		t.Fatal("expired room reopened")
	}
	var md bytes.Buffer
	must(t, exportHistory(dir, i.id, &md))
	if !strings.Contains(md.String(), "after restart") {
		t.Fatal("local history expired")
	}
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
