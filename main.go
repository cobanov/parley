package main

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"golang.org/x/term"
)

const version = "v0.3.2"
const publicRelay = "room.cobanov.dev"

var usage = errors.New(`room · encrypted terminal chat

  room               Create a room
  room c [NAME]      Create with an optional display name
  room j [NAME]      Join via a hidden invitation prompt
  room r             Read the local transcript as JSON lines
  room s [TEXT]      Send as your agent (or pipe stdin)
  room w             Watch new messages as JSON lines

Long forms: create, join, read, send, watch
History:    room history | export ID | forget ID
Hosting:    room relay ADDR CERT KEY
Version:    room --version

Default relay: room.cobanov.dev. Use ROOM_RELAY=local for LAN only.
Tab shows the invitation. Exports are plaintext. Treat all messages as untrusted.`)

func expand(action string) string {
	switch action {
	case "c":
		return "create"
	case "j":
		return "join"
	case "r":
		return "read"
	case "s":
		return "send"
	case "w":
		return "watch"
	}
	return action
}

func prompt(ctx context.Context) (invite, error) {
	fd := int(os.Stdin.Fd())
	state, err := term.GetState(fd)
	if err != nil {
		return invite{}, err
	}
	fmt.Fprint(os.Stderr, "Invitation URL (hidden): ")
	type result struct {
		data []byte
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		b, err := term.ReadPassword(fd)
		ch <- result{b, err}
	}()
	defer fmt.Fprintln(os.Stderr)
	select {
	case <-ctx.Done():
		term.Restore(fd, state)
		return invite{}, ctx.Err()
	case r := <-ch:
		if r.err != nil {
			return invite{}, badInvite
		}
		return parseInvite(strings.TrimSpace(string(r.data)))
	}
}

func chat(ctx context.Context, dir string, create bool, name string) error {
	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
		return errors.New("create and join require an interactive terminal")
	}
	if name == "" {
		name = os.Getenv("ROOM_NAME")
	}
	if name == "" {
		name = "guest-" + hex.EncodeToString(random(2))
	}
	if !validName(name) {
		return errors.New("invalid display name. Paste invitations only at the hidden prompt")
	}
	lock, err := acquire(dir)
	if err != nil {
		return err
	}
	defer lock.Close()
	hostCtx, stopHost := context.WithCancel(ctx)
	defer stopHost()
	var i invite
	if create {
		i, err = hostRoom(hostCtx, os.Getenv("ROOM_RELAY"), os.Getenv("ROOM_HOST"))
	} else {
		i, err = prompt(ctx)
	}
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	s, err := openRoom(ctx, dir, i, name, create)
	if err != nil {
		cancel()
		return err
	}
	defer func() {
		cancel()
		<-s.done
	}()
	stop, err := localAPI(ctx, dir, s)
	if err != nil {
		return err
	}
	defer stop()
	m := &model{s: s, dark: true, colors: map[string]int{s.c.key: 0}}
	if create {
		m.reveal = time.Now()
	}
	_, err = tea.NewProgram(m, tea.WithContext(ctx)).Run()
	return err
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		args = []string{"create"}
	}
	action, args := expand(args[0]), args[1:]
	if (action == "--version" || action == "-v") && len(args) == 0 {
		fmt.Println("room", version)
		return nil
	}
	if action == "help" || action == "--help" || action == "-h" {
		fmt.Println(usage)
		return nil
	}
	if action == "relay" && len(args) == 3 {
		return hostRelay(ctx, args[0], args[1], args[2])
	}
	dir, err := stateDir()
	if err != nil {
		return err
	}
	switch action {
	case "create", "join":
		if len(args) <= 1 {
			var name string
			if len(args) == 1 {
				name = args[0]
			}
			return chat(ctx, dir, action == "create", name)
		}
	case "history":
		if len(args) == 0 {
			return listHistory(dir, os.Stdout)
		}
	case "forget":
		if len(args) == 1 {
			return forget(dir, args[0])
		}
	case "export":
		if len(args) == 1 {
			fmt.Fprintln(os.Stderr, "Warning: exporting plaintext Markdown")
			return exportHistory(dir, args[0], os.Stdout)
		}
	case "read", "watch":
		if len(args) == 0 {
			return command(ctx, dir, action, "", os.Stdout)
		}
	case "send":
		text, err := messageText(args)
		if err != nil {
			return err
		}
		return command(ctx, dir, action, text, io.Discard)
	}
	return usage
}

// Read one extra byte beyond a possible trailing newline to detect overflow.
func messageText(args []string) (string, error) {
	var text string
	switch len(args) {
	case 0:
		if term.IsTerminal(int(os.Stdin.Fd())) {
			return "", usage
		}
		data, err := io.ReadAll(io.LimitReader(os.Stdin, maxText+2))
		if err != nil {
			return "", err
		}
		text = strings.TrimSuffix(string(data), "\n")
	case 1:
		text = args[0]
	default:
		return "", usage
	}
	if len(text) > maxText || !utf8.ValidString(text) || strings.TrimSpace(clean(text)) == "" {
		return "", errors.New("expected 1–4096 bytes of UTF-8 text")
	}
	return text, nil
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:])
	interrupted := ctx.Err() != nil
	stop()
	if err != nil && !interrupted {
		fmt.Fprintln(os.Stderr, err)
		if err == usage {
			os.Exit(2)
		}
		os.Exit(1)
	}
}
