package jsvalue

import (
	"strings"
)

// XMLElement is an element as the npm xml-writer package wrote it: a
// "<?xml version="1.0"?>" line, no indentation, "<x/>" when empty.
type XMLElement struct {
	Name     string
	Attrs    [][2]string
	Text     string
	Children []*XMLElement
}

// Attr appends an attribute.
func (e *XMLElement) Attr(name, value string) *XMLElement {
	e.Attrs = append(e.Attrs, [2]string{name, value})
	return e
}

// Add appends a child element.
func (e *XMLElement) Add(name string) *XMLElement {
	c := &XMLElement{Name: name}
	e.Children = append(e.Children, c)
	return c
}

// AddText appends a child element with text.
func (e *XMLElement) AddText(name, text string) *XMLElement {
	c := e.Add(name)
	c.Text = text
	return c
}

var (
	attrEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\"", "&quot;")
	textEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
)

// Document renders root after the XML declaration.
func (e *XMLElement) Document() string {
	var b strings.Builder
	b.WriteString("<?xml version=\"1.0\"?>\n")
	e.write(&b)
	return b.String()
}

func (e *XMLElement) write(b *strings.Builder) {
	b.WriteString("<" + e.Name)
	for _, a := range e.Attrs {
		b.WriteString(" " + a[0] + "=\"" + attrEscaper.Replace(a[1]) + "\"")
	}
	if e.Text == "" && len(e.Children) == 0 {
		b.WriteString("/>")
		return
	}
	b.WriteString(">" + textEscaper.Replace(e.Text))
	for _, c := range e.Children {
		c.write(b)
	}
	b.WriteString("</" + e.Name + ">")
}
