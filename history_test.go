package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zalando/go-keyring"
)

func TestMissingFinalNewline(t *testing.T) {
	dir, i := t.TempDir(), invitation(t)
	c := newCodec(i, "Ada")
	j, _, err := history(dir, i.id, true)
	must(t, err)
	e := event{c.key, c.name, false, 1, time.Now().UTC(), "chat", "keep this"}
	must(t, j.append(e))
	must(t, j.file.Close())
	path := filepath.Join(dir, i.id+".log")
	data, err := os.ReadFile(path)
	must(t, err)
	must(t, os.Truncate(path, int64(len(data)-1)))
	var buf bytes.Buffer
	must(t, exportHistory(dir, i.id, &buf))
	st, err := os.Stat(path)
	must(t, err)
	if !strings.Contains(buf.String(), e.Text) || st.Size() != int64(len(data)-1) {
		t.Fatal("export dropped or changed the record")
	}
	j, events, err := history(dir, i.id, true)
	must(t, err)
	if len(events) != 1 || events[0] != e {
		t.Fatal("lost valid final record")
	}
	e.Seq++
	e.Text = "after repair"
	must(t, j.append(e))
	must(t, j.file.Close())
	j, events, err = history(dir, i.id, false)
	must(t, err)
	must(t, j.file.Close())
	if len(events) != 2 || events[1] != e {
		t.Fatal("invalid record boundary after repair")
	}
}

func TestHistoryKeepsListingAfterError(t *testing.T) {
	dir := t.TempDir()
	bad, good := strings.Repeat("a", 32), strings.Repeat("b", 32)
	must(t, writePrivate(filepath.Join(dir, bad+".key"), random(32)))
	must(t, writePrivate(filepath.Join(dir, bad+".log"), []byte("corrupt\n")))
	j, _, err := history(dir, good, true)
	must(t, err)
	must(t, j.file.Close())
	var out bytes.Buffer
	err = listHistory(dir, &out)
	if !errors.Is(err, corruptHistory) || !strings.Contains(err.Error(), bad) || out.String() != good+"\n" {
		t.Fatal(err, out.String())
	}
}

func TestRetryForget(t *testing.T) {
	dir, id := t.TempDir(), invitation(t).id
	base := filepath.Join(dir, id)
	j, _, err := history(dir, id, true)
	must(t, err)
	must(t, j.file.Close())
	keyring.MockInitWithError(errors.New("locked"))
	defer keyring.MockInit()
	if forget(dir, id) == nil {
		t.Fatal("ignored locked key store")
	}
	// Simulate a crash between deleting the key and unlinking the log.
	must(t, os.Rename(base+".log", base+".deleting"))
	keyring.MockInitWithError(keyring.ErrNotFound)
	if _, _, err := history(dir, id, true); err != pendingForget {
		t.Fatal("created a replacement log", err)
	}
	must(t, writePrivate(base+".log", []byte("replacement")))
	if forget(dir, id) == nil {
		t.Fatal("accepted a changed file")
	}
	must(t, os.Remove(base+".log"))
	must(t, forget(dir, id))
	if _, err := os.Stat(base + ".deleting"); !os.IsNotExist(err) {
		t.Fatal("pending log remains")
	}
}

func TestHistoryFailurePreservesInvitation(t *testing.T) {
	i, _ := server(t)
	host, _ := participantAt(t, t.TempDir(), i, "Ada", true)
	guest := host.hub.invitation(false)
	dir := t.TempDir()
	j, _, err := history(dir, i.id, true)
	must(t, err)
	must(t, j.file.Close())
	keyring.MockInitWithError(errors.New("locked"))
	defer keyring.MockInit()
	if _, err := openRoom(t.Context(), dir, guest, "Bora", false); err != vaultError {
		t.Fatal(err)
	}
	if !host.hub.current(guest.secret) {
		t.Fatal("consumed invitation before opening history")
	}
	keyring.MockInit()
	participantAt(t, t.TempDir(), guest, "Bora", false)
}

func TestMemoryHistoryLimit(t *testing.T) {
	t.Setenv("PARLEY_HISTORY", "memory")
	i, _ := server(t)
	host, _ := participantAt(t, t.TempDir(), i, "Ada", true)
	guest, _ := participantAt(t, t.TempDir(), host.hub.invitation(false), "Bora", false)
	// Only this chat will touch the counter. No earlier chat was sent.
	host.log.count = maxEvents - 1
	must(t, host.submit(t.Context(), "final message", false))
	eventually(t, func() bool {
		return host.viewState().status == historyFull.Error() && guest.viewState().status == roomClosed
	})
	if len(snapshot(host)) != 1 || len(snapshot(guest)) != 1 {
		t.Fatal("lost final message")
	}
}
