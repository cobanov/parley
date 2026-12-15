package main

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const maxText = 4096
const maxFrame = 32 << 10
const domain = "room/v2/"

var b64 = base64.RawURLEncoding.Strict()
var badInvite = errors.New("invalid invitation")
var badFrame = errors.New("invalid frame")
var hostLabel = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`).MatchString
var validID = regexp.MustCompile(`^[a-f0-9]{32}$`).MatchString
var validName = regexp.MustCompile(`^[\pL\pN][\pL\pN._-]{0,15}$`).MatchString
var linkPattern = regexp.MustCompile(`(?i)(?:/r/[a-f0-9]{32}#(?:v2\.)?|#?v2\.)[a-z0-9_-]{43}(\.[a-z0-9_-]{43}){0,2}`)

func random(n int) []byte { b := make([]byte, n); rand.Read(b); return b }

// owner exists only in the creating process. The fragment carries a
// single-use ticket and a pin, never a key for recorded traffic.
type invite struct {
	host, id, secret, pin, identity string
	owner                           *tls.Certificate
}

func (i invite) link() string {
	s := "https://" + i.host + "/r/" + i.id + "#v2." + i.secret + "." + i.identity
	if i.pin != "" {
		s += "." + i.pin
	}
	return s
}

func validHost(u *url.URL) bool {
	name, port := u.Hostname(), u.Port()
	if name == "" || len(name) > 253 || strings.HasSuffix(u.Host, ":") {
		return false
	}
	if port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 || port[0] == '0' {
			return false
		}
	}
	if ip, err := netip.ParseAddr(name); err == nil {
		return ip.Zone() == "" && ip.Is6() == strings.HasPrefix(u.Host, "[")
	}
	if strings.ContainsAny(u.Host, "[]") {
		return false
	}
	for _, label := range strings.Split(strings.TrimSuffix(name, "."), ".") {
		if !hostLabel(label) {
			return false
		}
	}
	return true
}

func parseInvite(s string) (invite, error) {
	if len(s) > 512 {
		return invite{}, badInvite
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" || !strings.HasPrefix(u.Path, "/r/") {
		return invite{}, badInvite
	}
	f := strings.Split(u.Fragment, ".")
	if (len(f) != 3 && len(f) != 4) || f[0] != "v2" {
		return invite{}, badInvite
	}
	i := invite{host: u.Host, id: u.Path[3:], secret: f[1], identity: f[2]}
	if len(f) == 4 {
		i.pin = f[3]
	}
	if !validHost(u) || !validID(i.id) || !validKey(i.secret) || !validKey(i.identity) || i.id != roomID(i.identity) || (i.pin != "" && !validKey(i.pin)) || i.link() != s {
		return invite{}, badInvite
	}
	return i, nil
}

func validKey(s string) bool {
	b, e := b64.DecodeString(s)
	return len(s) == 43 && e == nil && len(b) == 32
}

func (i invite) access() string { return digest([]byte(domain + "admit/" + i.identity)) }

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

func clean(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n', r == '\u200d', r == '\u200c':
			return r
		case r == '\t':
			return ' '
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029':
			return -1
		}
		return r
	}, s)
}

func redactLinks(s string) string { return linkPattern.ReplaceAllString(s, "[redacted]") }

func (i invite) safe(s string) string {
	s = redactLinks(clean(s))
	if i.secret == "" {
		return s
	}
	return strings.ReplaceAll(s, i.secret, "[redacted]")
}

type event struct {
	Key   string    `json:"public_key"`
	Name  string    `json:"name"`
	Agent bool      `json:"agent"`
	Seq   uint64    `json:"seq"`
	Time  time.Time `json:"time"`
	Kind  string    `json:"kind"`
	Text  string    `json:"text,omitempty"`
}

func (e event) label() string {
	if e.Agent {
		return e.Name + "'s agent"
	}
	return e.Name
}

func (e event) valid() bool {
	if !validKey(e.Key) || !validName(e.Name) || e.Seq == 0 || e.Time.IsZero() || !utf8.ValidString(e.Text) || len(e.Text) > maxText || clean(e.Text) != e.Text {
		return false
	}
	switch e.Kind {
	case "chat":
		return strings.TrimSpace(e.Text) != ""
	case "hello", "here", "bye":
		return e.Text == "" && !e.Agent
	}
	return false
}

type codec struct {
	inv       invite
	cert      tls.Certificate
	priv      ed25519.PrivateKey
	key, name string
	seq       uint64
}

func newCodec(i invite, name string) *codec {
	cert, _, err := ephemeral()
	if err != nil {
		panic(err)
	}
	priv := cert.PrivateKey.(ed25519.PrivateKey)
	return &codec{i, cert, priv, b64.EncodeToString(priv.Public().(ed25519.PublicKey)), name, 0}
}

func (c *codec) sign(kind, text string, agent bool) ([]byte, uint64, error) {
	c.seq++
	e := event{c.key, c.name, agent, c.seq, time.Now().UTC(), kind, c.inv.safe(text)}
	if !e.valid() {
		return nil, 0, errors.New("expected 1–4096 bytes of text")
	}
	raw, _ := json.Marshal(e)
	aad := []byte(domain + c.inv.id)
	sig := ed25519.Sign(c.priv, append(aad, raw...))
	return append(sig, raw...), e.Seq, nil
}

func (c *codec) verify(b []byte) (event, error) {
	aad := []byte(domain + c.inv.id)

	const n = ed25519.SignatureSize
	if len(b) <= n || len(b) > maxFrame {
		return event{}, badFrame
	}
	var e event
	if json.Unmarshal(b[n:], &e) != nil || !e.valid() {
		return event{}, badFrame
	}
	// The v2 encoder emits a single Go JSON representation. Reject duplicate
	// keys, ignored extension fields and alternate encodings before fan-out.
	canonical, err := json.Marshal(e)
	if err != nil || !bytes.Equal(canonical, b[n:]) {
		return event{}, badFrame
	}
	pub, _ := b64.DecodeString(e.Key)
	if !ed25519.Verify(pub, append(aad, b[n:]...), b[:n]) {
		return event{}, badFrame
	}
	e.Text = c.inv.safe(e.Text)
	return e, nil
}

// Only the same pinned creator may select a previous journal.
func roomID(identity string) string {
	d := sha256.Sum256([]byte(domain + "id/" + identity))
	return hex.EncodeToString(d[:16])
}

func newInvite(host, pin string) (invite, error) {
	cert, identity, err := ephemeral()
	if err != nil {
		return invite{}, err
	}
	i := invite{host: host, id: roomID(identity), secret: b64.EncodeToString(random(32)), pin: pin, identity: identity, owner: &cert}
	if _, err = parseInvite(i.link()); err != nil {
		return invite{}, err
	}
	return i, nil
}
