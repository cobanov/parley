package main

import (
	"bufio"
	"crypto/cipher"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/gofrs/flock"
)

func stateDir() (string, error) {
	dir := os.Getenv("ROOM_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		switch runtime.GOOS {
		case "windows":
			dir = filepath.Join(os.Getenv("LOCALAPPDATA"), "room")
		case "darwin":
			dir = filepath.Join(home, "Library", "Application Support", "room")
		default:
			dir = filepath.Join(home, ".local", "state", "room")
		}
	}
	if !filepath.IsAbs(dir) {
		return "", errors.New("ROOM_HOME must be absolute")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() || (runtime.GOOS != "windows" && st.Mode().Perm()&0077 != 0) {
		return "", errors.New("use a private state directory (0700)")
	}
	return dir, nil
}

func acquire(dir string) (*flock.Flock, error) {
	f := flock.New(filepath.Join(dir, "active.lock"))
	ok, err := f.TryLock()
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("close the active room first or use another ROOM_HOME")
	}
	return f, nil
}

func writePrivate(path string, b []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(path)
	}
	return err
}

type journal struct {
	file  *os.File
	box   cipher.AEAD
	id    string
	count int
}

func (j *journal) aad() []byte { return []byte(fmt.Sprintf("history/v1/%s/%d", j.id, j.count)) }
func (j *journal) append(e event) error {
	if j.file == nil {
		j.count++
		return nil
	}
	raw, err := json.Marshal(e)
	if err != nil {
		return err
	}
	line := b64.EncodeToString(j.box.Seal(nil, nil, raw, j.aad()))
	if _, err = j.file.WriteString(line + "\n"); err != nil {
		return err
	}
	j.count++
	return j.file.Sync()
}

func history(dir, id string, live bool) (*journal, []event, error) {
	if !validID(id) {
		return nil, nil, errors.New("invalid room ID")
	}
	base := filepath.Join(dir, id)
	if live && os.Getenv("ROOM_HISTORY") == "memory" {
		return &journal{id: id}, nil, nil
	}
	key, err := historyKey(base, live)
	if live && errors.Is(err, vaultError) {
		// A fresh room can operate without persistence. Never replace a missing
		// journal key, and never write raw keys on a headless system.
		_, logErr := os.Stat(base + ".log")
		_, keyErr := os.Stat(base + ".key")
		if os.IsNotExist(logErr) && os.IsNotExist(keyErr) {
			return &journal{id: id}, nil, nil
		}
	}
	if err != nil {
		return nil, nil, err
	}
	flags := os.O_RDONLY
	if live {
		flags = os.O_CREATE | os.O_RDWR | os.O_APPEND
	}
	f, err := os.OpenFile(base+".log", flags, 0600)
	if err != nil {
		return nil, nil, err
	}
	j := &journal{f, aead(key), id, 0}
	var events []event
	r := bufio.NewReaderSize(f, 64<<10)
	var offset int64
	for {
		line, err := r.ReadSlice('\n')
		if err == io.EOF {
			// A crash may leave only a prefix of the final encrypted record.
			if live && len(line) > 0 {
				if err = f.Truncate(offset); err != nil {
					f.Close()
					return nil, nil, err
				}
			}
			break
		}
		var e event
		if err == nil {
			var b []byte
			b, err = b64.DecodeString(string(line[:len(line)-1]))
			if err == nil {
				b, err = j.box.Open(nil, nil, b, j.aad())
			}
			if err == nil {
				err = json.Unmarshal(b, &e)
			}
		}
		if err != nil || !e.valid() || e.Kind != "chat" {
			f.Close()
			return nil, nil, errors.New("corrupt local history")
		}
		events = append(events, e)
		j.count++
		offset += int64(len(line))
	}
	return j, events, nil
}

func listHistory(dir string, w io.Writer) error {
	files, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, f := range files {
		if id, ok := strings.CutSuffix(f.Name(), ".log"); ok && validID(id) {
			if _, err := os.Stat(filepath.Join(dir, id+".key")); err == nil {
				if _, err = historyKey(filepath.Join(dir, id), false); err != nil {
					return err
				}
			}
			if _, err = fmt.Fprintln(w, id); err != nil {
				return err
			}
		}
	}
	return nil
}

func forget(dir, id string) error {
	if !validID(id) {
		return errors.New("invalid room ID")
	}
	lock, err := acquire(dir)
	if err != nil {
		return err
	}
	defer lock.Close()
	base := filepath.Join(dir, id)
	if err = deleteKey(base); err != nil {
		return err
	}
	return os.Remove(base + ".log")
}

func escapeMarkdown(s string) string {
	var b strings.Builder
	for _, r := range s {
		if strings.ContainsRune("\\`*_{}[]<>()#+!|~&", r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

func markdown(id string, events []event) []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "# Room — %s\n", id)
	date := ""
	for _, e := range events {
		t := e.Time.Local()
		if d := t.Format(time.DateOnly); date != d {
			date = d
			fmt.Fprintf(&b, "\n%s\n", d)
		}
		fmt.Fprintf(&b, "\n## %s · %s · %s\n\n", escapeMarkdown(e.label()), t.Format(time.TimeOnly), short(e.Key))
		for _, line := range strings.Split(e.Text, "\n") {
			fmt.Fprintln(&b, "> "+escapeMarkdown(line))
		}
	}
	return []byte(b.String())
}

func exportHistory(dir, id string, w io.Writer) error {
	j, events, err := history(dir, id, false)
	if err != nil {
		return err
	}
	defer j.file.Close()
	_, err = w.Write(markdown(id, events))
	return err
}
