package exhentai

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	json "encoding/json/v2"

	"golang.org/x/net/html"

	"manga-reader/internal/exhentai/htmlscan"
	"manga-reader/internal/metrics"
)

// setUserTagAPIURL is the s.exhentai.org JSON endpoint used by the source
// My Tags page (ehg_mytags.c.js) to flip watch/hide/colour/weight on an
// existing tag row.
const setUserTagAPIURL = "https://s.exhentai.org/api.php"

// mutationSpacing is a small pause between consecutive My Tags mutations so a
// full mirror does not burst the upstream the way a scripted click-spammer
// would; the source JS saves serially per user click, this approximates it.
const mutationSpacing = 150 * time.Millisecond

var (
	apiuidScriptRe  = regexp.MustCompile(`var apiuid = (\d+);`)
	apikeyScriptRe  = regexp.MustCompile(`var apikey = "([a-fA-F0-9]+)";`)
	tagsetPathQuery = "?tagset="
)

// UserTag is one tag row on the source My Tags page. Tag is the full
// "namespace:name" form from the preview title attribute.
type UserTag struct {
	TagID  int64
	Tag    string
	Watch  bool
	Hide   bool
	Color  string // "" means the default colour for the tag's state
	Weight int
}

// MyTagsSnapshot is a parsed /mytags page: the account credentials, the
// active tagset, and every row currently configured on the source.
type MyTagsSnapshot struct {
	APIUID      int64
	APIKey      string
	TagsetID    int
	TagsetColor string
	Tags        []UserTag
}

// myTagsURL builds the /mytags URL for a tagset. The source keeps the active
// tagset in the query string; tagset 1 is the unqualified default page.
func myTagsURL(tagsetID int) string {
	if tagsetID > 1 {
		return ExhentaiURL + "/mytags" + tagsetPathQuery + strconv.Itoa(tagsetID)
	}
	return ExhentaiURL + "/mytags"
}

// FetchMyTags GETs the My Tags page (bypassing the dedup window so a sync
// always sees the current source state) and parses credentials + rows.
func FetchMyTags(ctx context.Context, client *http.Client) (*MyTagsSnapshot, error) {
	data, err := httpGetPageDirect(ctx, client, myTagsURL(0))
	if err != nil {
		return nil, err
	}
	snapshot, err := parseMyTags(data)
	if err != nil {
		metrics.ObserveClassification(metrics.Endpoint(myTagsURL(0)), metrics.OutcomeError, http.StatusOK)
		return nil, err
	}
	return snapshot, nil
}

// parseMyTags extracts apiuid/apikey, the active tagset, and every usertag
// row from a My Tags document in one streaming pass.
func parseMyTags(data []byte) (*MyTagsSnapshot, error) {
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
		return nil, fmt.Errorf("%w: mytags page missing apiuid/apikey", ErrParsingFailed)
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

// PauseMutations spaces consecutive My Tags writes so a full mirror does not
// hammer the upstream back-to-back.
func PauseMutations(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(mutationSpacing):
		return nil
	}
}

// AddUserTagForm POSTs the My Tags "add" form for a tag that does not exist
// on the source yet (the source only knows the tag by name here, no tagid).
// It verifies the new row landed by re-parsing the response document.
func AddUserTagForm(ctx context.Context, client *http.Client, snap *MyTagsSnapshot, tag UserTag) error {
	form := url.Values{}
	form.Set("usertag_action", "add")
	form.Set("tagname_new", tag.Tag)
	if tag.Watch {
		form.Set("tagwatch_new", "on")
	}
	if tag.Hide {
		form.Set("taghide_new", "on")
	}
	form.Set("tagcolor_new", tag.Color)
	form.Set("tagweight_new", strconv.Itoa(tag.Weight))

	data, err := postFormPage(ctx, client, myTagsURL(snap.TagsetID), form)
	if err != nil {
		return err
	}
	// The response is the updated My Tags page; the new tag must be present
	// for the add to count as applied.
	normalized := strings.ToLower(tag.Tag)
	for _, row := range mustSnapshotTags(data) {
		if strings.ToLower(row.Tag) == normalized {
			return nil
		}
	}
	return fmt.Errorf("%w: added tag %q not present in response", ErrAPIError, tag.Tag)
}

// mustSnapshotTags re-parses tag rows from a response document for add
// verification; parsing failures surface as "not present".
func mustSnapshotTags(data []byte) []UserTag {
	snapshot, err := parseMyTags(data)
	if err != nil {
		return nil
	}
	return snapshot.Tags
}

// SetUserTag flips watch/hide/colour/weight on an existing source row via the
// JSON API the source My Tags page itself uses (ehg_mytags.c.js).
func SetUserTag(ctx context.Context, client *http.Client, snap *MyTagsSnapshot, tag UserTag) error {
	type request struct {
		Method    string `json:"method"`
		APIUID    int64  `json:"apiuid"`
		APIKey    string `json:"apikey"`
		TagID     int64  `json:"tagid"`
		TagWatch  int    `json:"tagwatch"`
		TagHide   int    `json:"taghide"`
		TagColor  string `json:"tagcolor"`
		TagWeight string `json:"tagweight"`
	}
	type response struct {
		TagID *int64 `json:"tagid"`
		Error string `json:"error"`
		Login bool   `json:"login"`
	}

	reqBody := request{
		Method:    "setusertag",
		APIUID:    snap.APIUID,
		APIKey:    snap.APIKey,
		TagID:     tag.TagID,
		TagWatch:  boolInt(tag.Watch),
		TagHide:   boolInt(tag.Hide),
		TagColor:  tag.Color,
		TagWeight: strconv.Itoa(tag.Weight),
	}
	b, err := json.Marshal(reqBody)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrRequestFailed, err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, "POST", setUserTagAPIURL, bytes.NewReader(b))
	if err != nil {
		return fmt.Errorf("%w: %v", ErrRequestFailed, err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/139.0.0.0 Safari/537.36")
	httpReq.Header.Set("Referer", ExhentaiURL+"/")

	resp, err := client.Do(httpReq)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrRequestFailed, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		metrics.ObserveClassification(metrics.Endpoint(setUserTagAPIURL), metrics.OutcomeHTTPError, resp.StatusCode)
		return &httpStatusError{code: resp.StatusCode}
	}

	var result response
	if err := json.UnmarshalRead(io.LimitReader(resp.Body, maxDocBytes), &result); err != nil {
		return fmt.Errorf("%w: %v", ErrParsingFailed, err)
	}
	if result.Login {
		return fmt.Errorf("%w: setusertag requires login (check cookies)", ErrAPIError)
	}
	if result.Error != "" {
		return fmt.Errorf("%w: %s", ErrAPIError, result.Error)
	}
	if result.TagID == nil || *result.TagID != tag.TagID {
		return fmt.Errorf("%w: setusertag returned unexpected tagid for %d", ErrAPIError, tag.TagID)
	}
	return nil
}

// DeleteUserTagsForm POSTs the mass-delete form for the given source tag ids.
// The source itself batches every selected id into one request.
func DeleteUserTagsForm(ctx context.Context, client *http.Client, snap *MyTagsSnapshot, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	form := url.Values{}
	form.Set("usertag_action", "mass")
	form.Set("usertag_target", "0")
	for _, id := range ids {
		form.Add("modify_usertags[]", strconv.FormatInt(id, 10))
	}

	data, err := postFormPage(ctx, client, myTagsURL(snap.TagsetID), form)
	if err != nil {
		return err
	}
	// Verify each id is gone from the response page.
	present := make(map[int64]bool, len(ids))
	for _, row := range mustSnapshotTags(data) {
		present[row.TagID] = true
	}
	for _, id := range ids {
		if present[id] {
			return fmt.Errorf("%w: tag %d still present after mass delete", ErrAPIError, id)
		}
	}
	return nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
