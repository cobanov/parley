package main

import (
	"bufio"
	"crypto/aes"
	"crypto/cipher"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const maxEvents = 20000

type journal struct {
	file  *os.File
	box   cipher.AEAD
	id    string
	count int
}

func aead(key []byte) cipher.AEAD {
	block, err := aes.NewCipher(key)
	if err != nil {
		panic(err)
	}
	a, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		panic(err)
	}
	return a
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
	_, logErr := privateStat(base + ".log")
	if logErr != nil && (!live || !os.IsNotExist(logErr)) {
		return nil, nil, logErr
	}
	legacy, err := legacyKey(base)
	if err != nil {
		return nil, nil, err
	}
	if legacy != nil && logErr != nil {
		return nil, nil, logErr
	}
	key := legacy
	if key == nil {
		key, err = historyKey(base, live)
	}
	if live && errors.Is(err, vaultError) {
		// A fresh room can operate without persistence. Never replace a missing
		// journal key, and never write raw keys on a headless system.
		if os.IsNotExist(logErr) {
			return &journal{id: id}, nil, nil
		}
	}
	if err != nil {
		return nil, nil, err
	}
	flags := os.O_RDONLY
	if live {
		// The active profile lock enforces a single writer. Append-only
		// handles on Windows do not permit torn-tail truncation.
		flags = os.O_CREATE | os.O_RDWR
	}
	f, err := openPrivate(base+".log", flags)
	if err != nil {
		return nil, nil, err
	}
	j := &journal{f, aead(key), id, 0}
	var events []event
	r := bufio.NewReaderSize(f, 64<<10)
	var offset int64
	var torn bool
	for {
		line, err := r.ReadSlice('\n')
		if err == io.EOF {
			// A crash may leave only a prefix of the final encrypted record.
			torn = len(line) > 0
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
		if j.count >= maxEvents {
			f.Close()
			return nil, nil, errors.New("local history limit exceeded")
		}
		e.Text = redactLinks(e.Text)
		events = append(events, e)
		j.count++
		offset += int64(len(line))
	}
	// Check the entire journal before migrating a legacy key or repairing its tail.
	if legacy != nil {
		if torn && j.count == 0 {
			f.Close()
			return nil, nil, errors.New("incomplete legacy history")
		}
		if err := migrateKey(base, legacy); err != nil {
			f.Close()
			return nil, nil, err
		}
	}
	if live && torn {
		if err = f.Truncate(offset); err == nil {
			_, err = f.Seek(offset, io.SeekStart)
		}
		if err != nil {
			f.Close()
			return nil, nil, err
		}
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
			base := filepath.Join(dir, id)
			if _, err := privateStat(base + ".log"); err != nil {
				return err
			}
			if _, err := privateStat(base + ".key"); err == nil {
				j, _, err := history(dir, id, false)
				if err != nil {
					return err
				}
				j.file.Close()
			} else if !os.IsNotExist(err) {
				return err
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
	log, err := privateStat(base + ".log")
	if err != nil {
		return err
	}
	if err = deleteKey(base); err != nil {
		return err
	}
	return removePrivate(base+".log", log)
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
		for _, line := range strings.Split(redactLinks(e.Text), "\n") {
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
