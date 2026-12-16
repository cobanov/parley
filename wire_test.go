package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func invitation(t *testing.T) invite {
	t.Helper()
	i, err := newInvite("room.example", "")
	must(t, err)
	return i
}

func TestInvitation(t *testing.T) {
	i := invitation(t)
	i.owner = nil
	if i.link() != "https://room.example/j#v2."+i.secret+"."+i.identity {
		t.Fatal("expected a shared path and the full v2 fragment")
	}
	legacy := "https://room.example/r/" + i.id + "#v2." + i.secret + "." + i.identity
	for _, link := range []string{i.link(), legacy} {
		if got, err := parseInvite(link); err != nil || got != i {
			t.Fatal("invitation changed room or credentials")
		}
	}
	lan := i
	lan.pin = b64.EncodeToString(random(32))
	for _, link := range []string{lan.link(), legacy + "." + lan.pin} {
		if got, err := parseInvite(link); err != nil || got != lan {
			t.Fatal("LAN invitation lost its relay pin")
		}
	}
	for _, bad := range []string{
		i.link() + "#", i.link() + "\n", strings.Replace(i.link(), "https:", "http:", 1),
		strings.Replace(legacy, i.identity, b64.EncodeToString(random(32)), 1),
		strings.Replace(i.link(), "/j#", "/%6a#", 1),
		strings.Replace(i.link(), "/j#", "/j/#", 1),
		strings.Replace(i.link(), "/j#", "/r/#", 1),
		strings.Replace(i.link(), "#v2.", "#v3.", 1),
		strings.Replace(i.link(), "#v2.", "#v2%2E", 1),
		i.link()[:len(i.link())-1],
		strings.Replace(i.link(), i.host, "evil@"+i.host, 1),
		strings.Replace(i.link(), "#", "?debug=true#", 1),
		strings.Replace(legacy, i.id, "../shared", 1), i.link() + ".abc",
	} {
		if _, err := parseInvite(bad); err != badInvite {
			t.Fatal("ambiguous invitation accepted")
		}
	}
	if i.access() == i.secret {
		t.Fatal("key reuse")
	}
}

func TestEndpointSignatures(t *testing.T) {
	i := invitation(t)
	a, b := newCodec(i, "Mert"), newCodec(i, "Fethi")
	data, _, err := a.sign("chat", "confidential message 🔑", true)
	must(t, err)
	e, err := b.verify(data)
	must(t, err)
	if e.Key != a.key || !e.Agent || e.Text != "confidential message 🔑" {
		t.Fatal("wrong sender or content")
	}
	if _, err := newCodec(invitation(t), "Other").verify(data); err == nil {
		t.Fatal("cross-room frame")
	}
	tampered := bytes.Clone(data)
	tampered[len(data)-1] ^= 1
	if _, err := b.verify(tampered); err == nil {
		t.Fatal("corruption accepted")
	}
	// Even another group member with the AEAD key cannot edit a signed event.
	aad := []byte(domain + i.id)
	plain := data
	forged := bytes.Replace(plain, []byte("Mert"), []byte("Fake"), 1)
	if _, err := b.verify(forged); err == nil {
		t.Fatal("forgery accepted")
	}
	e.Text = "\x1b]52;c;SGVsbG8=\a"
	raw, _ := json.Marshal(e)
	sig := ed25519.Sign(a.priv, append(aad, raw...))
	if _, err := b.verify(append(sig, raw...)); err == nil {
		t.Fatal("signed terminal controls accepted")
	}
}

func TestJournalExportForget(t *testing.T) {
	i := invitation(t)
	dir := t.TempDir()
	c := newCodec(i, "İpek")
	j, events, err := history(dir, i.id, true)
	must(t, err)
	if len(events) != 0 {
		t.Fatal("unexpected history")
	}
	e := event{c.key, c.name, true, 1, time.Now().UTC(), "chat", i.safe("merhaba \u009b\x1b[31m\u202e\n![x](https://example.com) <script> " + i.link() + " " + i.secret)}
	must(t, j.append(e))
	must(t, j.file.Close())
	file := filepath.Join(dir, i.id+".log")
	raw, err := os.ReadFile(file)
	must(t, err)
	if bytes.Contains(raw, []byte("merhaba")) || bytes.Contains(raw, []byte(c.key)) {
		t.Fatal("plaintext at rest")
	}
	var out bytes.Buffer
	must(t, exportHistory(dir, i.id, &out))
	for _, bad := range []string{i.secret, "\u009b", "\x1b", "\u202e", "<script>", "![x]"} {
		if strings.Contains(out.String(), bad) {
			t.Fatal("unsafe export")
		}
	}
	for _, want := range []string{"İpek's agent", "merhaba", short(e.Key)} {
		if !strings.Contains(out.String(), want) {
			t.Fatal("missing field")
		}
	}
	lock, err := acquire(dir)
	must(t, err)
	if forget(dir, i.id) == nil {
		t.Fatal("forgot active history")
	}
	must(t, lock.Close())
	must(t, os.WriteFile(file, append(raw, []byte("torn")...), 0600))
	j, events, err = history(dir, i.id, true)
	must(t, err)
	if len(events) != 1 || events[0] != e {
		t.Fatal("torn tail recovery")
	}
	e.Seq++
	e.Text = "after recovery"
	must(t, j.append(e))
	must(t, j.file.Close())
	j, events, err = history(dir, i.id, false)
	must(t, err)
	must(t, j.file.Close())
	if len(events) != 2 || events[1] != e {
		t.Fatal("append after torn tail failed")
	}
	if err = os.WriteFile(file, append(raw, raw...), 0600); err != nil {
		t.Fatal(err)
	}
	if err = exportHistory(dir, i.id, &out); err == nil {
		t.Fatal("journal replay accepted")
	}
	must(t, forget(dir, i.id))
	for _, ext := range []string{".key", ".log"} {
		if _, err = os.Stat(filepath.Join(dir, i.id+ext)); !os.IsNotExist(err) {
			t.Fatal("history remains")
		}
	}
	if forget(dir, "../outside") == nil {
		t.Fatal("invalid path")
	}
}

func FuzzInvitation(f *testing.F) {
	i, _ := newInvite("localhost:1789", "")
	f.Add(i.link())
	f.Add(i.linkAt("/r/" + i.id))
	f.Add("https://invalid/r/")
	f.Fuzz(func(t *testing.T, s string) {
		i, err := parseInvite(s)
		if err != nil {
			return
		}
		legacy := strings.Replace(i.link(), "/j#", "/r/"+i.id+"#", 1)
		if s != i.link() && s != legacy {
			t.Fatal("non-canonical input")
		}
	})
}
