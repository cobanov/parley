package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestPrivateJournalPaths(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix file modes and links")
	}
	for _, suffix := range []string{".log", ".key"} {
		for _, kind := range []string{"symlink", "hardlink", "public"} {
			t.Run(kind+suffix, func(t *testing.T) {
				dir := t.TempDir()
				i := invitation(t)
				base := filepath.Join(dir, i.id)
				j, _, err := history(dir, i.id, true)
				must(t, err)
				must(t, j.file.Close())
				original, err := historyKey(base, false)
				must(t, err)
				if suffix == ".log" {
					must(t, os.Remove(base+suffix))
				}
				target := filepath.Join(t.TempDir(), "unrelated")
				data := random(32)
				if kind == "public" {
					target = base + suffix
				}
				must(t, writePrivate(target, data))
				switch kind {
				case "hardlink":
					must(t, os.Link(target, base+suffix))
				case "symlink":
					must(t, os.Symlink(target, base+suffix))
				default:
					must(t, os.Chmod(target, 0644))
				}
				if opened, _, err := history(dir, i.id, true); err == nil {
					opened.file.Close()
					t.Error("unsafe file opened")
				}
				if forget(dir, i.id) == nil {
					t.Error("unsafe deletion")
				}
				got, err := os.ReadFile(target)
				must(t, err)
				if !bytes.Equal(got, data) {
					t.Error("unrelated file changed")
				}
				must(t, os.Remove(base+suffix))
				key, err := historyKey(base, false)
				if err != nil || !bytes.Equal(key, original) {
					t.Error("vault key lost on refusal")
				}
			})
		}
	}
}

func TestMigrationChecksLogBeforeDeletingKey(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, invitation(t).id)
	key := random(32)
	must(t, writePrivate(base+".key", key))
	must(t, writePrivate(base+".log", []byte("corrupt\n")))
	if listHistory(dir, &bytes.Buffer{}) == nil {
		t.Error("invalid legacy journal accepted")
	}
	got, err := os.ReadFile(base + ".key")
	if err != nil || !bytes.Equal(got, key) {
		t.Fatal("legacy key lost")
	}
}

func TestPartialUpgradeLeavesNoRoom(t *testing.T) {
	i := invitation(t)
	r := newRelay("")
	req := httptest.NewRequest("GET", "/r/"+i.id, nil)
	req.Header.Set("Room-Version", "2")
	req.Header.Set("Room-Access", i.access())
	req.Header.Set("Room-Create", "1")
	req.Header.Set("Room-Owner", b64.EncodeToString(random(32)))
	req.Header.Set("Upgrade", "websocket")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if len(r.rooms) != 0 || w.Code != 404 {
		t.Fatal("partial upgrade reached room admission")
	}
}

func TestPrivateAPIRequestShape(t *testing.T) {
	ep := endpoint{Token: b64.EncodeToString(random(32))}
	h := ep.handler(&session{})
	for _, path := range []string{"/read?ignored", "/%72ead", "/read", "/watch", "/send"} {
		r := httptest.NewRequest("POST", path, nil)
		r.Header.Set("Authorization", "Bearer "+ep.Token)
		switch path {
		case "/read":
			r.Header.Add("Authorization", "Bearer other")
		case "/watch":
			r.Header.Set("Origin", "https://example.org")
		case "/send":
			r.Header.Set("Origin", "")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 404 {
			t.Errorf("accepted ambiguous request %s", path)
		}
	}
}

func TestSecurityHeadersAndBootstrap(t *testing.T) {
	h := secureHTTP(downloads(http.NotFoundHandler(), t.TempDir()))
	for _, p := range []string{"/", "/missing", "/r/test"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", p, nil))
		for _, name := range []string{"Content-Security-Policy", "Strict-Transport-Security", "Referrer-Policy", "X-Content-Type-Options", "X-Frame-Options", "Cache-Control"} {
			if w.Header().Get(name) == "" {
				t.Errorf("missing %s on %s", name, p)
			}
		}
		help := w.Body.String()
		if p == "/" {
			// Only these documented commands may pipe a download into a shell.
			if !strings.Contains(help, "Quick install trusts this site") {
				t.Error("missing installer trust warning")
			}
			for _, quick := range []string{
				"\ncurl -qfsS https://prly.chat/install.sh | sh\n",
				"\nirm https://prly.chat/install.ps1 | iex\n",
			} {
				if !strings.Contains(help, quick) {
					t.Error("missing quick install command")
				}
				help = strings.Replace(help, quick, "", 1)
			}
		}
		if strings.Contains(help, " | sh") || strings.Contains(help, " | iex") {
			t.Error("unexpected remote execution command")
		}
	}
}

func TestStrictSignedEvent(t *testing.T) {
	i := invitation(t)
	c := newCodec(i, "Fethi")
	e := event{c.key, c.name, false, 1, time.Now().UTC(), "chat", "hello"}
	raw, _ := json.Marshal(e)
	for _, prefix := range []string{`{"extra":"value",`, `{"name":"other",`, `{"text":"ignored",`} {
		body := append([]byte(prefix), raw[1:]...)
		sig := ed25519.Sign(c.priv, append([]byte(domain+i.id), body...))
		if _, err := c.verify(append(sig, body...)); err == nil {
			t.Error("accepted ambiguous signed data")
		}
	}
}

func TestInvitationPrivacy(t *testing.T) {
	i := invitation(t)
	other := invitation(t)
	fragment := strings.Split(other.link(), "#")[1]
	for _, text := range []string{other.link(), other.linkAt("/r/" + other.id), "#" + fragment, fragment} {
		if strings.Contains(i.safe(text), other.secret) {
			t.Error("fragment retained")
		}
		md := markdown(i.id, []event{{Name: "Mert", Time: time.Now(), Text: text}})
		if bytes.Contains(md, []byte(escapeMarkdown(other.secret))) {
			t.Error("fragment in plaintext export")
		}
	}
	for _, host := range []string{"relay:0", "relay:65536", "relay:", "bad..name", "[invalid]", "-relay", "127.0.0.1:00080"} {
		if _, err := newInvite(host, ""); err == nil {
			t.Errorf("invalid host accepted %s", host)
		}
	}
}

func TestVersionedInstallerPins(t *testing.T) {
	for _, name := range []string{"install.sh", "install.ps1"} {
		b, err := os.ReadFile(name)
		must(t, err)
		if name == "install.sh" {
			got, err := targetVersion(b, version)
			if err != nil || got != version {
				t.Fatal("updater cannot discover the current release")
			}
		}
		if !strings.Contains(installHelp(), fmt.Sprintf("%x", sha256.Sum256(b))) || !strings.Contains(installHelp(), "/dl/"+version+"/"+name) {
			t.Fatalf("installer pin drift: %s", name)
		}
	}
}

func TestEndpointFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "active.json")
	ep := endpoint{"127.0.0.1:5001", digest(random(32)), digest(random(32))}
	valid, _ := json.Marshal(ep)
	must(t, writePrivate(path, valid))
	got, err := readEndpoint(path)
	if err != nil || got != ep {
		t.Fatal("legitimate local endpoint rejected")
	}
	for _, addr := range []string{"localhost:443", "127.0.0.1:0", "127.0.0.2:80", "[::1]:99", "203.0.113.1:443"} {
		ep.Address = addr
		data, _ := json.Marshal(ep)
		must(t, os.WriteFile(path, data, 0600))
		if _, err := readEndpoint(path); err == nil {
			t.Fatal("bad endpoint address accepted")
		}
	}
	for _, bad := range [][]byte{append(valid, bytes.Repeat([]byte(" "), 513)...), []byte("unrelated")} {
		must(t, os.WriteFile(path, bad, 0600))
		if _, err := readEndpoint(path); err == nil {
			t.Fatal("bad descriptor accepted")
		}
		if close, err := localAPI(t.Context(), dir, &session{}); err == nil {
			close()
			t.Fatal("invalid descriptor overwritten")
		}
		b, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(b, bad) {
			t.Fatal("unrelated descriptor changed")
		}
	}
}

func TestRotatedTicketRedaction(t *testing.T) {
	i, _ := server(t)
	a, _ := participantAt(t, t.TempDir(), i, "Owner", true)
	b, _ := participantAt(t, t.TempDir(), i, "Observer", false)
	current := a.hub.invitation(true)
	must(t, a.submit(t.Context(), current.secret[:15]+"\x1b"+current.secret[15:], true))
	eventually(t, func() bool { return len(snapshot(b)) == 1 })
	if snapshot(b)[0].Text != "[redacted]" {
		t.Fatal("rotated invitation reached participant")
	}
}
