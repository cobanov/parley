package main

import (
	"context"
	"errors"
	"sync"
	"time"
)

const maxEvents = 20000

type participant struct {
	key, name string
	agent     bool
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

	mu      sync.Mutex
	status  string
	latency time.Duration
	people  map[string]participant
	events  []event
	changed chan struct{}
}

var offline = errors.New("room offline")
var uncertain = errors.New("delivery unknown — check room read before retrying")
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
	s.notify()
}

func openRoom(ctx context.Context, dir string, i invite, name string, create bool) (*session, error) {
	if !validName(name) {
		return nil, errors.New("ROOM_NAME must be 1–16 letters, digits, dots, dashes or underscores, starting with a letter or digit")
	}
	if !create {
		i.owner = nil
	}
	s := &session{c: newCodec(i, name), send: make(chan request), done: make(chan struct{}), high: map[string]uint64{}, changed: make(chan struct{})}
	ctx, stop := context.WithTimeout(ctx, lifetime)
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
		go s.hub.listen(ctx, ws)
	}
	conn, err := s.dial(ctx, true)
	if err != nil {
		stop()
		return nil, err
	}
	s.log, s.events, err = history(dir, i.id, true)
	if err != nil {
		conn.CloseNow()
		stop()
		return nil, err
	}
	for _, e := range s.events {
		s.high[e.Key] = max(s.high[e.Key], e.Seq)
	}
	s.state("Connected")
	go func() { defer stop(); s.run(ctx, conn) }()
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
		return uncertain
	}
}

func (s *session) run(ctx context.Context, conn *link) {
	defer close(s.done)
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
		if err == storageError {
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

// The only writer of the signing counter, replay state and journal.
func (s *session) online(parent context.Context, conn *link) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	incoming := make(chan []byte)
	go func() {
		defer close(incoming)
		for {
			b, err := conn.receive()
			if err != nil {
				return
			}
			select {
			case incoming <- b:
			case <-ctx.Done():
				return
			}
		}
	}()
	write := func(kind, text string, agent bool) (uint64, error) {
		if s.hub != nil && kind == "chat" {
			text = s.hub.redact(clean(text))
		}
		b, seq, err := s.c.sign(kind, text, agent)
		if err != nil {
			return 0, err
		}
		return seq, conn.send(b)
	}
	pending := map[uint64]chan error{}
	defer func() {
		for _, result := range pending {
			result <- uncertain
		}
	}()
	if _, err := write("hello", "", false); err != nil {
		return err
	}
	tick := time.NewTicker(12 * time.Second)
	defer tick.Stop()
	type measurement struct {
		elapsed time.Duration
		err     error
	}
	measured := make(chan measurement, 1)
	ping := func() {
		start := time.Now()
		timeout, stop := context.WithTimeout(ctx, 4*time.Second)
		defer stop()
		err := conn.Ping(timeout)
		select {
		case measured <- measurement{time.Since(start), err}:
		case <-ctx.Done():
		}
	}
	go ping()
	var lastReply time.Time
	for {
		select {
		case <-parent.Done():
			write("bye", "", false)
			return nil
		case sample := <-measured:
			if sample.err != nil {
				return sample.err
			}
			s.mu.Lock()
			s.latency = sample.elapsed
			for k, v := range s.people {
				if time.Since(v.seen) > 38*time.Second {
					delete(s.people, k)
				}
			}
			s.notify()
			s.mu.Unlock()
		case <-tick.C:
			if _, err := write("here", "", false); err != nil {
				return err
			}
			go ping()
		case req := <-s.send:
			if len(pending) >= 64 {
				req.result <- errors.New("too many outstanding sends")
				continue
			}
			seq, err := write("chat", req.text, req.agent)
			if err != nil {
				if seq == 0 {
					req.result <- err
					continue
				}
				req.result <- uncertain
				return err
			}
			pending[seq] = req.result
		case data, ok := <-incoming:
			if !ok {
				return offline
			}
			e, err := s.c.verify(data)
			if err != nil || s.high[e.Key] >= e.Seq {
				continue
			}
			if _, known := s.high[e.Key]; !known && len(s.high) >= 4096 && e.Key != s.c.key {
				continue
			}
			s.high[e.Key] = e.Seq
			if e.Kind == "chat" {
				if s.log.count >= maxEvents || s.log.append(e) != nil {
					return storageError
				}
			}
			s.mu.Lock()
			if e.Kind == "bye" {
				delete(s.people, e.Key)
			} else {
				p := s.people[e.Key]
				s.people[e.Key] = participant{e.Key, e.Name, p.agent || e.Agent, time.Now()}
			}
			if e.Kind == "chat" {
				s.events = append(s.events, e)
			}
			s.notify()
			s.mu.Unlock()
			if e.Key == s.c.key {
				if result := pending[e.Seq]; result != nil {
					result <- nil
					delete(pending, e.Seq)
				}
			} else if e.Kind == "hello" && time.Since(lastReply) > time.Second {
				lastReply = time.Now()
				if _, err = write("here", "", false); err != nil {
					return err
				}
			}
		}
	}
}
