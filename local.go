package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

type endpoint struct{ Address, Pin, Token string }

func readEndpoint(path string) (endpoint, error) {
	var ep endpoint
	b, err := readPrivate(path, 512)
	if err != nil {
		return ep, err
	}
	if json.Unmarshal(b, &ep) != nil || !validKey(ep.Pin) || !validKey(ep.Token) {
		return endpoint{}, unsafeState
	}
	addr, err := netip.ParseAddrPort(ep.Address)
	if err != nil || addr.Addr().String() != "127.0.0.1" || addr.Port() == 0 || ep.Address != addr.String() {
		return endpoint{}, unsafeState
	}
	canonical, _ := json.Marshal(ep)
	if !bytes.Equal(b, canonical) {
		return endpoint{}, unsafeState
	}
	return ep, nil
}

func localAPI(ctx context.Context, dir string, s *session) (func(), error) {
	cert, pin, err := ephemeral()
	if err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	ep := endpoint{ln.Addr().String(), pin, b64.EncodeToString(random(32))}
	path := filepath.Join(dir, "active.json")
	published, err := ep.publish(path)
	if err != nil {
		ln.Close()
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	go serve(ctx, ln, cert, ep.handler(s))
	return func() {
		cancel()
		removePrivate(path, published)
	}, nil
}

// Only the process holding active.lock may replace a stale descriptor.
func (ep endpoint) publish(path string) (os.FileInfo, error) {
	previous, err := privateStat(path)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if previous != nil {
		if _, err := readEndpoint(path); err != nil {
			return nil, err
		}
		if err := removePrivate(path, previous); err != nil {
			return nil, err
		}
	}
	b, _ := json.Marshal(ep)
	if err := writePrivate(path, b); err != nil {
		return nil, err
	}
	return privateStat(path)
}

func (ep endpoint) accepts(r *http.Request) bool {
	if r.Method != "POST" || !plainPath(r) || len(r.Header.Values("Origin")) != 0 {
		return false
	}
	if len(r.Header.Values("Authorization")) != 1 || (r.URL.Path != "/send" && r.ContentLength != 0) {
		return false
	}
	return equal(r.Header.Get("Authorization"), "Bearer "+ep.Token)
}

func (ep endpoint) handler(s *session) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !ep.accepts(r) {
			http.NotFound(w, r)
			return
		}
		switch r.URL.Path {
		case "/send":
			s.serveSend(w, r)
		case "/read", "/watch", "/watch/no-echo":
			s.serveTranscript(w, r)
		default:
			http.NotFound(w, r)
		}
	})
}

func (s *session) serveSend(w http.ResponseWriter, r *http.Request) {
	http.NewResponseController(w).SetReadDeadline(time.Now().Add(5 * time.Second))
	data, err := io.ReadAll(io.LimitReader(r.Body, maxText+1))
	if err != nil || len(data) > maxText || !utf8.Valid(data) {
		http.Error(w, "invalid text", http.StatusBadRequest)
		return
	}
	if err := s.submit(r.Context(), string(data), true); err != nil {
		status := http.StatusConflict
		if err == rateLimited {
			status = http.StatusTooManyRequests
		}
		http.Error(w, err.Error(), status)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Count authorized local streams only. A send alone says nothing about
// whether an agent is still watching the room.
func (s *session) changeWatchers(delta int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.watchers += delta
	s.notify()
}

func (s *session) serveTranscript(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/x-ndjson")
	rc := http.NewResponseController(w)
	noEcho := r.URL.Path == "/watch/no-echo"
	enc := json.NewEncoder(w)
	write := func(events []event) error {
		for _, e := range events {
			if noEcho && e.Agent && e.Key == s.c.key {
				continue
			}
			if err := enc.Encode(e.message()); err != nil {
				return err
			}
		}
		return nil
	}

	watch := r.URL.Path == "/watch" || noEcho
	events, changed := s.transcript()
	pos := 0
	if watch {
		// Capture the live tail before showing the watcher in the UI.
		pos = len(events)
		s.changeWatchers(1)
		defer s.changeWatchers(-1)
	}
	for {
		if pos < len(events) {
			rc.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if write(events[pos:]) != nil {
				return
			}
			pos = len(events)
		}
		if !watch || rc.Flush() != nil {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-s.done:
			// Shutdown can race the last notification. Drain it once.
			final, _ := s.transcript()
			write(final[pos:])
			return
		case <-changed:
			events, changed = s.transcript()
		}
	}
}

func command(ctx context.Context, dir, action, text string, out io.Writer) error {
	ep, err := readEndpoint(filepath.Join(dir, "active.json"))
	if err != nil {
		return offline
	}
	req, err := http.NewRequestWithContext(ctx, "POST", "https://"+ep.Address+"/"+action, strings.NewReader(text))
	if err != nil {
		return offline
	}
	req.Header.Set("Authorization", "Bearer "+ep.Token)
	c := client(ep.Pin)
	if action != "watch" && action != "watch/no-echo" {
		c.Timeout = 15 * time.Second
	}
	res, err := c.Do(req)
	if err != nil {
		if action == "send" {
			return uncertain
		}
		return offline
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(res.Body, 180))
		if len(data) == 0 {
			return offline
		}
		return errors.New(strings.TrimSpace(clean(string(data))))
	}
	_, err = io.Copy(out, res.Body)
	if ctx.Err() != nil {
		return nil
	}
	return err
}
