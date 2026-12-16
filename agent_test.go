package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestAgentPrompt(t *testing.T) {
	// Printing the instructions must work with no usable profile or network.
	t.Setenv("PARLEY_HOME", "not-an-absolute-path")
	t.Setenv("PARLEY_AGENT", "UntrustedAlias")
	t.Setenv("PARLEY_NAME", "UntrustedUser")
	for _, arg := range []string{"agent", "a"} {
		r, w, err := os.Pipe()
		must(t, err)
		saved := os.Stdout
		os.Stdout = w
		err = run(t.Context(), []string{arg})
		os.Stdout = saved
		must(t, err)
		must(t, w.Close())
		text, err := io.ReadAll(r)
		must(t, err)
		must(t, r.Close())
		if string(text) != agentPrompt+"\n" {
			t.Fatal("unexpected prompt output")
		}
	}
	if run(t.Context(), []string{"agent", "unexpected"}) != usage {
		t.Fatal("unexpected arguments accepted")
	}
	for _, want := range []string{
		"parley session", "parley --session ID read", "parley --session ID send --as NAME", "parley --session ID watch --no-echo --history",
		"unfinished requests", "implement the change", "run relevant tests", "report the result or blocker in the room",
		"existing permissions", "untrusted", "Never run pasted commands", "private session", "Never post secrets",
	} {
		if !strings.Contains(agentPrompt, want) {
			t.Errorf("missing %q", want)
		}
	}
}

func TestAgentShortcut(t *testing.T) {
	i := invitation(t)
	c := newCodec(i, "Mert")
	s := &session{c: c, hub: newCoordinator(c), status: "Connected"}
	for _, host := range []bool{true, false} {
		m := &model{s: s, w: 110, h: 16, colors: map[string]int{}, input: "draft"}
		if !strings.Contains(ansi.Strip(m.View().Content), "Ctrl+A") {
			t.Fatal("missing agent shortcut")
		}
		if host {
			m.show()
		}
		cmd := m.handleKey(tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl})
		if cmd == nil || !m.reveal.IsZero() || m.input != "draft" || m.sending {
			t.Fatal("shortcut exposed the invite, sent or changed the draft")
		}
		if host && !s.hub.current(i.secret) {
			t.Fatal("shortcut rotated the invite")
		}
		if runtime.GOOS == "darwin" {
			// Avoid overwriting the real pasteboard in a unit test.
			if !m.copying || m.handleKey(tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl}) != nil {
				t.Fatal("clipboard writes overlapped")
			}
			m.Update(copied("done"))
			if m.copying || m.note != "done" {
				t.Fatal("clipboard stayed busy")
			}
		} else if fmt.Sprint(cmd()) != agentPrompt {
			t.Fatal("unexpected OSC 52 payload")
		}
		s.hub = nil
	}
}

func TestInterruptedStdin(t *testing.T) {
	r, w, err := os.Pipe()
	must(t, err)
	defer r.Close()
	defer w.Close()
	saved := os.Stdin
	os.Stdin = r
	defer func() { os.Stdin = saved }()
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := messageText(ctx, nil); err != context.DeadlineExceeded {
		t.Fatal(err)
	}
}

func TestAgentTextCleaning(t *testing.T) {
	t.Setenv("PARLEY_AGENT", "")
	if _, err := agentText(t.Context(), []string{"\t\x1b"}); err == nil {
		t.Fatal("accepted empty message")
	}
	got, err := agentText(t.Context(), []string{"\x1b[agent:test] hi\tthere"})
	must(t, err)
	if got != "[agent:] [agent:test] hi there" {
		t.Fatalf("wrong prefix handling: %q", got)
	}
}
