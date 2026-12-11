// Package kv is GameSpy's backslash key-value text format, \key\value\...,
// used by GP, search, gstats, CD key and QR version 1 messages.
package kv

import "strings"

// Pair is one key and value in order.
type Pair struct{ Key, Value string }

// Message is a parsed message: pairs in order with lookup by key. Keys are
// matched exactly; the first occurrence wins Get.
type Message struct {
	Pairs []Pair
}

// Parse reads \k\v\k\v... A missing leading backslash is tolerated and a
// trailing key without a value has an empty value.
func Parse(s string) Message {
	s = strings.TrimPrefix(s, `\`)
	var m Message
	if s == "" {
		return m
	}
	parts := strings.Split(s, `\`)
	for i := 0; i < len(parts); i += 2 {
		p := Pair{Key: parts[i]}
		if i+1 < len(parts) {
			p.Value = parts[i+1]
		}
		m.Pairs = append(m.Pairs, p)
	}
	return m
}

// Command is the first key, which names the message (\login\ -> "login").
func (m Message) Command() string {
	if len(m.Pairs) == 0 {
		return ""
	}
	return m.Pairs[0].Key
}

// Get returns the first value for key.
func (m Message) Get(key string) (string, bool) {
	for _, p := range m.Pairs {
		if p.Key == key {
			return p.Value, true
		}
	}
	return "", false
}

// Value returns the first value for key, or "".
func (m Message) Value(key string) string {
	v, _ := m.Get(key)
	return v
}

// Has reports whether key is present.
func (m Message) Has(key string) bool {
	_, ok := m.Get(key)
	return ok
}

// Builder writes \k\v pairs.
type Builder struct{ b strings.Builder }

// Add appends \key\value. Backslashes in value are dropped, as GameSpy
// clients cannot escape them.
func (b *Builder) Add(key, value string) *Builder {
	b.b.WriteByte('\\')
	b.b.WriteString(key)
	b.b.WriteByte('\\')
	b.b.WriteString(strings.ReplaceAll(value, `\`, ""))
	return b
}

// Raw appends s unchanged.
func (b *Builder) Raw(s string) *Builder {
	b.b.WriteString(s)
	return b
}

// String is the message so far.
func (b *Builder) String() string { return b.b.String() }

// Bytes is the message so far.
func (b *Builder) Bytes() []byte { return []byte(b.b.String()) }
