package main

import (
	"context"
	"os/exec"
	"runtime"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/clipperhouse/uax29/v2/graphemes"
)

type refreshed struct{}
type copied string
type sent struct{ err error }
type hide time.Time
type model struct {
	s                      *session
	w, h, scroll, anchor   int
	dark, sending, copying bool
	pasteRejected          bool
	page                   scrollPage
	input, note            string
	reveal                 time.Time
	shown                  invite
	colors                 map[string]int
	tags                   nameTags
	indexed                int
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
	m.note = ""
	m.shown = m.s.hub.invitation(false)
	m.reveal = time.Now().Add(30 * time.Second)
	deadline := m.reveal
	return tea.Tick(30*time.Second, func(time.Time) tea.Msg { return hide(deadline) })
}

func (m *model) Init() tea.Cmd {
	return tea.Batch(m.listen(), tea.RequestBackgroundColor)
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
		m.pasteRejected = true
		m.scroll = 0
		m.note = "Over 4096 bytes · Edit or Ctrl+U to clear"
		return
	}
	m.pasteRejected = false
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
			m.note = "Invitation used or expired · Ctrl+Y copies a new one"
		}
		select {
		case <-m.s.done:
			m.reveal = time.Time{}
			m.note = ""
			return m, nil
		default:
			return m, m.listen()
		}
	case copied:
		m.copying = false
		m.note = string(v)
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
	k := key.String()
	switch k {
	case "ctrl+n", "ctrl+y", "ctrl+a", "tab", "ctrl+i":
		select {
		case <-m.s.done:
			m.note = "Session ended · /exit or /export"
			return nil
		default:
		}
	}
	switch k {
	case "ctrl+c", "ctrl+d":
		return tea.Quit
	case "ctrl+n":
		if m.s.hub != nil {
			m.s.hub.invitation(true)
			m.reveal = time.Time{}
			m.note = "New invitation · Ctrl+Y copy · Tab reveal"
		}
	case "tab", "ctrl+i":
		if m.reveal.IsZero() {
			return m.show()
		}
		m.reveal = time.Time{}
	case "ctrl+a":
		m.scroll = 0
		return m.copyText(agentPrompt)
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
		if k == "up" {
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
			m.pasteRejected = false
			m.note = ""
			m.input = ""
		}
	case "backspace":
		if !m.sending {
			m.pasteRejected = false
			m.note = ""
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
	if m.s.hub == nil {
		m.note = "Only the creator can issue invitations"
		return nil
	}
	return m.copyText(m.s.hub.invitation(false).link())
}

func (m *model) copyText(text string) tea.Cmd {
	m.reveal = time.Time{}
	if m.copying {
		m.note = "Clipboard busy · try again"
		return nil
	}
	success := "Invitation copied · clear your clipboard"
	failure := "Copy failed · Tab to reveal"
	m.note = "Copy requested · requires OSC 52 · clear your clipboard"
	if text == agentPrompt {
		success = "Agent prompt copied · paste into your agent"
		failure = "Copy failed · run parley agent"
		m.note = "Check clipboard · or run parley agent"
	}
	if runtime.GOOS != "darwin" {
		return tea.SetClipboard(text)
	}

	// Serialize clipboard writes so an invitation cannot overwrite a newer prompt.
	m.copying = true
	m.note = "Copying…"
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "/usr/bin/pbcopy")
		cmd.Stdin = strings.NewReader(text)
		if cmd.Run() != nil {
			return copied(failure)
		}
		return copied(success)
	}
}

func (m *model) submitInput() tea.Cmd {
	if m.sending {
		return nil
	}
	m.reveal = time.Time{}
	if m.pasteRejected {
		m.scroll = 0
		m.note = "Edit or Ctrl+U to clear the draft first"
		return nil
	}
	text := strings.TrimSpace(m.input)
	switch text {
	case "":
		return nil
	case "/exit", "/quit":
		return tea.Quit
	case "/export":
		m.input = ""
		m.scroll = 0
		events, _ := m.s.transcript()
		id := m.s.c.inv.id
		path := "parley-" + id[:8] + "-" + time.Now().Format("20060102-150405") + ".md"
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
