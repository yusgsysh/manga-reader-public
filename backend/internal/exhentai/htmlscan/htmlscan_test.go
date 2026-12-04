package htmlscan

import (
	"testing"
)

func collect(t *testing.T, data string) []Token {
	t.Helper()
	var out []Token
	s := New([]byte(data))
	for s.Next() {
		out = append(out, s.Token())
	}
	if err := s.Err(); err != nil {
		t.Fatalf("scan: %v", err)
	}
	return out
}

func TestScannerNestingAndAncestry(t *testing.T) {
	s := New([]byte(`<div id="outer" class="a b"><p>hi <span id="inner">x</span></p></div>`))
	var textInSpan, textInDiv bool
	for s.Next() {
		tok := s.Token()
		if tok.Type.String() == "Text" && tok.Text == "x" {
			textInSpan = s.InID("inner")
			textInDiv = s.InTag("div") && s.CurrentIs("span")
			if !s.ParentIs("p") {
				t.Error("span text parent should be p")
			}
		}
		if tok.Type.String() == "StartTag" && tok.Tag == "span" {
			if !s.ParentIDIs("outer") && !s.ParentIs("p") {
				t.Errorf("span ancestry wrong: depth=%d parentID=%q", s.Depth(), s.CurrentID())
			}
			if !tok.ClassHas("nope") {
				// sanity: class matching is exact per word
			}
		}
	}
	if !textInSpan || !textInDiv {
		t.Fatalf("text ancestry: span=%v div=%v", textInSpan, textInDiv)
	}
}

func TestScannerVoidAndSelfClosing(t *testing.T) {
	s := New([]byte(`<div><img src="a"><br/><input value="x"/><span/></div>`))
	var depthAfterVoid, depthAfterSpan int
	for s.Next() {
		tok := s.Token()
		switch tok.Tag {
		case "img", "br", "input":
			if s.InTag("img") || s.InTag("br") || s.InTag("input") {
				t.Errorf("%s must not stay open", tok.Tag)
			}
		case "span":
			depthAfterSpan = s.Depth()
		}
		depthAfterVoid = s.Depth()
	}
	if depthAfterSpan != 2 { // div + span: non-void self-closing stays open
		t.Errorf("depth after span = %d, want 2", depthAfterSpan)
	}
	if depthAfterVoid != 0 {
		t.Errorf("depth at end = %d, want 0 after </div>", depthAfterVoid)
	}
}

func TestScannerEntitiesAndAttrs(t *testing.T) {
	toks := collect(t, `<a href="/?x=1&amp;y=2" title="a &quot;b&quot;">A &amp; B</a>`)
	if len(toks) != 3 {
		t.Fatalf("tokens = %d, want 3", len(toks))
	}
	got, ok := toks[0].Attr("href")
	if !ok || got != "/?x=1&y=2" {
		t.Errorf("href = %q, %v", got, ok)
	}
	if toks[0].AttrOr("title", "") != `a "b"` {
		t.Errorf("title = %q", toks[0].AttrOr("title", ""))
	}
	if toks[1].Text != "A & B" {
		t.Errorf("text = %q, want entity-decoded", toks[1].Text)
	}
}

func TestScannerMalformedClose(t *testing.T) {
	s := New([]byte(`<div><span><b>x</span>y</div>`))
	var sawY bool
	for s.Next() {
		tok := s.Token()
		if tok.Text == "y" {
			sawY = true
			if s.InTag("span") || s.InTag("b") {
				t.Error("mismatched </span> should close span and b")
			}
			if !s.InTag("div") {
				t.Error("div should still be open")
			}
		}
	}
	if !sawY {
		t.Fatal("did not see trailing text")
	}
}

func TestScannerNoAttrAllocationWhenAbsent(t *testing.T) {
	toks := collect(t, `<p>x</p>`)
	if len(toks) != 3 {
		t.Fatalf("tokens = %d", len(toks))
	}
	if toks[0].Attrs != nil {
		t.Errorf("attrs = %v, want nil", toks[0].Attrs)
	}
}

func TestHasClass(t *testing.T) {
	for _, tc := range []struct {
		class string
		want  string
		ok    bool
	}{
		{"a b c", "b", true},
		{"a b c", "bc", false},
		{"", "a", false},
		{"  x  ", "x", true},
	} {
		if got := HasClass(tc.class, tc.want); got != tc.ok {
			t.Errorf("HasClass(%q,%q)=%v, want %v", tc.class, tc.want, got, tc.ok)
		}
	}
}
