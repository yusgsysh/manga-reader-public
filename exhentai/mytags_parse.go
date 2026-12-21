package exhentai

import (
	"errors"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/net/html"

	"github.com/yusgsysh/manga-reader-public/exhentai/htmlscan"
)

// ErrMissingCredentials reports that a My Tags page did not contain the
// account api credentials the page's own scripts use.
var ErrMissingCredentials = errors.New("mytags page missing apiuid/apikey")

var (
	apiuidScriptRe  = regexp.MustCompile(`var apiuid = (\d+);`)
	apikeyScriptRe  = regexp.MustCompile(`var apikey = "([a-fA-F0-9]+)";`)
	tagsetPathQuery = "?tagset="
)

// ParseMyTags extracts apiuid/apikey, the active tagset, and every usertag
// row from a My Tags document in one streaming pass.
func ParseMyTags(data []byte) (*MyTagsSnapshot, error) {
	var (
		scriptText  strings.Builder
		row         *userTagRow
		rowDepth    int
		rows        []*userTagRow
		byID        = map[int64]*userTagRow{}
		tagsetSet   bool
		tagsetID    int
		tagsetColor string
		colorSet    bool
		selectDepth int
	)

	s := htmlscan.New(data)
	for s.Next() {
		tok := s.Token()
		switch tok.Type {
		case html.StartTagToken, html.SelfClosingTagToken:
			id := tok.ID()
			if row != nil && tok.ClassHas("gt") && !row.fallbackSet {
				row.fallbackSet = true
				row.fallbackTitle = strings.TrimSpace(tok.AttrOr("title", ""))
			}
			switch tok.Tag {
			case "select":
				if strings.HasPrefix(tok.AttrOr("onchange", ""), "change_tagset") {
					selectDepth = s.Depth()
				}
			case "option":
				if !tagsetSet && selectDepth != 0 && tok.HasAttr("selected") {
					if v, err := strconv.Atoi(tok.AttrOr("value", "1")); err == nil && v > 0 {
						tagsetSet = true
						tagsetID = v
					}
				}
			case "input":
				if !colorSet && tok.AttrOr("name", "") == "tagset_color" {
					colorSet = true
					tagsetColor = strings.TrimSpace(tok.AttrOr("value", ""))
				}
			}

			if idNum, ok := parseIDNum(id, "usertag_"); ok && idNum > 0 {
				r := &userTagRow{id: idNum}
				rows = append(rows, r)
				byID[idNum] = r
				row = r
				rowDepth = s.Depth()
			} else if idNum, ok := parseIDNum(id, "tagpreview_"); ok {
				if r := byID[idNum]; r != nil && !r.previewFound {
					r.previewFound = true
					r.previewTitle = strings.TrimSpace(tok.AttrOr("title", ""))
				}
			} else if idNum, ok := parseIDNum(id, "tagwatch_"); ok {
				if r := byID[idNum]; r != nil {
					r.watch = r.watch || tok.HasAttr("checked")
				}
			} else if idNum, ok := parseIDNum(id, "taghide_"); ok {
				if r := byID[idNum]; r != nil {
					r.hide = r.hide || tok.HasAttr("checked")
				}
			} else if idNum, ok := parseIDNum(id, "tagcolor_"); ok {
				if r := byID[idNum]; r != nil && !r.colorSet {
					r.colorSet = true
					r.color = strings.TrimSpace(tok.AttrOr("value", ""))
				}
			} else if idNum, ok := parseIDNum(id, "tagweight_"); ok {
				if r := byID[idNum]; r != nil && !r.weightSet {
					r.weightSet = true
					r.weight = parseTagWeight(tok.AttrOr("value", ""))
				}
			}

		case html.TextToken:
			if s.InTag("script") {
				scriptText.WriteString(tok.Text)
			}

		case html.EndTagToken:
			if tok.Tag == "select" && selectDepth != 0 && s.Depth()+1 == selectDepth {
				selectDepth = 0
			}
			if row != nil && tok.Tag == "div" && s.Depth()+1 == rowDepth {
				row = nil
				rowDepth = 0
			}
		}
	}

	script := scriptText.String()
	snapshot := &MyTagsSnapshot{}
	if m := apiuidScriptRe.FindStringSubmatch(script); m != nil {
		if uid, err := strconv.ParseInt(m[1], 10, 64); err == nil {
			snapshot.APIUID = uid
		}
	}
	if m := apikeyScriptRe.FindStringSubmatch(script); m != nil {
		snapshot.APIKey = m[1]
	}
	if snapshot.APIUID == 0 || snapshot.APIKey == "" {
		return nil, ErrMissingCredentials
	}

	snapshot.TagsetID = 1
	if tagsetSet {
		snapshot.TagsetID = tagsetID
	}
	snapshot.TagsetColor = tagsetColor

	for _, r := range rows {
		tagName := r.previewTitle
		if !r.previewFound {
			tagName = r.fallbackTitle
		}
		if tagName == "" {
			continue
		}
		snapshot.Tags = append(snapshot.Tags, UserTag{
			TagID:  r.id,
			Tag:    tagName,
			Watch:  r.watch,
			Hide:   r.hide,
			Color:  r.color,
			Weight: r.weight,
		})
	}

	return snapshot, nil
}

// userTagRow accumulates one #usertag_N row while streaming.
type userTagRow struct {
	id            int64
	previewFound  bool
	previewTitle  string
	fallbackSet   bool
	fallbackTitle string
	watch         bool
	hide          bool
	color         string
	colorSet      bool
	weight        int
	weightSet     bool
}

func parseIDNum(id, prefix string) (int64, bool) {
	if !strings.HasPrefix(id, prefix) {
		return 0, false
	}
	n, err := strconv.ParseInt(strings.TrimPrefix(id, prefix), 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

// parseTagWeight converts the My Tags weight input to an int; empty or
// malformed input means 0 (no ordering contribution on the source either).
func parseTagWeight(raw string) int {
	w, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return 0
	}
	return w
}
