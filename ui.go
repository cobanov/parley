package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	lip "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/clipperhouse/uax29/v2/graphemes"
)

type refreshed struct{}
type copied struct{ err error }
type sent struct{ err error }
type hide time.Time
type model struct {
	s                    *session
	w, h, scroll, anchor int
	dark, sending        bool
	input, note          string
	reveal               time.Time
	shown                invite
	colors               map[string]int
}

func (m *model) listen() tea.Cmd {
	_, ch := m.s.transcript()
	return func() tea.Msg {
		select {
		case <-m.s.done:
			return refreshed{}
		case <-ch:
			return refreshed{}
		}
	}
}

func (m *model) show() tea.Cmd {
	if m.s.hub == nil {
		m.note = "Only the creator can issue invitations"
		m.reveal = time.Time{}
		return nil
	}
	m.shown = m.s.hub.invitation(false)
	m.reveal = time.Now().Add(30 * time.Second)
	deadline := m.reveal
	return tea.Tick(30*time.Second, func(time.Time) tea.Msg { return hide(deadline) })
}

func (m *model) Init() tea.Cmd {
	cmds := []tea.Cmd{m.listen(), tea.RequestBackgroundColor}
	if !m.reveal.IsZero() {
		cmds = append(cmds, m.show())
	}
	return tea.Batch(cmds...)
}

func (m *model) add(t string) {
	if m.sending {
		return
	}
	m.reveal = time.Time{}
	m.note = ""
	text := m.s.c.inv.safe(m.input + t)
	if m.s.hub != nil {
		text = m.s.hub.redact(text)
	}
	if len(text) > maxText {
		m.note = "Message exceeds 4096 bytes"
		return
	}
	m.input = text
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = v.Width, v.Height
	case tea.BackgroundColorMsg:
		m.dark = v.IsDark()
	case refreshed:
		if !m.reveal.IsZero() && !m.s.hub.current(m.shown.secret) {
			m.reveal = time.Time{}
			m.note = "Invitation used or expired · Tab for a new one"
		}
		select {
		case <-m.s.done:
			return m, nil
		default:
			return m, m.listen()
		}
	case copied:
		if v.err == nil {
			m.note = "Invitation copied · clear your clipboard"
		} else {
			m.note = "Copy failed · Tab to reveal"
		}
	case sent:
		m.sending = false
		if v.err != nil {
			m.note = v.err.Error()
		} else {
			m.input = ""
			m.note = ""
			m.scroll = 0
		}
	case hide:
		if time.Time(v) == m.reveal {
			m.reveal = time.Time{}
		}
	case tea.PasteMsg:
		m.add(v.Content)
	case tea.KeyPressMsg:
		return m, m.handleKey(v)
	}
	return m, nil
}

func (m *model) handleKey(key tea.KeyPressMsg) tea.Cmd {
	switch key.String() {
	case "ctrl+c", "ctrl+d":
		return tea.Quit
	case "ctrl+n":
		if m.s.hub != nil {
			m.s.hub.invitation(true)
			return m.show()
		}
	case "tab", "ctrl+i":
		if m.reveal.IsZero() {
			return m.show()
		}
		m.reveal = time.Time{}
	case "ctrl+y":
		return m.copyInvitation()
	case "esc":
		m.reveal = time.Time{}
		m.note = ""
		m.scroll = 0
	case "up", "pgup":
		if m.scroll == 0 {
			events, _ := m.s.transcript()
			m.anchor = len(events)
		}
		if key.String() == "up" {
			m.scroll++
		} else {
			m.scroll += max(1, m.h-6)
		}
	case "down":
		m.scroll = max(0, m.scroll-1)
	case "pgdown":
		m.scroll = max(0, m.scroll-max(1, m.h-6))
	case "end":
		m.scroll = 0
	case "ctrl+u":
		if !m.sending {
			m.input = ""
		}
	case "backspace":
		if !m.sending {
			m.input = dropLastGrapheme(m.input)
		}
	case "enter":
		return m.submitInput()
	default:
		if key.Text != "" {
			m.add(key.Text)
		}
	}
	return nil
}

func dropLastGrapheme(text string) string {
	it := graphemes.FromString(text)
	last := 0
	for it.Next() {
		last = it.Start()
	}
	return text[:last]
}

func (m *model) copyInvitation() tea.Cmd {
	if m.reveal.IsZero() {
		return nil
	}
	m.reveal = time.Time{}
	link := m.shown.link()
	if runtime.GOOS != "darwin" {
		m.note = "Copy requested · requires OSC 52 · clear your clipboard"
		return tea.SetClipboard(link)
	}

	// Pass the invitation on stdin so it never appears in process arguments.
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "/usr/bin/pbcopy")
		cmd.Stdin = strings.NewReader(link)
		return copied{cmd.Run()}
	}
}

func (m *model) submitInput() tea.Cmd {
	if m.sending {
		return nil
	}
	m.reveal = time.Time{}
	text := strings.TrimSpace(m.input)
	switch text {
	case "":
		return nil
	case "/quit":
		return tea.Quit
	case "/export":
		m.input = ""
		m.scroll = 0
		events, _ := m.s.transcript()
		id := m.s.c.inv.id
		path := "room-" + id[:8] + "-" + time.Now().Format("20060102-150405") + ".md"
		if err := writePrivate(path, markdown(id, events)); err != nil {
			m.note = "Could not create Markdown file"
		} else {
			m.note = "Plaintext saved · " + path
		}
		return nil
	default:
		m.sending = true
		m.note = "Sending…"
		return func() tea.Msg { return sent{m.s.submit(context.Background(), text, false)} }
	}
}

var palette = [][2][2]string{
	{{"#6542A5", "#C4ABFF"}, {"#A32D61", "#FF9BBE"}},
	{{"#00746F", "#58D6CE"}, {"#207641", "#98E9AD"}},
	{{"#245BA8", "#89BFFF"}, {"#935016", "#FFBF80"}},
	{{"#9A3830", "#FF918C"}, {"#76620C", "#EFD27C"}},
	{{"#42621B", "#BBDA85"}, {"#754182", "#E7AFF3"}},
}

func (m *model) ink(light, dark string) lip.Style {
	return lip.NewStyle().Foreground(lip.LightDark(m.dark)(lip.Color(light), lip.Color(dark)))
}

func (m *model) sub(s string) string { return m.ink("#636875", "#9399A9").Render(s) }
func (m *model) label(key string, agent bool, text string) string {
	index, ok := m.colors[key]
	if !ok {
		index = len(m.colors) % len(palette)
		m.colors[key] = index
	}
	pair := palette[index][0]
	if agent {
		pair = palette[index][1]
	}
	return m.ink(pair[0], pair[1]).Bold(true).Render(text)
}

func short(key string) string { d := sha256.Sum256([]byte(key)); return fmt.Sprintf("%x", d[:4]) }
func fit(s string, w int) string {
	s = ansi.Truncate(s, w, "")
	return s + strings.Repeat(" ", max(0, w-lip.Width(s)))
}

func (m *model) stream(events []event, w, h int) []string {
	// Walk back from the visible tail so a long history stays inexpensive.
	var groups [][]string
	count := 0
	for i := len(events) - 1; i >= 0 && count < h+m.scroll; i-- {
		e := events[i]
		var lines []string
		if i == 0 || events[i-1].Key != e.Key || events[i-1].Agent != e.Agent || events[i-1].Name != e.Name || e.Time.Sub(events[i-1].Time) > 5*time.Minute {
			if i > 0 {
				lines = append(lines, "")
			}
			name := e.label()
			if lip.Width(name)+20 > w {
				name = ansi.Truncate(e.Name, max(1, w-20), "…")
				if e.Agent {
					name += " · agent"
				}
			}
			lines = append(lines, "  "+m.label(e.Key, e.Agent, name)+m.sub("  "+short(e.Key)+"  "+e.Time.Local().Format("15:04")))
		}
		for _, l := range strings.Split(ansi.Wrap(e.Text, max(1, w-4), ""), "\n") {
			lines = append(lines, "  "+l)
		}
		groups = append(groups, lines)
		count += len(lines)
	}
	m.scroll = min(m.scroll, max(0, count-h))
	var all []string
	for i := len(groups) - 1; i >= 0; i-- {
		all = append(all, groups[i]...)
	}
	end := count - m.scroll
	return all[max(0, end-h):end]
}

func (m *model) View() tea.View {
	w, h := m.w, m.h
	if w < 20 || h < 6 {
		v := tea.NewView("Resize terminal")
		v.AltScreen = true
		return v
	}
	s := m.s
	s.mu.Lock()
	events, status, latency := s.events, s.status, s.latency
	people := make([]participant, 0, len(s.people))
	for _, p := range s.people {
		people = append(people, p)
	}
	s.mu.Unlock()
	sort.Slice(people, func(i, j int) bool {
		if people[i].name == people[j].name {
			return people[i].key < people[j].key
		}
		return people[i].name < people[j].name
	})
	inv := s.c.inv
	side := 0
	if w >= 88 && h >= 14 && m.reveal.IsZero() {
		side = max(25, w/4)
	}
	main := w - side
	state := status
	if latency > 0 {
		state += fmt.Sprintf(" · %d ms", max(1, latency.Milliseconds()))
	}
	head := lip.NewStyle().Bold(true).Render("  room  " + inv.id[:8])
	right := []string{"  " + lip.NewStyle().Bold(true).Render("Room "+inv.id[:8]), "  " + m.sub(state), "  " + m.sub("End-to-end encrypted"), "", m.sub("  ONLINE")}
	for _, p := range people {
		name := p.name
		if p.key == s.c.key {
			name += " (you)"
		}
		right = append(right, "  "+m.label(p.key, false, "• "+name))
		if p.agent {
			right = append(right, "  "+m.label(p.key, true, "• "+ansi.Truncate(p.name, max(1, side-14), "…")+"'s agent"))
		}
	}
	if len(right) > h-4 {
		more := len(right) - (h - 5)
		right = append(right[:h-5], m.sub(fmt.Sprintf("  + %d more", more)))
	}
	for len(right) < h-3 {
		right = append(right, "")
	}
	shortcut := ""
	if m.s.hub != nil {
		shortcut = "  Tab      Invite"
	}
	right = append(right, m.sub(shortcut), m.sub("  /export  Plaintext"), m.sub("  Ctrl+C   Leave"))
	if side > 0 {
		head = m.sub("  CONVERSATION")
	} else {
		hint := ""
		if m.s.hub != nil {
			hint = " · Tab invite"
		}
		head += m.sub("   " + state + " · E2EE" + hint)
	}
	if s.log != nil && s.log.file == nil {
		head = m.sub("  Memory only · ") + head
	}
	if status != "Connected" {
		head = m.sub("  " + status)
	}
	rows := []string{head, ""}
	if !m.reveal.IsZero() {
		if s.log != nil && s.log.file == nil {
			state = "Memory only · " + state
		}
		rows = []string{"  " + lip.NewStyle().Bold(true).Render("Room "+inv.id[:8]+" · Invitation") + m.sub("   Ctrl+Y copy · Tab hide")}
		url := m.shown.link()
		for len(url) > 0 {
			n := min(w-4, len(url))
			rows = append(rows, "  "+url[:n])
			url = url[n:]
		}
		rows = append(rows, m.sub("  One use · 5 min · Ctrl+N replaces link.  "+state+" · E2EE"), "")
	}
	top := min(len(rows), h-3)
	rows = rows[:top]
	height := h - top - 2
	note := m.note
	if m.scroll > 0 {
		note = fmt.Sprintf("Scrollback · %d new · End to return", len(events)-m.anchor)
		events = events[:m.anchor]
	}
	lines := m.stream(events, main, height)
	if len(events) == 0 {
		lines = []string{m.sub("  No messages yet. Type below to begin.")}
	}
	rows = append(rows, lines...)
	for len(rows) < h-2 {
		rows = append(rows, "")
	}
	rule := strings.Repeat("─", main-4)
	if note != "" {
		rule = note
	}
	input := strings.ReplaceAll(m.input, "\n", " ↵ ")
	if n := lip.Width(input) - (main - 7); n > 0 {
		input = ansi.TruncateLeft(input, n, "…")
	}
	prompt := "  " + m.label(s.c.key, false, "›") + " " + input
	rows = append(rows, "  "+m.sub(rule), prompt)
	for i, row := range rows {
		if side == 0 {
			rows[i] = fit(row, w)
			continue
		}
		rows[i] = fit(row, main) + m.sub("│") + fit(right[i], side-1)
	}
	v := tea.NewView(strings.Join(rows, "\n"))
	v.AltScreen = true
	v.Cursor = tea.NewCursor(min(main-1, lip.Width(prompt)), h-1)
	return v
}
