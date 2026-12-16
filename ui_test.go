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
	s := &session{c: a, hub: newCoordinator(a), status: "Connected", people: map[string]participant{a.key: {a.key, a.name, true, time.Now()}, b.key: {b.key, b.name, true, time.Now()}}}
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
