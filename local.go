package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

type endpoint struct{ Address, Pin, Token string }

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
	os.Remove(path) // Only the process holding active.lock may publish a descriptor.
	b, _ := json.Marshal(ep)
	if err = writePrivate(path, b); err != nil {
		ln.Close()
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	go serve(ctx, ln, cert, ep.handler(s))
	return func() { cancel(); os.Remove(path) }, nil
}

func (ep endpoint) handler(s *session) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.Header.Get("Origin") != "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+ep.Token)) != 1 {
			http.NotFound(w, r)
			return
		}
		rc := http.NewResponseController(w)
		switch r.URL.Path {
		case "/send":
			rc.SetReadDeadline(time.Now().Add(5 * time.Second))
			data, err := io.ReadAll(io.LimitReader(r.Body, maxText+1))
			if err != nil || len(data) > maxText || !utf8.Valid(data) {
				http.Error(w, "invalid text", 400)
				return
			}
			if err = s.submit(r.Context(), string(data), true); err != nil {
				http.Error(w, err.Error(), 409)
				return
			}
			w.WriteHeader(204)
		case "/read", "/watch":
			watch := r.URL.Path == "/watch"
			w.Header().Set("Content-Type", "application/x-ndjson")
			enc := json.NewEncoder(w)
			s.mu.Lock()
			pos := 0
			if watch {
				pos = len(s.events)
			}
			for {
				events, changed := s.events[pos:], s.changed
				pos = len(s.events)
				s.mu.Unlock()
				if len(events) > 0 {
					rc.SetWriteDeadline(time.Now().Add(10 * time.Second))
				}
				for _, e := range events {
					if enc.Encode(e) != nil {
						return
					}
				}
				if !watch || rc.Flush() != nil {
					return
				}
				select {
				case <-r.Context().Done():
					return
				case <-s.done:
					s.mu.Lock()
					tail := s.events[pos:]
					s.mu.Unlock()
					for _, e := range tail {
						if enc.Encode(e) != nil {
							return
						}
					}
					return
				case <-changed:
					s.mu.Lock()
				}
			}
		default:
			http.NotFound(w, r)
		}
	})
}

func command(ctx context.Context, dir, action, text string, out io.Writer) error {
	b, err := os.ReadFile(filepath.Join(dir, "active.json"))
	var ep endpoint
	if err != nil || json.Unmarshal(b, &ep) != nil || !validKey(ep.Pin) || !validKey(ep.Token) {
		return offline
	}
	addr, err := net.ResolveTCPAddr("tcp", ep.Address)
	if err != nil || !addr.IP.IsLoopback() {
		return offline
	}
	req, err := http.NewRequestWithContext(ctx, "POST", "https://"+addr.String()+"/"+action, strings.NewReader(text))
	if err != nil {
		return offline
	}
	req.Header.Set("Authorization", "Bearer "+ep.Token)
	c := client(ep.Pin)
	if action != "watch" {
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
