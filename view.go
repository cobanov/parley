package main

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	lip "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Each row pairs a human and agent. Each pair lists light then dark themes.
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

func (m *model) colorIndex(key string) int {
	index, ok := m.colors[key]
	if !ok {
		index = len(m.colors) % len(palette)
		m.colors[key] = index
	}
	return index
}

func (m *model) label(key string, agent bool, text string) string {
	index := m.colorIndex(key)
	pair := palette[index][0]
	if agent {
		pair = palette[index][1]
	}
	return m.ink(pair[0], pair[1]).Bold(true).Render(text)
}

func short(key string) string {
	d := sha256.Sum256([]byte(key))
	return fmt.Sprintf("%x", d[:4])
}

func fit(s string, w int) string {
	s = ansi.Truncate(s, w, "")
	return s + strings.Repeat(" ", max(0, w-lip.Width(s)))
}

func sameGroup(prev, next event) bool {
	return prev.Key == next.Key && prev.Agent == next.Agent && prev.Name == next.Name &&
		prev.message().AgentName == next.message().AgentName &&
		next.Time.Sub(prev.Time) <= 5*time.Minute
}

// Truncate the editable part first, keeping the tag and agent label intact.
func taggedName(name, suffix string, width int) string {
	return ansi.Truncate(name, max(1, width-lip.Width(suffix)), "…") + suffix
}

func (m *model) agentName(owner, key, alias string, width int) string {
	suffix := m.tags.suffix(owner, key, true)
	if alias == "" {
		return taggedName(owner, suffix, width)
	}
	if lip.Width(alias+" · "+owner+suffix) > width {
		suffix = m.tags.suffix(owner, key, false) + " AI"
	}
	space := width - lip.Width(suffix) - 3
	alias = ansi.Truncate(alias, max(space/2, space-lip.Width(owner)), "…")
	return alias + " · " + taggedName(owner, suffix, width-lip.Width(alias)-3)
}

func (m *model) senderLine(e event, width int) string {
	available := max(17, width-19)
	name := taggedName(e.Name, m.tags.suffix(e.Name, e.Key, false), available)
	if e.Agent {
		name = m.agentName(e.Name, e.Key, e.message().AgentName, available)
	}
	stamp := "  " + short(e.Key) + "  " + e.Time.Local().Format("15:04")
	return "  " + m.label(e.Key, e.Agent, name) + m.sub(stamp)
}

// Cache only the visible rows of a frozen scrollback page. Appending
// messages cannot change those rows unless a new name collision adds tags.
type scrollPage struct {
	anchor, offset, width, height int
	dark                          bool
	rows                          []string
}

func (m *model) stream(events []event, w, h int) []string {
	p := m.page
	if m.scroll > 0 && p.offset == m.scroll && p.anchor == len(events) && p.width == w && p.height == h && p.dark == m.dark {
		return p.rows
	}
	// Walk back from the visible tail so a long history stays inexpensive.
	var groups [][]string
	count := 0
	for i := len(events) - 1; i >= 0 && count < h+m.scroll; i-- {
		e := events[i]
		var lines []string
		if i == 0 || !sameGroup(events[i-1], e) {
			if i > 0 {
				lines = append(lines, "")
			}
			lines = append(lines, m.senderLine(e, w))
		}
		for _, l := range strings.Split(ansi.Wrap(e.message().Text, max(1, w-4), ""), "\n") {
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
	visible := all[max(0, end-h):end]
	if m.scroll > 0 {
		m.page = scrollPage{len(events), m.scroll, w, h, m.dark, slices.Clone(visible)}
	}
	return visible
}

type roomView struct {
	events   []event
	people   []participant
	status   string
	latency  time.Duration
	watchers int
	left     *participant
}

func (s *session) viewState() roomView {
	s.mu.Lock()
	defer s.mu.Unlock()
	people := make([]participant, 0, len(s.people))
	for _, p := range s.people {
		people = append(people, p)
	}
	return roomView{s.events, people, s.status, s.latency, s.watchers, s.left}
}

func (m *model) sidebar(room roomView, connectionLine string, width int) []string {
	people := room.people
	sort.Slice(people, func(i, j int) bool {
		if people[i].name == people[j].name {
			return people[i].key < people[j].key
		}
		return people[i].name < people[j].name
	})
	if width == 0 {
		// Reserve the same colors even when the sidebar is collapsed.
		for _, person := range people {
			m.colorIndex(person.key)
		}
		return nil
	}
	h := m.h
	right := []string{"  " + lip.NewStyle().Bold(true).Render("Parley · "+m.s.c.inv.id[:8])}
	if room.status != "Connected" {
		for len(right) < h-2 {
			right = append(right, "")
		}
		return append(right, m.sub("  /export  Plaintext"), m.sub("  /exit    Leave"))
	}
	right = append(right, m.sub("  "+connectionLine), m.sub("  End-to-end encrypted"),
		m.sub(fmt.Sprintf("  Local watchers · %d", room.watchers)), "", m.sub("  ONLINE"))
	var agents []string
	for _, p := range people {
		suffix := m.tags.suffix(p.name, p.key, false)
		if p.key == m.s.c.key {
			suffix += " (you)"
		}
		name := taggedName(p.name, suffix, width-5)
		right = append(right, "  "+m.label(p.key, false, "• "+name))
		for _, alias := range p.agents {
			agent := m.agentName(p.name, p.key, alias, width-5)
			agents = append(agents, "  "+m.label(p.key, true, agent))
		}
	}
	if len(agents) > 0 && len(right)+2 <= h-4 {
		if len(right)+len(agents)+2 <= h-4 {
			right = append(right, "")
		}
		right = append(right, m.sub("  AGENT SENDERS"))
		right = append(right, agents...)
	}
	if len(right) > h-4 {
		more := len(right) - (h - 5)
		right = append(right[:h-5], m.sub(fmt.Sprintf("  + %d more", more)))
	}
	for len(right) < h-4 {
		right = append(right, "")
	}
	shortcut := ""
	if m.s.hub != nil {
		shortcut = "  Ctrl+Y   Copy invite"
	}
	return append(right, m.sub(shortcut), m.sub("  Ctrl+A   Agent prompt"), m.sub("  /export  Plaintext"), m.sub("  /exit    Leave"))
}

func (m *model) heading(room roomView, connectionLine string, side int) []string {
	id := m.s.c.inv.id[:8]
	memoryOnly := m.s.log != nil && m.s.log.file == nil
	if !m.reveal.IsZero() {
		if memoryOnly {
			connectionLine = "Memory only · " + connectionLine
		}
		title := lip.NewStyle().Bold(true).Render("Parley · " + id + " · Invitation")
		rows := []string{"  " + title + m.sub("   Ctrl+Y copy · Tab hide")}
		url := m.shown.link()
		// Let a complete link fit on one line before wrapping it.
		pad := "  "
		if len(url) <= m.w {
			pad = pad[:min(len(pad), m.w-len(url))]
		}
		for len(url) > 0 {
			n := min(m.w-len(pad), len(url))
			rows = append(rows, pad+url[:n])
			url = url[n:]
		}
		if len(rows) > m.h-3 {
			return []string{m.sub("  Resize or Ctrl+Y"), m.sub("  to copy invite")}
		}
		return append(rows, m.sub("  One use · 5 min · Ctrl+N replaces link.  "+connectionLine+" · E2EE"), "")
	}
	if room.status == roomClosed {
		return []string{lip.NewStyle().Bold(true).Render("  "+roomClosed) + m.sub(" · Read only"), ""}
	}
	if room.status != "Connected" {
		return []string{m.sub("  " + room.status), ""}
	}

	var head string
	if side > 0 {
		head = m.sub("  CONVERSATION")
	} else {
		hint := ""
		if m.s.hub != nil {
			hint = " · Ctrl+Y copy · Tab reveal"
		}
		head = lip.NewStyle().Bold(true).Render("  parley  " + id)
		head += m.sub("   " + connectionLine + " · E2EE" + hint + " · Ctrl+A agent")
	}
	if memoryOnly {
		head = m.sub("  Memory only · ") + head
	}
	detail := ""
	if side == 0 {
		detail = fmt.Sprintf("  Local watchers · %d", room.watchers)
	}
	if p := room.left; p != nil {
		left := "  " + taggedName(p.name, m.tags.suffix(p.name, p.key, false)+" left", m.w-side-3)
		if detail != "" && lip.Width(left+detail)+1 <= m.w {
			left = detail + " ·" + left
		}
		detail = left
	}
	if remaining := maxEvents - len(room.events); remaining <= 500 {
		detail = fmt.Sprintf("  %d left · /export", remaining)
		if m.w-side >= 50 {
			detail = fmt.Sprintf("  Chat ends in %d messages · /export", remaining)
			if m.s.hub != nil {
				detail = fmt.Sprintf("  Room closes in %d messages · /export", remaining)
			}
		}
	}
	return []string{head, m.sub(detail)}
}

func (m *model) prompt(width int) string {
	input := strings.ReplaceAll(m.input, "\n", " ↵ ")
	if n := lip.Width(input) - (width - 7); n > 0 {
		input = ansi.TruncateLeft(input, n, "…")
	}
	return "  " + m.label(m.s.c.key, false, "›") + " " + input
}

func (m *model) View() tea.View {
	w, h := m.w, m.h
	if w < 20 || h < 6 {
		v := tea.NewView("Resize terminal")
		v.AltScreen = true
		return v
	}

	room := m.s.viewState()
	events := room.events
	// Remember collisions through disconnects. Index each chat only once.
	if m.tags == nil {
		m.tags = make(nameTags)
	}
	for _, e := range events[m.indexed:] {
		if m.tags.add(e.Name, e.Key) {
			m.page = scrollPage{}
		}
	}
	m.indexed = len(events)
	for _, p := range room.people {
		if m.tags.add(p.name, p.key) {
			m.page = scrollPage{}
		}
	}
	connectionLine := room.status
	if room.latency > 0 {
		connectionLine += fmt.Sprintf(" · %d ms", max(1, room.latency.Milliseconds()))
	}
	side := 0
	if w >= 88 && h >= 14 && m.reveal.IsZero() {
		side = max(25, w/4)
	}
	main := w - side
	right := m.sidebar(room, connectionLine, side)
	rows := m.heading(room, connectionLine, side)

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
		if room.status != "Connected" {
			lines = nil
		} else if m.s.hub != nil && m.reveal.IsZero() {
			lines = []string{"  Invitation ready · one use · 5 min", m.sub("  Ctrl+Y copy   Tab reveal   Ctrl+N replace")}
			if main < 46 {
				lines = []string{"  Ctrl+Y copy invite", "  Tab reveal link", "  Ctrl+N replace"}
			}
			lines = lines[:min(len(lines), height)]
		}
	}
	rows = append(rows, lines...)
	for len(rows) < h-2 {
		rows = append(rows, "")
	}

	if note == "" {
		note = strings.Repeat("─", main-4)
		if room.status != "Connected" && room.status != "Reconnecting" {
			if side == 0 {
				note = "/exit · /export plaintext"
			} else if m.s.log != nil && m.s.log.file == nil {
				note = "Memory only · Export before leaving to keep a copy"
			}
		}
	}
	prompt := m.prompt(main)
	rows = append(rows, "  "+m.sub(note), prompt)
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
