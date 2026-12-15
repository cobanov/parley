package main

import (
	"context"
	"crypto/subtle"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

const lifetime = 6 * time.Hour

type peer struct {
	out  chan []byte
	stop context.CancelFunc
}

type channel struct {
	token   string
	members map[*peer]bool
	idle    *time.Timer
	ttl     *time.Timer
}

type relay struct {
	mu     sync.Mutex
	rooms  map[string]*channel
	single string
	slots  chan struct{}
	grace  time.Duration
}

func newRelay(single string) *relay {
	return &relay{rooms: map[string]*channel{}, single: single, slots: make(chan struct{}, 512), grace: time.Minute}
}

func (r *relay) expire(id string, ch *channel, emptyOnly bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.rooms[id] != ch || emptyOnly && len(ch.members) > 0 {
		return
	}
	delete(r.rooms, id)
	ch.ttl.Stop()
	for p := range ch.members {
		p.stop()
	}
}

func (r *relay) admit(id, token string, create bool, p *peer) *channel {
	r.mu.Lock()
	defer r.mu.Unlock()
	ch := r.rooms[id]
	if r.single != "" && r.single != id {
		return nil
	}
	if create {
		if ch != nil || len(r.rooms) >= 128 {
			return nil
		}
		ch = &channel{token: token, members: map[*peer]bool{}}
		r.rooms[id] = ch
		ch.ttl = time.AfterFunc(lifetime, func() { r.expire(id, ch, false) })
	}
	if ch == nil || subtle.ConstantTimeCompare([]byte(token), []byte(ch.token)) != 1 || len(ch.members) >= 16 {
		return nil
	}
	if ch.idle != nil {
		ch.idle.Stop()
	}
	ch.members[p] = true
	return ch
}

func (r *relay) leave(id string, ch *channel, p *peer) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(ch.members, p)
	if len(ch.members) == 0 && r.rooms[id] == ch {
		ch.idle = time.AfterFunc(r.grace, func() { r.expire(id, ch, true) })
	}
}

func (r *relay) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	id := strings.TrimPrefix(req.URL.Path, "/r/")
	token := req.Header.Get("Room-Access")
	if !strings.HasPrefix(req.URL.Path, "/r/") || !validID(id) || !validKey(token) || req.Header.Get("Origin") != "" || !strings.EqualFold(req.Header.Get("Upgrade"), "websocket") {
		http.NotFound(w, req)
		return
	}
	select {
	case r.slots <- struct{}{}:
		defer func() { <-r.slots }()
	default:
		w.WriteHeader(503)
		return
	}
	ctx, stop := context.WithCancel(req.Context())
	defer stop()
	p := &peer{make(chan []byte, 64), stop}
	ch := r.admit(id, token, req.Header.Get("Room-Create") == "1", p)
	if ch == nil {
		w.WriteHeader(403)
		return
	}
	defer r.leave(id, ch, p)
	c, err := websocket.Accept(w, req, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(maxFrame)
	go func() {
		defer stop()
		for {
			select {
			case <-ctx.Done():
				return
			case b := <-p.out:
				timeout, cancel := context.WithTimeout(ctx, 4*time.Second)
				err := c.Write(timeout, websocket.MessageBinary, b)
				cancel()
				if err != nil {
					return
				}
			}
		}
	}()
	start := time.Now()
	n := 0
	for {
		timeout, cancel := context.WithTimeout(ctx, 50*time.Second)
		typ, b, err := c.Read(timeout)
		cancel()
		if err != nil || typ != websocket.MessageBinary || len(b) < 28 {
			return
		}
		if time.Since(start) >= time.Second {
			start = time.Now()
			n = 0
		}
		n++
		if n > 24 {
			return
		}
		// A single enqueue order, including echoes. No network I/O under lock.
		r.mu.Lock()
		for m := range ch.members {
			select {
			case m.out <- b:
			default:
				m.stop()
			}
		}
		r.mu.Unlock()
	}
}

func localAddress() string {
	ifaces, _ := net.Interfaces()
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagBroadcast == 0 {
			continue
		}
		addrs, _ := iface.Addrs()
		for _, a := range addrs {
			if prefix, err := netip.ParsePrefix(a.String()); err == nil && prefix.Addr().Is4() && prefix.Addr().IsPrivate() {
				return prefix.Addr().String()
			}
		}
	}
	return "127.0.0.1"
}

func hostRoom(ctx context.Context, external, ip string) (invite, error) {
	if external == "" && ip == "" {
		external = publicRelay
	}
	if external != "" && external != "local" {
		return newInvite(external, "")
	}
	if ip == "" {
		ip = localAddress()
	}
	a, err := netip.ParseAddr(ip)
	if err != nil || (!a.IsLoopback() && !a.IsPrivate()) {
		return invite{}, errors.New("ROOM_HOST must be a private or loopback IP")
	}
	cert, pin, err := ephemeral()
	if err != nil {
		return invite{}, err
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(ip, "0"))
	if err != nil {
		return invite{}, err
	}
	i, err := newInvite(ln.Addr().String(), pin)
	if err != nil {
		ln.Close()
		return invite{}, err
	}
	go serve(ctx, ln, cert, newRelay(i.id))
	return i, nil
}

func hostRelay(ctx context.Context, addr, crt, key string) error {
	cert, err := tls.LoadX509KeyPair(crt, key)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	return serve(ctx, ln, cert, downloads(newRelay(""), os.Getenv("ROOM_DOWNLOADS")))
}
