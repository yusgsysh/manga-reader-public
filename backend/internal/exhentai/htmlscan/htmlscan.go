// Package htmlscan provides a small streaming HTML token scanner on top of
// golang.org/x/net/html.Tokenizer. It keeps an open-element stack so parsers
// can ask ancestry questions (InTag/InID/ParentIs) without building a DOM.
package htmlscan

import (
	"bytes"
	"io"
	"strings"

	"golang.org/x/net/html"
)

// voidElements are HTML elements that never have an end tag.
var voidElements = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true,
	"hr": true, "img": true, "input": true, "link": true, "meta": true,
	"param": true, "source": true, "track": true, "wbr": true,
}

// Attr is one decoded attribute.
type Attr struct {
	Key   string
	Value string
}

// Token is one token emitted by Scanner.Next. For start and self-closing tags
// Tag and Attrs are set; for text tokens Text is set; for end tags Tag is set.
type Token struct {
	Type        html.TokenType
	Tag         string
	Text        string
	Attrs       []Attr
	SelfClosing bool
}

// Attr returns the value of key and whether it was present.
func (t Token) Attr(key string) (string, bool) {
	for _, a := range t.Attrs {
		if a.Key == key {
			return a.Value, true
		}
	}
	return "", false
}

// AttrOr returns the value of key, or def when absent.
func (t Token) AttrOr(key, def string) string {
	if v, ok := t.Attr(key); ok {
		return v
	}
	return def
}

// HasAttr reports whether key is present.
func (t Token) HasAttr(key string) bool {
	_, ok := t.Attr(key)
	return ok
}

// ID returns the element's id attribute.
func (t Token) ID() string {
	v, _ := t.Attr("id")
	return v
}

// Class returns the element's class attribute.
func (t Token) Class() string {
	v, _ := t.Attr("class")
	return v
}

// ClassHas reports whether the class attribute contains want as a whole word.
func (t Token) ClassHas(want string) bool { return HasClass(t.Class(), want) }

// HasClass reports whether the space-separated class list contains want.
func HasClass(class, want string) bool {
	for _, f := range strings.Fields(class) {
		if f == want {
			return true
		}
	}
	return false
}

type frame struct {
	tag   string
	id    string
	class string
}

// Scanner walks an HTML document once, maintaining the open-element stack.
type Scanner struct {
	z     *html.Tokenizer
	stack []frame
	tok   Token
	err   error
}

// New returns a scanner over data.
func New(data []byte) *Scanner {
	return &Scanner{z: html.NewTokenizer(bytes.NewReader(data))}
}

// NewReader returns a scanner over r.
func NewReader(r io.Reader) *Scanner {
	return &Scanner{z: html.NewTokenizer(r)}
}

// Err returns the tokenizer error that ended iteration, or nil at EOF.
func (s *Scanner) Err() error {
	if s.err == io.EOF {
		return nil
	}
	return s.err
}

// Token returns the token most recently returned by Next.
func (s *Scanner) Token() Token { return s.tok }

// Next advances to the next start, end, self-closing or text token and reports
// whether one was available. Comments and doctypes are skipped.
//
// A start tag is pushed before Next returns, so for a start token the element
// itself is the innermost stack frame and ParentIs refers to its parent. A
// non-void element written as self-closing is also pushed: HTML parsers ignore
// the slash on non-void HTML elements, and doing the same keeps ancestry equal
// to the tree a DOM parser would build.
func (s *Scanner) Next() bool {
	for {
		tt := s.z.Next()
		switch tt {
		case html.ErrorToken:
			s.err = s.z.Err()
			return false
		case html.TextToken:
			s.tok = Token{Type: tt, Text: string(s.z.Text())}
			return true
		case html.StartTagToken, html.SelfClosingTagToken:
			name, hasAttr := s.z.TagName()
			tag := string(name)
			var attrs []Attr
			id, class := "", ""
			for hasAttr {
				var k, v []byte
				k, v, hasAttr = s.z.TagAttr()
				key, val := string(k), string(v)
				if attrs == nil {
					attrs = make([]Attr, 0, 4)
				}
				attrs = append(attrs, Attr{Key: key, Value: val})
				switch key {
				case "id":
					id = val
				case "class":
					class = val
				}
			}
			s.tok = Token{
				Type:        tt,
				Tag:         tag,
				Attrs:       attrs,
				SelfClosing: tt == html.SelfClosingTagToken,
			}
			if !voidElements[tag] {
				s.stack = append(s.stack, frame{tag: tag, id: id, class: class})
			}
			return true
		case html.EndTagToken:
			name, _ := s.z.TagName()
			tag := string(name)
			s.pop(tag)
			s.tok = Token{Type: tt, Tag: tag}
			return true
		}
	}
}

// pop removes tag and everything nested inside it, mirroring how a lenient
// parser recovers from mismatched end tags.
func (s *Scanner) pop(tag string) {
	for i := len(s.stack) - 1; i >= 0; i-- {
		if s.stack[i].tag == tag {
			s.stack = s.stack[:i]
			return
		}
	}
}

// InTag reports whether an element with the given tag is open.
func (s *Scanner) InTag(tag string) bool {
	for i := len(s.stack) - 1; i >= 0; i-- {
		if s.stack[i].tag == tag {
			return true
		}
	}
	return false
}

// InID reports whether an element with the given id is open.
func (s *Scanner) InID(id string) bool {
	for i := len(s.stack) - 1; i >= 0; i-- {
		if s.stack[i].id == id {
			return true
		}
	}
	return false
}

// InClass reports whether an open element has the given class.
func (s *Scanner) InClass(class string) bool {
	for i := len(s.stack) - 1; i >= 0; i-- {
		if HasClass(s.stack[i].class, class) {
			return true
		}
	}
	return false
}

// ParentIs reports whether the direct parent of the current element has tag.
func (s *Scanner) ParentIs(tag string) bool {
	i := len(s.stack) - 2
	return i >= 0 && s.stack[i].tag == tag
}

// ParentIDIs reports whether the direct parent of the current element has id.
func (s *Scanner) ParentIDIs(id string) bool {
	i := len(s.stack) - 2
	return i >= 0 && s.stack[i].id == id
}

// ParentClassHas reports whether the direct parent has the given class.
func (s *Scanner) ParentClassHas(class string) bool {
	i := len(s.stack) - 2
	return i >= 0 && HasClass(s.stack[i].class, class)
}

// Depth returns the number of open elements.
func (s *Scanner) Depth() int { return len(s.stack) }

// CurrentIs reports whether the innermost open element has tag.
func (s *Scanner) CurrentIs(tag string) bool {
	return len(s.stack) > 0 && s.stack[len(s.stack)-1].tag == tag
}

// CurrentID returns the innermost open element's id.
func (s *Scanner) CurrentID() string {
	if len(s.stack) == 0 {
		return ""
	}
	return s.stack[len(s.stack)-1].id
}
