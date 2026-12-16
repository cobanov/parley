package main

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

const (
	lifetime           = 6 * time.Hour
	maxParticipants    = 16
	maxFramesPerSecond = 96
)

// Each pair is one byte stream between a guest and the creator. The relay
// does not terminate the inner TLS connection or see the redemption ticket.
type peer struct {
	host   bool
	stop   context.CancelFunc
	paired chan *peer
	conn   *websocket.Conn
}

type channel struct {
	token, owner string
	members      map[*peer]bool
	waiting      []*peer
	idle, ttl    *time.Timer
}

type relay struct {
	mu     sync.Mutex
	rooms  map[string]*channel
	single string
	slots  chan struct{}
	grace  time.Duration
}

func newRelay(single string) *relay {
	return &relay{
		rooms:  make(map[string]*channel),
		single: single,
		slots:  make(chan struct{}, 512),
		grace:  time.Minute,
	}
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

func (r *relay) admit(id, token, owner string, create bool, p *peer) *channel {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.single != "" && r.single != id {
		return nil
	}
	ch := r.rooms[id]
	if create {
		if !p.host || ch != nil || len(r.rooms) >= 128 {
			return nil
		}
		ch = &channel{token: token, owner: owner, members: map[*peer]bool{}}
		r.rooms[id] = ch
		ch.ttl = time.AfterFunc(lifetime, func() { r.expire(id, ch, false) })
	}
	if ch == nil || !equal(token, ch.token) || p.host && !equal(owner, ch.owner) {
		return nil
	}
	limit := maxParticipants
	if p.host {
		limit++ // The creator keeps one standby socket for the next pair.
	}
	sameSide := 0
	for m := range ch.members {
		if m.host == p.host {
			sameSide++
		}
	}
	if sameSide >= limit {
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
	for idx, m := range ch.waiting {
		if m == p {
			ch.waiting = append(ch.waiting[:idx], ch.waiting[idx+1:]...)
			break
		}
	}
	if len(ch.members) == 0 && r.rooms[id] == ch {
		ch.idle = time.AfterFunc(r.grace, func() { r.expire(id, ch, true) })
	}
}

func (r *relay) pair(ch *channel, p *peer) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for idx, m := range ch.waiting {
		if p.host != m.host {
			ch.waiting = append(ch.waiting[:idx], ch.waiting[idx+1:]...)
			p.paired <- m
			m.paired <- p
			return
		}
	}
	ch.waiting = append(ch.waiting, p)
}

// Keep invalid upgrades out of the room table. Preserve HTTP 403 for a
// well-formed request refused by admit, which stops client retries.
func validUpgrade(req *http.Request) bool {
	h := req.Header
	if req.Method != "GET" || !req.ProtoAtLeast(1, 1) || !plainPath(req) || req.ContentLength != 0 || len(h.Values("Origin")) != 0 {
		return false
	}
	for _, name := range []string{
		"Room-Access", "Room-Owner", "Room-Create", "Room-Version",
		"Sec-WebSocket-Key", "Sec-WebSocket-Version", "Upgrade",
	} {
		if len(h.Values(name)) > 1 {
			return false
		}
	}
	if len(h.Values("Room-Create")) != 0 && h.Get("Room-Create") != "1" {
		return false
	}
	if len(h.Values("Room-Owner")) != 0 && !validKey(h.Get("Room-Owner")) {
		return false
	}
	key, err := base64.StdEncoding.Strict().DecodeString(h.Get("Sec-WebSocket-Key"))
	if err != nil || len(key) != 16 || h.Get("Sec-WebSocket-Version") != "13" || !strings.EqualFold(h.Get("Upgrade"), "websocket") {
		return false
	}
	for _, v := range h.Values("Connection") {
		for part := range strings.SplitSeq(v, ",") {
			if strings.EqualFold(strings.TrimSpace(part), "upgrade") {
				return true
			}
		}
	}
	return false
}

func (r *relay) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	id, roomPath := strings.CutPrefix(req.URL.Path, "/r/")
	token, owner := req.Header.Get("Room-Access"), req.Header.Get("Room-Owner")
	if !validUpgrade(req) || req.Header.Get("Room-Version") != "2" || !roomPath || !validID(id) || !validKey(token) {
		http.NotFound(w, req)
		return
	}
	select {
	case r.slots <- struct{}{}:
		defer func() { <-r.slots }()
	default:
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	ctx, stop := context.WithCancel(req.Context())
	defer stop()
	p := &peer{host: owner != "", stop: stop, paired: make(chan *peer, 1)}
	create := req.Header.Get("Room-Create") == "1"
	ch := r.admit(id, token, owner, create, p)
	if ch == nil {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	defer r.leave(id, ch, p)
	c, err := websocket.Accept(w, req, nil)
	if err != nil {
		if create {
			r.expire(id, ch, false)
		}
		return
	}
	defer c.CloseNow()
	p.conn = c
	c.SetReadLimit(maxFrame)
	// A host waits with an empty stream. Each side has one reader.
	if p.host && c.Write(ctx, websocket.MessageBinary, []byte("ready")) != nil {
		return
	}

	// Start reading before pairing so a closed creator cannot leave a
	// phantom standby connection behind.
	frames := make(chan []byte, 1)
	eof := make(chan struct{})
	go readFrames(ctx, c, frames, eof)
	r.pair(ch, p)
	other := p.waitForPair(ctx, eof)
	if other == nil {
		return
	}
	defer other.stop()
	if !p.host && other.conn.Write(ctx, websocket.MessageBinary, []byte("paired")) != nil {
		return
	}
	forwardFrames(ctx, other.conn, frames, p.host)
}

func (p *peer) waitForPair(ctx context.Context, eof <-chan struct{}) *peer {
	wait := 8 * time.Second
	if p.host {
		wait = 35 * time.Second
	}
	select {
	case other := <-p.paired:
		return other
	case <-ctx.Done():
	case <-eof:
	case <-time.After(wait):
	}
	return nil
}

// EOF stops a waiting peer. After pairing, drain the buffered frame before
// stopping the reverse stream so a final admission refusal reaches the guest.
func readFrames(ctx context.Context, from *websocket.Conn, frames chan<- []byte, eof chan<- struct{}) {
	defer close(eof)
	defer close(frames)
	for {
		timeout, cancel := context.WithTimeout(ctx, 55*time.Second)
		typ, frame, err := from.Read(timeout)
		cancel()
		if err != nil || typ != websocket.MessageBinary || len(frame) == 0 {
			return
		}
		select {
		case frames <- frame:
		case <-ctx.Done():
			return
		}
	}
}

func forwardFrames(ctx context.Context, to *websocket.Conn, frames <-chan []byte, fromHost bool) {
	start := time.Now()
	n := 0
	for {
		var b []byte
		select {
		case <-ctx.Done():
			return
		case b = <-frames:
			if b == nil {
				return
			}
		}
		if time.Since(start) >= time.Second {
			start = time.Now()
			n = 0
		}
		if n == maxFramesPerSecond {
			// The creator's outgoing stream combines all senders. Apply
			// backpressure here while keeping the guest ingress limit strict.
			if !fromHost {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Until(start.Add(time.Second))):
				start, n = time.Now(), 0
			}
		}
		n++
		timeout, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := to.Write(timeout, websocket.MessageBinary, b)
		cancel()
		if err != nil {
			return
		}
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
		return invite{}, errors.New("PARLEY_HOST must be a private or loopback IP")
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
	return serve(ctx, ln, cert, downloads(newRelay(""), setting("DOWNLOADS")))
}
