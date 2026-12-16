package main

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

const (
	ticketLife   = 5 * time.Minute
	maxKnownKeys = 4096
	chatBurst    = 10
)

var denied = errors.New("invitation expired, already used or invalid")
var handshakeError = errors.New("cannot authenticate room creator")

// Every participant, including the local creator, uses this same path.
type link struct {
	*websocket.Conn
	stream *tls.Conn
}

func (l *link) send(b []byte) error {
	if len(b) > maxFrame {
		return badFrame
	}
	l.stream.SetWriteDeadline(time.Now().Add(4 * time.Second))
	frame := binary.BigEndian.AppendUint32(make([]byte, 0, len(b)+4), uint32(len(b)))
	_, err := l.stream.Write(append(frame, b...))
	return err
}

func (l *link) receive() ([]byte, error) {
	l.stream.SetReadDeadline(time.Now().Add(50 * time.Second))
	var header [4]byte
	if _, err := io.ReadFull(l.stream, header[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(header[:])
	if n == 0 || n > maxFrame {
		return nil, badFrame
	}
	b := make([]byte, n)
	_, err := io.ReadFull(l.stream, b)
	return b, err
}

func tunnel(ctx context.Context, i invite, owner string, create bool) (*websocket.Conn, error) {
	timeout, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	h := http.Header{}
	h.Set("Room-Version", "2")
	h.Set("Room-Access", i.access())
	if create {
		h.Set("Room-Create", "1")
	}
	if owner != "" {
		h.Set("Room-Owner", owner)
	}
	conn, res, err := websocket.Dial(timeout, "wss://"+i.host+"/r/"+i.id, &websocket.DialOptions{HTTPClient: client(i.pin), HTTPHeader: h})
	if err != nil {
		if res != nil && res.StatusCode == 403 {
			return nil, expired
		}
		return nil, errors.New("cannot establish secure connection to relay")
	}
	conn.SetReadLimit(maxFrame)
	return conn, nil
}

func inner(ctx context.Context, c *websocket.Conn, cfg *tls.Config, host bool) (*link, error) {
	stream := websocket.NetConn(ctx, c, websocket.MessageBinary)
	c.SetReadLimit(maxFrame)
	var tc *tls.Conn
	if host {
		tc = tls.Server(stream, cfg)
	} else {
		tc = tls.Client(stream, cfg)
	}
	deadline := time.Now().Add(10 * time.Second)
	tc.SetDeadline(deadline)
	if err := tc.HandshakeContext(ctx); err != nil {
		return nil, handshakeError
	}
	return &link{c, tc}, nil
}

func (s *session) dial(ctx context.Context, first bool) (*link, error) {
	i := s.c.inv
	conn, err := tunnel(ctx, i, "", false)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			conn.CloseNow()
		}
	}()
	// Authenticate the creator independently of the relay's certificate.
	cfg := pinnedTLS(i.identity, handshakeError)
	cfg.SessionTicketsDisabled = true
	cfg.Certificates = []tls.Certificate{s.c.cert}
	l, err := inner(ctx, conn, cfg, false)
	if err != nil {
		return nil, err
	}
	ticket := make([]byte, 32)
	if first && s.hub == nil {
		ticket, _ = b64.DecodeString(i.secret)
	}
	if _, err = l.stream.Write(ticket); err != nil {
		return nil, handshakeError
	}
	var response [1]byte
	if _, err = io.ReadFull(l.stream, response[:]); err != nil {
		return nil, handshakeError
	}
	if response[0] != 1 {
		return nil, denied
	}
	l.stream.SetDeadline(time.Time{})
	ok = true
	return l, nil
}

// Each accepted chat reserves one second. Idle time restores up to burst
// slots, without a timer. Use local monotonic time, never the sender's clock.
type chatRate struct{ next time.Time }

func (r *chatRate) allow(now time.Time, burst int) bool {
	if r.next.Sub(now) > time.Duration(burst-1)*time.Second {
		return false
	}
	if r.next.Before(now) {
		r.next = now
	}
	r.next = r.next.Add(time.Second)
	return true
}

type member struct {
	high uint64
	rate chatRate
}

// The coordinator runs only inside the creator's TUI. All relay traffic is
// inner TLS 1.3. Ed25519 signatures remain intact across the fan-out.
type coordinator struct {
	mu      sync.Mutex
	codec   *codec
	ticket  string
	until   time.Time
	owner   string
	known   map[string]*member
	online  map[string]chan []byte
	drained chan struct{}
}

func newCoordinator(c *codec) *coordinator {
	return &coordinator{
		codec:  c,
		ticket: c.inv.secret,
		until:  time.Now().Add(ticketLife),
		owner:  b64.EncodeToString(random(32)),
		known:  map[string]*member{c.key: {}},
		online: make(map[string]chan []byte),
	}
}

func (h *coordinator) invitation(rotate bool) invite {
	h.mu.Lock()
	defer h.mu.Unlock()
	if rotate || h.ticket == "" || time.Now().After(h.until) {
		h.ticket = b64.EncodeToString(random(32))
		h.until = time.Now().Add(ticketLife)
	}
	i := h.codec.inv
	i.owner = nil
	i.secret = h.ticket
	return i
}

func (h *coordinator) redact(text string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.ticket == "" {
		return text
	}
	return strings.ReplaceAll(text, h.ticket, "[redacted]")
}

func (h *coordinator) current(ticket string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.ticket != "" && equal(ticket, h.ticket) && time.Now().Before(h.until)
}

// An authenticated client key may reconnect. A successful first redemption
// consumes the only ticket under the same lock that enrolls that public key.
func (h *coordinator) enroll(key string, ticket []byte) chan []byte {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, exists := h.online[key]; exists || h.drained != nil {
		return nil
	}
	if h.known[key] == nil {
		if len(h.known) >= maxKnownKeys || len(h.online) >= maxParticipants {
			return nil
		}
		if time.Now().After(h.until) || !equal(b64.EncodeToString(ticket), h.ticket) {
			return nil
		}
		h.ticket = ""
		h.known[key] = &member{}
	}
	// One full-room burst plus presence and departure notices.
	q := make(chan []byte, maxParticipants*(chatBurst+4))
	h.online[key] = q
	return q
}

func (h *coordinator) dispatch(key string, q chan []byte, b []byte) bool {
	e, err := h.codec.verify(b)
	if err != nil || e.Key != key {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.online[key] != q || h.ticket != "" && strings.Contains(e.Text, h.ticket) {
		return false
	}
	if h.drained != nil {
		return true // Only the final close notice can still be queued.
	}
	sender := h.known[key]
	if e.Seq <= sender.high {
		return true
	}
	sender.high = e.Seq
	// Enforce the limit across reconnects and allow one extra frame for
	// network jitter. Control traffic never spends a chat slot.
	if e.Kind == "chat" && !sender.rate.allow(time.Now(), chatBurst+1) {
		return false
	}
	h.broadcast(b)
	return true
}

// Only the coordinator writes these short notices into the pinned TLS
// stream. They are shorter than an Ed25519 signature, so dispatch rejects
// them from guests and older clients safely ignore them.
const (
	roomClosed = "Room closed"
	leftPrefix = "left "
)

// Caller holds h.mu. Keep notices ordered with signed messages.
func (h *coordinator) broadcast(b []byte) {
	// Finish each broadcast before announcing evictions. A departure
	// notice may evict another slow peer, at most once per connection.
	for pending := [][]byte{b}; len(pending) != 0; pending = pending[1:] {
		for who, out := range h.online {
			select {
			case out <- pending[0]:
			default:
				delete(h.online, who)
				close(out)
				if h.drained == nil && who != h.codec.key {
					pending = append(pending, []byte(leftPrefix+who))
				}
			}
		}
	}
}

func (h *coordinator) disconnect(key string, q chan []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	// A slow peer may already have been evicted and reconnected.
	if h.online[key] != q {
		return
	}
	delete(h.online, key)
	close(q)
	if h.drained != nil {
		if len(h.online) == 0 {
			close(h.drained)
		}
	} else if key != h.codec.key {
		h.broadcast([]byte(leftPrefix + key))
	}
}

// Wait briefly for guests to receive the notice and close their tunnels.
// Older clients and unreachable peers must never block local shutdown.
func (h *coordinator) shutdown() {
	h.mu.Lock()
	h.drained = make(chan struct{})
	h.broadcast([]byte(roomClosed))
	wait := len(h.online) > 0
	h.mu.Unlock()
	if wait {
		select {
		case <-h.drained:
		case <-time.After(750 * time.Millisecond):
		}
	}
}

func (h *coordinator) servePeer(ctx context.Context, ws *websocket.Conn) {
	defer ws.CloseNow()
	cfg := &tls.Config{
		MinVersion:             tls.VersionTLS13,
		SessionTicketsDisabled: true,
		Certificates:           []tls.Certificate{*h.codec.inv.owner},
		ClientAuth:             tls.RequireAnyClientCert,
	}
	l, err := inner(ctx, ws, cfg, true)
	if err != nil {
		return
	}
	certs := l.stream.ConnectionState().PeerCertificates
	if len(certs) != 1 {
		return
	}
	pub, ok := certs[0].PublicKey.(ed25519.PublicKey)
	if !ok {
		return
	}
	key := b64.EncodeToString(pub)
	var ticket [32]byte
	if _, err = io.ReadFull(l.stream, ticket[:]); err != nil {
		return
	}
	q := h.enroll(key, ticket[:])
	if q == nil {
		l.stream.Write([]byte{0})
		return
	}
	defer h.disconnect(key, q)
	if _, err = l.stream.Write([]byte{1}); err != nil {
		return
	}
	l.stream.SetDeadline(time.Time{})
	go func() {
		defer ws.CloseNow()
		for b := range q {
			if l.send(b) != nil {
				return
			}
		}
	}()
	for {
		b, err := l.receive()
		if err != nil || !h.dispatch(key, q, b) {
			return
		}
	}
}

func (h *coordinator) standby(ctx context.Context, create bool) (*websocket.Conn, error) {
	ws, err := tunnel(ctx, h.codec.inv, h.owner, create)
	if err != nil {
		return nil, err
	}
	deadline, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, b, err := ws.Read(deadline)
	if err != nil || string(b) != "ready" {
		ws.CloseNow()
		return nil, offline
	}
	return ws, nil
}

// A standby socket belongs to the listener until pairing succeeds.
// The serving goroutine then owns both the socket and its capacity slot.
func (h *coordinator) acceptPair(ctx context.Context, ws *websocket.Conn, slots chan struct{}) {
	timeout, cancel := context.WithTimeout(ctx, 45*time.Second)
	_, reply, err := ws.Read(timeout)
	cancel()
	if err != nil || string(reply) != "paired" {
		ws.CloseNow()
		return
	}
	select {
	case slots <- struct{}{}:
		go func() {
			defer func() { <-slots }()
			h.servePeer(ctx, ws)
		}()
	default:
		ws.CloseNow()
	}
}

func (h *coordinator) listen(ctx context.Context, ws *websocket.Conn) {
	slots := make(chan struct{}, maxParticipants)
	for {
		if ws != nil {
			h.acceptPair(ctx, ws, slots)
		}
		if ctx.Err() != nil {
			return
		}
		var err error
		ws, err = h.standby(ctx, false)
		if err != nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
		}
	}
}
