// Package soapxml reads SOAP requests the way OpenSpy's Python services did
// (xml.etree.ElementTree) and writes responses byte-for-byte as ET.tostring.
package soapxml

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"sort"
	"strconv"
	"strings"
)

// Namespaces the responses use.
const (
	NSEnvelope = "http://schemas.xmlsoap.org/soap/envelope/"
	NSEncoding = "http://schemas.xmlsoap.org/soap/encoding/"
	NSXSI      = "http://www.w3.org/2001/XMLSchema-instance"
	NSXSD      = "http://www.w3.org/2001/XMLSchema"
)

// registered mirrors the services' ET.register_namespace calls.
var registered = map[string]string{NSEnvelope: "SOAP-ENV", NSEncoding: "SOAP-ENC", NSXSI: "xsi", NSXSD: "xsd"}

// Element is a parsed element. Text is the character data before the first
// child; HasText is false where ElementTree's text would be None.
type Element struct {
	Space, Local string
	Text         string
	HasText      bool
	Children     []*Element
}

// ErrMissing reports a required element or value that is absent.
var ErrMissing = errors.New("soapxml: missing element")

// Parse parses a document and returns its root element.
func Parse(data []byte) (*Element, error) {
	d := xml.NewDecoder(bytes.NewReader(data))
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	var stack []*Element
	var root *Element
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			e := &Element{Space: t.Name.Space, Local: t.Name.Local}
			if len(stack) > 0 {
				parent := stack[len(stack)-1]
				parent.Children = append(parent.Children, e)
			} else if root == nil {
				root = e
			} else {
				return nil, errors.New("soapxml: multiple roots")
			}
			stack = append(stack, e)
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		case xml.CharData:
			if len(stack) > 0 {
				e := stack[len(stack)-1]
				if len(e.Children) == 0 {
					e.Text += string(t)
					e.HasText = e.Text != ""
				}
			}
		}
	}
	if root == nil {
		return nil, errors.New("soapxml: empty document")
	}
	return root, nil
}

// Child returns the first direct child named space/local (ET find).
func (e *Element) Child(space, local string) *Element {
	if e == nil {
		return nil
	}
	for _, c := range e.Children {
		if c.Space == space && c.Local == local {
			return c
		}
	}
	return nil
}

// All returns the direct children named space/local (ET findall).
func (e *Element) All(space, local string) []*Element {
	if e == nil {
		return nil
	}
	var out []*Element
	for _, c := range e.Children {
		if c.Space == space && c.Local == local {
			out = append(out, c)
		}
	}
	return out
}

// Find returns the first descendant named space/local in document order
// (ET find('.//name')).
func (e *Element) Find(space, local string) *Element {
	if e == nil {
		return nil
	}
	for _, c := range e.Children {
		if c.Space == space && c.Local == local {
			return c
		}
		if f := c.Find(space, local); f != nil {
			return f
		}
	}
	return nil
}

// ChildText returns a child's text; ok is false when the child is absent.
func (e *Element) ChildText(space, local string) (text string, present bool) {
	c := e.Child(space, local)
	if c == nil {
		return "", false
	}
	return c.Text, true
}

// Int parses text as Python's int() does for decimal input.
func Int(text string) (int64, error) {
	s := strings.TrimSpace(text)
	s = strings.TrimPrefix(s, "+")
	if s == "" {
		return 0, ErrMissing
	}
	return strconv.ParseInt(strings.ReplaceAll(s, "_", ""), 10, 64)
}

// ChildInt parses a required child's text as an integer.
func (e *Element) ChildInt(space, local string) (int64, error) {
	c := e.Child(space, local)
	if c == nil || !c.HasText {
		return 0, ErrMissing
	}
	return Int(c.Text)
}

// Node is a response element.
type Node struct {
	Space, Local string
	Text         *string
	Children     []*Node
}

// NewEnvelope returns a SOAP-ENV:Envelope and its Body.
func NewEnvelope() (env, body *Node) {
	env = &Node{Space: NSEnvelope, Local: "Envelope"}
	body = env.Add(NSEnvelope, "Body")
	return env, body
}

// Add appends a child element.
func (n *Node) Add(space, local string) *Node {
	c := &Node{Space: space, Local: local}
	n.Children = append(n.Children, c)
	return c
}

// AddText appends a child element with text.
func (n *Node) AddText(space, local, text string) *Node {
	c := n.Add(space, local)
	c.SetText(text)
	return c
}

// SetText sets the element's text.
func (n *Node) SetText(text string) { n.Text = &text }

// Marshal serializes like Python 3's ET.tostring(root, encoding='utf8'):
// root xmlns sorted by prefix, others as ns<N>, empty elements as "<x />".
func Marshal(root *Node) []byte {
	prefixes := map[string]string{}
	var walk func(n *Node)
	walk = func(n *Node) {
		if _, ok := prefixes[n.Space]; !ok && n.Space != "" {
			p, ok := registered[n.Space]
			if !ok {
				p = "ns" + strconv.Itoa(len(prefixes))
			}
			prefixes[n.Space] = p
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(root)
	type decl struct{ prefix, uri string }
	var decls []decl
	for uri, p := range prefixes {
		decls = append(decls, decl{p, uri})
	}
	sort.Slice(decls, func(i, j int) bool { return decls[i].prefix < decls[j].prefix })

	var b bytes.Buffer
	b.WriteString("<?xml version='1.0' encoding='utf8'?>\n")
	var write func(n *Node, top bool)
	write = func(n *Node, top bool) {
		tag := n.Local
		if n.Space != "" {
			tag = prefixes[n.Space] + ":" + n.Local
		}
		b.WriteString("<" + tag)
		if top {
			for _, d := range decls {
				b.WriteString(" xmlns:" + d.prefix + "=\"" + escapeAttr(d.uri) + "\"")
			}
		}
		if (n.Text == nil || *n.Text == "") && len(n.Children) == 0 {
			b.WriteString(" />")
			return
		}
		b.WriteString(">")
		if n.Text != nil {
			b.WriteString(EscapeText(*n.Text))
		}
		for _, c := range n.Children {
			write(c, false)
		}
		b.WriteString("</" + tag + ">")
	}
	write(root, true)
	return b.Bytes()
}

// EscapeText escapes character data as ElementTree does (&, <, >).
func EscapeText(s string) string {
	if !strings.ContainsAny(s, "&<>") {
		return s
	}
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

func escapeAttr(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\"", "&quot;", "\n", "&#10;").Replace(s)
}

// PS3Fix rewrites "<s1" to "<ns1" like the Python services before parsing.
func PS3Fix(body []byte) []byte {
	s := strings.ReplaceAll(string(body), "<s1", "<ns1")
	return []byte(strings.ReplaceAll(s, "</s1", "</ns1"))
}
