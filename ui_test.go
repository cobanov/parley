package main

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	lip "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestTerminal(t *testing.T) {
	i := invitation(t)
	a, b := newCodec(i, "Mert"), newCodec(i, "Fethi")
	s := &session{c: a, hub: newCoordinator(a), status: "Connected", people: map[string]participant{a.key: {a.key, a.name, []string{""}, time.Now()}, b.key: {b.key, b.name, []string{""}, time.Now()}}}
	for n, c := range []*codec{a, a, b, a} {
		e := event{c.key, c.name, n >= 2, uint64(n + 1), time.Now(), "chat", "Merhaba 世界 🌍"}
		s.events = append(s.events, e)
	}
	m := &model{s: s, w: 104, h: 22, colors: map[string]int{}}
	content := ansi.Strip(m.View().Content)
	if !strings.Contains(content, "End-to-end encrypted") || strings.Count(content, short(a.key)) != 2 || !strings.Contains(content, "Fethi's agent") || strings.Contains(content, i.secret) {
		t.Fatal("incorrect grouping, sidebar or secret handling")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if !strings.Contains(strings.Join(strings.Fields(ansi.Strip(m.View().Content)), ""), i.secret) {
		t.Fatal("missing invite")
	}
	m.Update(tea.PasteMsg{Content: "\x1b]52;bad\a " + i.link() + " 👩‍💻"})
	if strings.ContainsAny(m.input, "\x1b\a") || strings.Contains(m.View().Content, i.secret) {
		t.Fatal("unsafe paste")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
	if !strings.HasSuffix(m.input, " ") {
		t.Fatal("partial grapheme")
	}
	for _, w := range []int{20, 45, 87, 88, 120} {
		m.Update(tea.WindowSizeMsg{Width: w, Height: 16})
		v := m.View()
		if strings.Contains(v.Content, "ONLINE") != (w >= 88) {
			t.Fatal("sidebar breakpoint")
		}
		lines := strings.Split(v.Content, "\n")
		if len(lines) != 16 {
			t.Fatal("unexpected height")
		}
		for _, l := range lines {
			if lip.Width(l) > w {
				t.Fatal("overflow")
			}
		}
	}
}

func TestHostedInvitationFitsOneLine(t *testing.T) {
	i, err := newInvite(publicRelay, "")
	must(t, err)
	c := newCodec(i, "Host")
	m := &model{s: &session{c: c, hub: newCoordinator(c)}, w: 120, h: 18, colors: map[string]int{}}
	m.show()
	if !strings.Contains(ansi.Strip(m.View().Content), i.link()) {
		t.Fatal("hosted invitation wrapped or clipped at 120 columns")
	}
}

func TestInvitationsStayHiddenUnlessRevealed(t *testing.T) {
	i := invitation(t)
	c := newCodec(i, "Mert")
	s := &session{c: c, hub: newCoordinator(c), status: "Connected", changed: make(chan struct{})}
	m := &model{s: s, w: 110, h: 18, colors: map[string]int{}}
	content := func() string { return ansi.Strip(m.View().Content) }
	m.Init()
	if strings.Contains(content(), i.secret) || !strings.Contains(content(), "Ctrl+Y") {
		t.Fatal("startup should offer copy without exposing an invite")
	}
	if m.copyInvitation() == nil || !m.reveal.IsZero() || !s.hub.current(i.secret) {
		t.Fatal("hidden copy must reuse a pending invite")
	}
	m.show()
	m.handleKey(tea.KeyPressMsg{Code: 'n', Mod: tea.ModCtrl})
	fresh := s.hub.invitation(false)
	if s.hub.current(i.secret) || !m.reveal.IsZero() || strings.Contains(content(), fresh.secret) {
		t.Fatal("replacement exposed the link or kept the old one")
	}
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyTab})
	if !strings.Contains(content(), fresh.secret) {
		t.Fatal("Tab did not reveal the replacement")
	}
	m.copyInvitation()
	if strings.Contains(content(), fresh.secret) {
		t.Fatal("copy left the link on screen")
	}
	s.hub = nil
	if m.copyInvitation() != nil {
		t.Fatal("guest was able to issue an invitation")
	}
}

func TestNamesakeLabels(t *testing.T) {
	// These two keys deliberately hash to the same four digits.
	const a, b = "user-48", "user-97"
	tags := make(nameTags)
	tags.add("Mert", b)
	tags.add("Mert", b)
	if tags.suffix("Mert", b, false) != "" {
		t.Fatal("a single user was numbered")
	}
	tags.add("mert", a)
	if tags.suffix("Mert", a, true) != "#7686's agent" || tags.suffix("Mert", b, false) != "#7687" {
		t.Fatal("case or number collision was not resolved")
	}
	if validName("Mert#7686") {
		t.Fatal("participant can supply a display tag")
	}
	c := newCodec(invitation(t), "Fethi")
	s := &session{c: c, status: "Connected", people: map[string]participant{
		a: {a, "Mert", []string{""}, time.Now()}, b: {b, "Mert", []string{""}, time.Now()},
	}}
	s.events = []event{{Key: a, Name: "Mert", Text: "hello"}, {Key: b, Name: "Mert", Agent: true, Text: "hi"}}
	m := &model{s: s, w: 88, h: 20, colors: map[string]int{}}
	screen := ansi.Strip(m.View().Content)
	export := string(markdown(c.inv.id, s.events))
	for _, label := range []string{"Mert#7686", "Mert#7687's agent"} {
		if strings.Count(screen, label) < 2 || !strings.Contains(export, label) {
			t.Fatalf("inconsistent display of %q", label)
		}
	}
	delete(s.people, a)
	m.w = 42
	if !strings.Contains(ansi.Strip(m.View().Content), "Mert#7687's agent") || s.events[1].Name != "Mert" {
		t.Fatal("tags changed on leave, or the signed name was modified")
	}
	long := taggedName("長い名前長い名前長い名前", "#1234's agent", 19)
	if lip.Width(long) > 19 || !strings.HasSuffix(long, "#1234's agent") {
		t.Fatal("truncation hid the tag")
	}
}

func TestLeaveChat(t *testing.T) {
	for _, input := range []string{"/exit", "  /exit  ", "/quit"} {
		m := &model{input: input}
		_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		if cmd == nil || m.sending {
			t.Fatalf("%q should leave locally", input)
		}
		if _, ok := cmd().(tea.QuitMsg); !ok {
			t.Fatalf("%q did not quit", input)
		}
	}
	m := &model{input: "/exit later"}
	if m.submitInput() == nil || !m.sending {
		t.Fatal("matched a prefix instead of an exact command")
	}
}

func TestRoomStatusAndWatchers(t *testing.T) {
	c := newCodec(invitation(t), "Mert")
	s := &session{c: c, status: "Connected", watchers: 2, changed: make(chan struct{}), done: make(chan struct{}),
		people: map[string]participant{c.key: {c.key, c.name, []string{"Nova"}, time.Now()}}}
	m := &model{s: s, w: 108, h: 18, colors: map[string]int{}}
	content := func() string { return ansi.Strip(m.View().Content) }
	before, agents, ok := strings.Cut(content(), "AGENT SENDERS")
	if !ok || !strings.Contains(agents, "Nova") || strings.Contains(before, "Nova") || !strings.Contains(before, "Local watchers · 2") {
		t.Fatal("agent senders and local watcher count must be distinct from online participants")
	}
	m.w = 45
	if !strings.Contains(content(), "Local watchers · 2") {
		t.Fatal("watchers missing in compact mode")
	}
	s.left = &participant{name: "Cem", key: "other"}
	m.note = "Invitation copied"
	for _, width := range []int{20, 45, 108} {
		m.w = width
		if !strings.Contains(content(), "Cem left") {
			t.Fatal("departure hidden by a clipboard message")
		}
	}
	s.state("Reconnecting")
	if strings.Contains(content(), roomClosed) || !strings.Contains(content(), "Reconnecting") {
		t.Fatal("a network interruption is not a room closure")
	}
	s.state(roomClosed)
	close(s.done)
	m.Update(refreshed{})
	for _, width := range []int{48, 108} {
		m.w = width
		body := content()
		if strings.Count(body, "Room closed") != 1 || strings.Count(body, "/export") != 1 || strings.Count(body, "/exit") != 1 ||
			strings.Contains(body, "ONLINE") || strings.Contains(body, "Local watchers") || strings.Contains(body, "Type below") {
			t.Fatal("closed room still looks connected or lacks exit options")
		}
	}
	if cmd := m.handleKey(tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl}); cmd != nil {
		t.Fatal("closed room offered an agent prompt")
	}
}

func TestRejectedPasteBlocksEnter(t *testing.T) {
	c := newCodec(invitation(t), "Ada")
	for _, draft := range []string{"unfinished", "/exit", "/export"} {
		m := &model{s: &session{c: c}, input: draft}
		m.Update(tea.PasteMsg{Content: strings.Repeat("a", maxText)})
		if m.input != draft || m.submitInput() != nil || m.sending || m.note == "" {
			t.Fatal("submitted stale draft")
		}
		m.handleKey(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
		m.add("replacement")
		if m.input != "replacement" || m.submitInput() == nil {
			t.Fatal("editing stayed blocked")
		}
	}
}

func TestShortTerminalInvitation(t *testing.T) {
	i, err := newInvite(publicRelay, "")
	must(t, err)
	c := newCodec(i, "Ada")
	m := &model{s: &session{c: c, hub: newCoordinator(c), status: "Connected"}, colors: map[string]int{}, w: 40, h: 6}
	m.show()
	screen := ansi.Strip(m.View().Content)
	if strings.Contains(screen, "https://") || !strings.Contains(screen, "Ctrl+Y") {
		t.Fatal("partial invitation", screen)
	}
	m.w = 60
	if !strings.Contains(strings.Join(strings.Fields(ansi.Strip(m.View().Content)), ""), i.link()) {
		t.Fatal("link should fit")
	}
}

func TestFrozenScrollback(t *testing.T) {
	c := newCodec(invitation(t), "Ada")
	s := &session{c: c, hub: newCoordinator(c), status: "Connected"}
	for i := range 100 {
		s.events = append(s.events, event{Key: c.key, Name: "Ada", Text: "message", Time: time.Unix(int64(i)*3600, 0)})
	}
	m := &model{s: s, colors: map[string]int{}, w: 80, h: 15, scroll: 80, anchor: 100}
	m.View()
	first := &m.page.rows[0]
	s.events = append(s.events, event{Key: "b", Name: "Ben", Text: "later"})
	if !strings.Contains(ansi.Strip(m.View().Content), "1 new") || first != &m.page.rows[0] {
		t.Fatal("rebuilt frozen page")
	}
	s.events = append(s.events, event{Key: "new", Name: "Ada", Text: "later"})
	if !strings.Contains(ansi.Strip(m.View().Content), "Ada#") || first == &m.page.rows[0] {
		t.Fatal("stale tags")
	}
	m.w = 72
	m.View()
	if m.page.width != 72 {
		t.Fatal("stale width")
	}
	s.events = make([]event, maxEvents-50)
	if !strings.Contains(ansi.Strip(m.View().Content), "Room closes in 50") {
		t.Fatal("missing history warning")
	}
}
