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

var historyFull = errors.New("history full — export before leaving")
var pendingForget = errors.New("unfinished deletion — retry parley forget")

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

// Check an existing journal before spending a one-use ticket. Do not
// create a file or key for a new room until its creator admits us.
func existingHistory(dir, id string) (*journal, []event, error) {
	if !validID(id) {
		return nil, nil, badInvite
	}
	if setting("HISTORY") != "memory" {
		for _, suffix := range []string{".log", ".deleting", ".key"} {
			if _, err := os.Lstat(filepath.Join(dir, id+suffix)); !os.IsNotExist(err) {
				j, events, err := history(dir, id, true)
				if err == nil && len(events) == maxEvents {
					j.file.Close()
					return nil, nil, historyFull
				}
				return j, events, err
			}
		}
	}
	return nil, nil, nil
}

func history(dir, id string, live bool) (*journal, []event, error) {
	if !validID(id) {
		return nil, nil, errors.New("invalid room ID")
	}
	base := filepath.Join(dir, id)
	if live && setting("HISTORY") == "memory" {
		return &journal{id: id}, nil, nil
	}
	if _, err := os.Lstat(base + ".deleting"); !os.IsNotExist(err) {
		return nil, nil, pendingForget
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
	// Only fresh rooms may fall back to memory. Never replace a lost journal key.
	if live && errors.Is(err, vaultError) && os.IsNotExist(logErr) {
		return &journal{id: id}, nil, nil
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
	j := &journal{file: f, box: aead(key), id: id}
	events, err := j.load(base, legacy, live)
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return j, events, nil
}

var corruptHistory = errors.New("corrupt local history")

func (j *journal) decodeRecord(line []byte) (event, error) {
	sealed, err := b64.DecodeString(string(line))
	if err != nil {
		return event{}, corruptHistory
	}
	plain, err := j.box.Open(nil, nil, sealed, j.aad())
	if err != nil {
		return event{}, corruptHistory
	}
	var e event
	if json.Unmarshal(plain, &e) != nil || !e.valid() || e.Kind != "chat" {
		return event{}, corruptHistory
	}
	return e, nil
}

// Verify all complete records before migrating a key or repairing a torn tail.
func (j *journal) load(base string, legacy []byte, live bool) ([]event, error) {
	var events []event
	r := bufio.NewReaderSize(j.file, 64<<10)
	var offset int64
	var torn, missingNewline bool
	for {
		line, err := r.ReadSlice('\n')
		if err == io.EOF && len(line) == 0 {
			break
		}
		if err != nil && err != io.EOF {
			return nil, corruptHistory
		}
		missingNewline = err == io.EOF
		record := line
		if !missingNewline {
			record = line[:len(line)-1]
		}
		e, err := j.decodeRecord(record)
		if err != nil {
			if !missingNewline {
				return nil, err
			}
			torn = true
			break
		}
		if j.count >= maxEvents {
			return nil, errors.New("local history limit exceeded")
		}
		e.Text = redactLinks(e.Text)
		events = append(events, e)
		j.count++
		offset += int64(len(line))
	}

	if legacy != nil {
		if torn && j.count == 0 {
			return nil, errors.New("incomplete legacy history")
		}
		if err := migrateKey(base, legacy); err != nil {
			return nil, err
		}
	}
	if live && missingNewline && !torn {
		if _, err := j.file.WriteString("\n"); err != nil {
			return nil, err
		}
		if err := j.file.Sync(); err != nil {
			return nil, err
		}
	}
	if live && torn {
		if err := j.file.Truncate(offset); err != nil {
			return nil, err
		}
		if _, err := j.file.Seek(offset, io.SeekStart); err != nil {
			return nil, err
		}
	}
	return events, nil
}

func listHistory(dir string, w io.Writer) error {
	files, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var failures []error
	for _, f := range files {
		if id, ok := strings.CutSuffix(f.Name(), ".deleting"); ok && validID(id) {
			failures = append(failures, fmt.Errorf("%w %s", pendingForget, id))
			continue
		}
		id, ok := strings.CutSuffix(f.Name(), ".log")
		if !ok || !validID(id) {
			continue
		}
		if err := checkHistory(dir, id); err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", id, err))
			continue
		}
		if _, err := fmt.Fprintln(w, id); err != nil {
			return err
		}
	}
	return errors.Join(failures...)
}

func checkHistory(dir, id string) error {
	base := filepath.Join(dir, id)
	if _, err := privateStat(base + ".log"); err != nil {
		return err
	}
	if _, err := privateStat(base + ".key"); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	j, _, err := history(dir, id, false)
	if err != nil {
		return err
	}
	return j.file.Close()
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
	// The log itself marks a pending deletion. A retry can only remove that
	// same private file, never a replacement at the normal journal path.
	path, pending := base+".log", base+".deleting"
	_, err = os.Lstat(pending)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	retry := err == nil
	source := path
	if retry {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			return unsafeState
		}
		source = pending
	}
	// Windows may defer file identity lookup on a path-based Stat. Capture
	// it on the verified handle before moving the file to its pending name.
	f, err := openPrivate(source, os.O_RDONLY)
	if err != nil {
		return err
	}
	log, err := f.Stat()
	f.Close()
	if err != nil {
		return err
	}
	if !retry {
		if _, err := legacyKey(base); err != nil {
			return err
		}
		if err := os.Rename(path, pending); err != nil {
			return err
		}
	}
	st, err := privateStat(pending)
	if err != nil || !os.SameFile(st, log) {
		return unsafeState
	}
	if err := deleteKey(base, retry); err != nil {
		if !retry {
			return errors.Join(err, os.Rename(pending, path))
		}
		return err
	}
	return removePrivate(pending, log)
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
	tags := make(nameTags)
	for _, e := range events {
		tags.add(e.Name, e.Key)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# Room — %s\n", id)
	date := ""
	for _, e := range events {
		t := e.Time.Local()
		if d := t.Format(time.DateOnly); date != d {
			date = d
			fmt.Fprintf(&b, "\n%s\n", d)
		}
		msg := e.message()
		label := escapeMarkdown(e.Name) + tags.suffix(e.Name, e.Key, e.Agent)
		if msg.AgentName != "" {
			label = escapeMarkdown(msg.AgentName) + " · " + label
		}
		fmt.Fprintf(&b, "\n## %s · %s · %s\n\n", label, t.Format(time.TimeOnly), short(e.Key))
		for _, line := range strings.Split(redactLinks(msg.Text), "\n") {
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
