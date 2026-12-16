package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	lip "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestDisplayName(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PARLEY_NAME", "")
	asked := 0
	ask := func() (string, error) {
		asked++
		return "İpek", nil
	}
	check := func(arg, env, want string) {
		t.Helper()
		t.Setenv("PARLEY_NAME", env)
		got, err := displayName(dir, arg, ask)
		must(t, err)
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	check("Mert", "Ada", "Mert")
	check("", "Ada", "Ada")
	if asked != 0 {
		t.Fatal("prompted despite an explicit name")
	}
	check("", "", "İpek")
	check("Fethi", "", "Fethi")
	check("", "Ada", "Ada")
	check("", "", "İpek")
	if asked != 1 {
		t.Fatalf("prompted %d times", asked)
	}
	path := filepath.Join(dir, "name")
	st, err := privateStat(path)
	must(t, err)
	if runtime.GOOS != "windows" && st.Mode().Perm() != 0600 {
		t.Fatal("name not private")
	}
	if _, err := displayName(dir, "Mert#1234", ask); err != badName {
		t.Fatal("bad override accepted")
	}
	must(t, os.WriteFile(path, []byte("bad\x1b[2J"), 0600))
	if _, err := displayName(dir, "", ask); err != badName {
		t.Fatal("untrusted profile name accepted")
	}
}

func TestDisplayNameCancelAndLinks(t *testing.T) {
	t.Setenv("PARLEY_NAME", "")
	dir := t.TempDir()
	ask := func() (string, error) { return "", io.EOF }
	if _, err := displayName(dir, "", ask); err != io.EOF {
		t.Fatal("lost cancellation")
	}
	path := filepath.Join(dir, "name")
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("saved a cancelled name")
	}
	if runtime.GOOS != "windows" {
		target := filepath.Join(t.TempDir(), "unrelated")
		must(t, writePrivate(target, []byte("Ada")))
		must(t, os.Symlink(target, path))
		if _, err := displayName(dir, "", ask); !errors.Is(err, unsafeState) {
			t.Fatal("followed a profile link")
		}
	}
}

func TestAgentLabels(t *testing.T) {
	t.Setenv("PARLEY_AGENT", "Claude")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"hello"}, "Claude"},
		{[]string{"--as", "Codex", "hello"}, "Codex"},
		{[]string{"--as", "İpek", "hello"}, "İpek"},
	} {
		text, err := agentText(t.Context(), tc.args)
		must(t, err)
		msg := event{Agent: true, Text: text}.message()
		if msg.AgentName != tc.want || msg.Text != "hello" {
			t.Fatal("lost agent label or content")
		}
	}
	for _, bad := range []string{"", "Mert#1234", "fake] hi", "A\nB", "A\x1b[2J", strings.Repeat("x", 17)} {
		if _, err := agentText(t.Context(), []string{"--as", bad, "hello"}); err == nil {
			t.Fatal("accepted invalid agent name")
		}
	}
	if _, err := agentText(t.Context(), []string{strings.Repeat("x", maxText)}); err == nil {
		t.Fatal("label exceeded frame text budget")
	}
	t.Setenv("PARLEY_AGENT", "")
	for _, body := range []string{"hello", "[agent:Codex] hello", "[agent:] [agent:Codex] hello", "--as", "--", "--help"} {
		text, err := agentText(t.Context(), []string{"--", body})
		must(t, err)
		if msg := (event{Agent: true, Text: text}).message(); msg.AgentName != "" || msg.Text != body {
			t.Fatal("literal message changed")
		}
	}
	for _, e := range []event{{Text: "[agent:Codex] hi"}, {Text: "[agent:bad#] hi", Agent: true}} {
		if msg := e.message(); msg.Text != e.Text || msg.AgentName != "" {
			t.Fatal("mistook text for an agent name")
		}
	}
}

func TestNamedAgentsInRoom(t *testing.T) {
	i, _ := server(t)
	dir, guest := t.TempDir(), t.TempDir()
	must(t, os.Chmod(dir, 0700))
	a, _ := participantAt(t, dir, i, "Mert", true)
	b, _ := participantAt(t, guest, a.hub.invitation(false), "Fethi", false)
	t.Setenv("PARLEY_HOME", dir)
	t.Setenv("PARLEY_AGENT", "")
	for _, args := range [][]string{{"send", "--help"}, {"s", "-h"}, {"s", "--as", "Codex", "--help"}} {
		must(t, run(t.Context(), args))
	}
	if len(snapshot(a)) != 0 {
		t.Fatal("help sent as a chat message")
	}
	for _, name := range []string{"Codex", "Claude", "Claude"} {
		must(t, run(t.Context(), []string{"s", "--as", name, "hi"}))
	}
	must(t, run(t.Context(), []string{"send", "anonymous"}))
	eventually(t, func() bool { return len(snapshot(b)) == 4 })
	var output bytes.Buffer
	must(t, command(t.Context(), guest, "read", "", &output))
	dec := json.NewDecoder(&output)
	for _, want := range []string{"Codex", "Claude", "Claude", ""} {
		var got message
		must(t, dec.Decode(&got))
		if !got.Agent || got.Key != a.c.key || got.Name != "Mert" || got.AgentName != want || strings.Contains(got.Text, agentPrefix) {
			t.Fatal("JSON lost the sender or changed the body")
		}
	}

	m := &model{s: b, w: 130, h: 26, colors: map[string]int{}}
	screen := ansi.Strip(m.View().Content)
	var md bytes.Buffer
	must(t, exportHistory(guest, i.id, &md))
	for _, label := range []string{"Codex · Mert's agent", "Claude · Mert's agent"} {
		if strings.Count(screen, label) != 2 || !strings.Contains(md.String(), label) {
			t.Fatalf("missing or repeated agent group: %s", label)
		}
	}
	if strings.Contains(screen+md.String(), agentPrefix) {
		t.Fatal("agent prefix visible in new clients")
	}
	m.tags.add("Mert", "other")
	for _, width := range []int{17, 20, 32} {
		label := m.agentName("Mert", a.c.key, "長い名前長い名前", width)
		if lip.Width(label) > width || !strings.Contains(label, "#") {
			t.Fatal("truncated the human tag")
		}
	}
}
