package main

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// A readable prefix keeps the signed v2 frame and encrypted journal compatible
// with older clients. Only agent messages use it. An empty label escapes a
// literal prefix so a message can round-trip without changing its content.
const agentPrefix = "[agent:"

func agentLabel(name, text string) (string, error) {
	if name != "" || strings.HasPrefix(text, agentPrefix) {
		text = agentPrefix + name + "] " + text
	}
	if len(text) > maxText {
		return "", errors.New("message including agent label exceeds 4096 bytes")
	}
	return text, nil
}

// Only derive presentation fields after verification. Never change the human
// name or the signing key, including when multiple agents share one session.
type message struct {
	event
	AgentName string `json:"agent_name,omitempty"`
}

func (e event) message() message {
	if rest, ok := strings.CutPrefix(e.Text, agentPrefix); ok && e.Agent {
		name, body, found := strings.Cut(rest, "] ")
		if found && (validName(name) || name == "" && strings.HasPrefix(body, agentPrefix)) && strings.TrimSpace(body) != "" {
			e.Text = body
			return message{e, name}
		}
	}
	return message{event: e}
}

// Tags are local display hints. Keep signed names and public keys unchanged.
type nameTags map[string]*nameGroup

type nameGroup struct {
	byKey map[string]string
	dirty bool
}

func (tags nameTags) add(name, key string) bool {
	folded := strings.ToLower(name)
	g := tags[folded]
	if g == nil {
		tags[folded] = &nameGroup{byKey: map[string]string{key: ""}}
	} else if _, seen := g.byKey[key]; !seen {
		g.byKey[key] = ""
		g.dirty = true
		return true
	}
	return false
}

// Resolve a whole group once, even when loading a long history. Key order
// breaks ties deterministically if two keys hash to the same four digits.
func (g *nameGroup) assign() {
	used := make(map[int]bool, len(g.byKey))
	for _, key := range slices.Sorted(maps.Keys(g.byKey)) {
		sum := sha256.Sum256([]byte(key))
		id := int(binary.BigEndian.Uint32(sum[:4]) % 10000)
		for used[id] {
			id = (id + 1) % max(10000, len(g.byKey))
		}
		used[id] = true
		g.byKey[key] = fmt.Sprintf("#%04d", id)
	}
	g.dirty = false
}

func (tags nameTags) suffix(name, key string, agent bool) string {
	var tail string
	if g := tags[strings.ToLower(name)]; g != nil {
		if g.dirty {
			g.assign()
		}
		tail = g.byKey[key]
	}
	if agent {
		tail += "'s agent"
	}
	return tail
}
