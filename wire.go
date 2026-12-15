package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const maxText = 4096
const maxFrame = 32 << 10
const domain = "room/v1/"

var b64 = base64.RawURLEncoding.Strict()
var badInvite = errors.New("invalid invitation")
var badFrame = errors.New("invalid frame")
var validHost = regexp.MustCompile(`^[A-Za-z0-9.:\[\]-]+$`).MatchString
var validID = regexp.MustCompile(`^[a-f0-9]{32}$`).MatchString
var validName = regexp.MustCompile(`^[\pL\pN][\pL\pN._-]{0,15}$`).MatchString
var linkPattern = regexp.MustCompile(`(?i)/r/[a-f0-9]{32}#[a-z0-9_-]{43}(\.[a-z0-9_-]{43})?`)

func random(n int) []byte { b := make([]byte, n); rand.Read(b); return b }

type invite struct{ host, id, secret, pin string }

func (i invite) link() string {
	s := "https://" + i.host + "/r/" + i.id + "#" + i.secret
	if i.pin != "" {
		s += "." + i.pin
	}
	return s
}

func parseInvite(s string) (invite, error) {
	if len(s) > 512 {
		return invite{}, badInvite
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" || !strings.HasPrefix(u.Path, "/r/") {
		return invite{}, badInvite
	}
	key, pin, _ := strings.Cut(u.Fragment, ".")
	i := invite{u.Host, u.Path[3:], key, pin}
	if !validHost(i.host) || !validID(i.id) || !validKey(key) || i.id != roomID(key) || (pin != "" && !validKey(pin)) || i.link() != s {
		return invite{}, badInvite
	}
	return i, nil
}

func validKey(s string) bool {
	b, e := b64.DecodeString(s)
	return len(s) == 43 && e == nil && len(b) == 32
}

func (i invite) derive(label string) []byte {
	raw, _ := b64.DecodeString(i.secret)
	key, err := hkdf.Key(sha256.New, raw, []byte(i.id), domain+label, 32)
	if err != nil {
		panic(err)
	}
	return key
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

func (i invite) safe(s string) string {
	return strings.ReplaceAll(linkPattern.ReplaceAllString(clean(s), "/r/[redacted]"), i.secret, "[redacted]")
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
	box       cipher.AEAD
	priv      ed25519.PrivateKey
	key, name string
	seq       uint64
}

func newCodec(i invite, name string) *codec {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		panic(err)
	}
	return &codec{i, aead(i.derive("content")), priv, b64.EncodeToString(pub), name, 0}
}

func (c *codec) seal(kind, text string, agent bool) ([]byte, uint64, error) {
	c.seq++
	e := event{c.key, c.name, agent, c.seq, time.Now().UTC(), kind, c.inv.safe(text)}
	if !e.valid() {
		return nil, 0, errors.New("expected 1–4096 bytes of text")
	}
	raw, _ := json.Marshal(e)
	aad := []byte(domain + c.inv.id)
	sig := ed25519.Sign(c.priv, append(aad, raw...))
	return c.box.Seal(nil, nil, append(sig, raw...), aad), e.Seq, nil
}

func (c *codec) open(data []byte) (event, error) {
	aad := []byte(domain + c.inv.id)
	b, err := c.box.Open(nil, nil, data, aad)
	const n = ed25519.SignatureSize
	if err != nil || len(b) <= n {
		return event{}, badFrame
	}
	var e event
	if json.Unmarshal(b[n:], &e) != nil || !e.valid() {
		return event{}, badFrame
	}
	pub, _ := b64.DecodeString(e.Key)
	if !ed25519.Verify(pub, append(aad, b[n:]...), b[:n]) {
		return event{}, badFrame
	}
	e.Text = c.inv.safe(e.Text)
	return e, nil
}

// Bind the history namespace to the capability. A different secret cannot
// select an existing room's local log by copying its public path.
func roomID(secret string) string {
	d := sha256.Sum256([]byte(domain + "id/" + secret))
	return hex.EncodeToString(d[:16])
}

func newInvite(host, pin string) (invite, error) {
	secret := b64.EncodeToString(random(32))
	i := invite{host, roomID(secret), secret, pin}
	return parseInvite(i.link())
}
