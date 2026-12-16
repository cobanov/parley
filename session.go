package main

import (
	"context"
	"crypto/ed25519"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
)

type participant struct {
	key, name string
	agents    []string
	seen      time.Time
}

type request struct {
	text   string
	agent  bool
	result chan error
}

type session struct {
	c    *codec
	hub  *coordinator
	log  *journal
	send chan request
	done chan struct{}
	high map[string]uint64
	rate chatRate

	mu       sync.Mutex
	status   string
	latency  time.Duration
	people   map[string]participant
	watchers int
	left     *participant
	events   []event
	changed  chan struct{}
}

var closedByHost = errors.New(roomClosed)
var offline = errors.New("room offline")
var rateLimited = errors.New("message rate limit reached — wait a second before sending")
var uncertain = errors.New("delivery unknown — check parley read before retrying")
var expired = errors.New("room unavailable, full or expired")
var storageError = errors.New("history write failed — disconnected")

// Events are immutable once appended. Capture the slice and its wakeup
// channel under the same lock so readers can do I/O without missing a change.
func (s *session) transcript() ([]event, <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.events, s.changed
}

func (s *session) notify() {
	close(s.changed)
	s.changed = make(chan struct{})
}

func (s *session) state(status string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status = status
	s.latency = 0
	s.people = map[string]participant{}
	s.left = nil
	s.notify()
}

func openRoom(ctx context.Context, dir string, i invite, name string, create bool) (*session, error) {
	if !validName(name) {
		return nil, badName
	}
	if !create {
		i.owner = nil
	}
	s := &session{
		c:       newCodec(i, name),
		send:    make(chan request),
		done:    make(chan struct{}),
		high:    make(map[string]uint64),
		changed: make(chan struct{}),
	}
	ctx, stop := context.WithTimeout(ctx, lifetime)
	closeRoom := stop
	if create {
		if i.owner == nil {
			stop()
			return nil, badInvite
		}
		s.hub = newCoordinator(s.c)
		ws, err := s.hub.standby(ctx, true)
		if err != nil {
			stop()
			return nil, err
		}
		// Keep the guest tunnels alive while the creator sends the final notice.
		guestCtx, stopGuests := context.WithCancel(context.WithoutCancel(ctx))
		go s.hub.listen(guestCtx, ws)
		closeRoom = func() {
			stop()
			s.hub.shutdown()
			stopGuests()
		}
	}
	if !create {
		var err error
		s.log, s.events, err = existingHistory(dir, i.id)
		if err != nil {
			stop()
			return nil, err
		}
	}
	conn, err := s.dial(ctx, true)
	if err != nil {
		if s.log != nil && s.log.file != nil {
			s.log.file.Close()
		}
		closeRoom()
		return nil, err
	}
	if s.log == nil {
		s.log, s.events, err = history(dir, i.id, true)
		if err != nil {
			conn.CloseNow()
			closeRoom()
			return nil, err
		}
	}
	for _, e := range s.events {
		s.high[e.Key] = max(s.high[e.Key], e.Seq)
	}
	s.state("Connected")
	go func() {
		defer close(s.done)
		defer closeRoom()
		s.run(ctx, conn)
	}()
	return s, nil
}

func (s *session) submit(ctx context.Context, text string, agent bool) error {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	req := request{text, agent, make(chan error, 1)}
	s.mu.Lock()
	online := s.status == "Connected"
	s.mu.Unlock()
	if !online {
		return offline
	}
	select {
	case s.send <- req:
	case <-ctx.Done():
		return offline
	case <-s.done:
		return offline
	}
	select {
	case err := <-req.result:
		return err
	case <-ctx.Done():
		return uncertain
	case <-s.done:
		// The last recorded message can also end the session.
		select {
		case err := <-req.result:
			return err
		default:
			return uncertain
		}
	}
}

func (s *session) run(ctx context.Context, conn *link) {
	if s.log.file != nil {
		defer s.log.file.Close()
	}
	for {
		err := s.online(ctx, conn)
		conn.CloseNow()
		if ctx.Err() != nil {
			s.state("Closed")
			return
		}
		if err == closedByHost || err == storageError || err == historyFull {
			s.state(err.Error())
			return
		}
		s.state("Reconnecting")
		deadline := time.Now().Add(time.Minute)
		for wait := time.Second; ; wait = min(5*time.Second, wait*2) {
			select {
			case <-ctx.Done():
				s.state("Closed")
				return
			case <-time.After(wait):
			}
			conn, err = s.dial(ctx, false)
			if err == nil {
				break
			}
			if err == expired || time.Now().After(deadline) {
				s.state("Disconnected")
				return
			}
		}
		s.state("Connected")
	}
}

func (conn *link) readMessages(ctx context.Context, incoming chan<- []byte) {
	defer close(incoming)
	for {
		frame, err := conn.receive()
		if err != nil {
			return
		}
		select {
		case incoming <- frame:
		case <-ctx.Done():
			return
		}
	}
}

type measurement struct {
	elapsed time.Duration
	err     error
}

func (conn *link) measure(ctx context.Context, measured chan<- measurement) {
	start := time.Now()
	timeout, stop := context.WithTimeout(ctx, 4*time.Second)
	defer stop()
	err := conn.Ping(timeout)
	select {
	case measured <- measurement{time.Since(start), err}:
	case <-ctx.Done():
	}
}

// Called under s.mu. A signed bye and a tunnel closure can arrive together.
func (s *session) removeParticipant(key string) {
	if p, ok := s.people[key]; ok {
		delete(s.people, key)
		s.left = &p
	}
}

func (s *session) updatePresence(latency time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.latency = latency
	s.left = nil
	for key, person := range s.people {
		if time.Since(person.seen) > 38*time.Second {
			s.removeParticipant(key)
		}
	}
	s.notify()
}

// Persist a chat before exposing it to the TUI, agents or a waiting sender.
func (s *session) record(e event) error {
	s.high[e.Key] = e.Seq
	if e.Kind == "chat" {
		if s.log.count >= maxEvents {
			return historyFull
		}
		if s.log.append(e) != nil {
			return storageError
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if e.Kind == "bye" {
		s.removeParticipant(e.Key)
	} else {
		if e.Kind == "chat" || s.left != nil && s.left.key == e.Key {
			s.left = nil
		}
		agents := s.people[e.Key].agents
		if e.Agent {
			name := e.message().AgentName
			if !slices.Contains(agents, name) {
				// Keep the sidebar bounded even if a peer changes names on every send.
				if len(agents) == 16 {
					agents = agents[1:]
				}
				agents = append(agents, name)
			}
		}
		s.people[e.Key] = participant{e.Key, e.Name, agents, time.Now()}
	}
	if e.Kind == "chat" {
		s.events = append(s.events, e)
	}
	s.notify()
	return nil
}

func (s *session) writeEvent(conn *link, kind, text string, agent bool) (uint64, error) {
	if s.hub != nil && kind == "chat" {
		text = s.hub.redact(clean(text))
	}
	frame, seq, err := s.c.sign(kind, text, agent)
	if err != nil {
		return 0, err
	}
	return seq, conn.send(frame)
}

func (s *session) sendChat(conn *link, req request, pending map[uint64]chan error) error {
	if len(pending) >= 64 {
		req.result <- errors.New("too many outstanding sends")
		return nil
	}
	if !s.rate.allow(time.Now(), chatBurst) {
		req.result <- rateLimited
		return nil
	}
	seq, err := s.writeEvent(conn, "chat", req.text, req.agent)
	switch {
	case err == nil:
		pending[seq] = req.result
	case seq == 0:
		req.result <- err // Validation failed before any bytes were sent.
	default:
		req.result <- uncertain
		return err
	}
	return nil
}

// One goroutine owns the signing counter, replay state and journal.
// Each pending send completes only after we record its signed echo.
func (s *session) online(parent context.Context, conn *link) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	incoming := make(chan []byte)
	go conn.readMessages(ctx, incoming)
	pending := make(map[uint64]chan error)
	defer func() {
		for _, result := range pending {
			result <- uncertain
		}
	}()

	if _, err := s.writeEvent(conn, "hello", "", false); err != nil {
		return err
	}
	tick := time.NewTicker(12 * time.Second)
	defer tick.Stop()
	measured := make(chan measurement, 1)
	go conn.measure(ctx, measured)
	var lastReply time.Time

	for {
		select {
		case <-parent.Done():
			s.writeEvent(conn, "bye", "", false)
			return nil
		case sample := <-measured:
			if sample.err != nil {
				return sample.err
			}
			s.updatePresence(sample.elapsed)
		case <-tick.C:
			if _, err := s.writeEvent(conn, "here", "", false); err != nil {
				return err
			}
			go conn.measure(ctx, measured)
		case req := <-s.send:
			if err := s.sendChat(conn, req, pending); err != nil {
				return err
			}
		case frame, ok := <-incoming:
			if !ok {
				return offline
			}
			if len(frame) < ed25519.SignatureSize {
				notice := string(frame)
				if notice == roomClosed {
					return closedByHost
				}
				if key, ok := strings.CutPrefix(notice, leftPrefix); ok && validKey(key) {
					s.mu.Lock()
					s.removeParticipant(key)
					s.notify()
					s.mu.Unlock()
				}
				continue
			}
			e, err := s.c.verify(frame)
			if err != nil || s.high[e.Key] >= e.Seq {
				continue
			}
			if _, known := s.high[e.Key]; !known && len(s.high) >= maxKnownKeys && e.Key != s.c.key {
				continue
			}
			if err := s.record(e); err != nil {
				return err
			}
			if e.Key == s.c.key {
				if result := pending[e.Seq]; result != nil {
					result <- nil
					delete(pending, e.Seq)
				}
			} else if e.Kind == "hello" && time.Since(lastReply) > time.Second {
				lastReply = time.Now()
				if _, err := s.writeEvent(conn, "here", "", false); err != nil {
					return err
				}
			}
			if e.Kind == "chat" && s.log.count == maxEvents {
				return historyFull
			}
		}
	}
}
