package exhentai

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/html"

	"manga-reader/internal/metrics"
)

const (
	ExhentaiURL = "https://exhentai.org"
	EHentaiURL  = "https://e-hentai.org"

	// Site preference values stored per user. E-Hentai is the default because
	// public galleries need no cookie; ExHentai requires a session.
	SiteExHentai = "exhentai"
	SiteEHentai  = "e-hentai"
)

var ipBannedMarker = []byte("This IP address has been temporarily banned")

// SiteBaseURL maps a user's preferred site to its upstream base URL. The two
// sites share gallery IDs, tokens and the metadata API, so only the browsing
// host changes; tag synchronisation stays on exhentai (the s.exhentai.org
// mutation API is account-scoped and has no e-hentai equivalent).
func SiteBaseURL(site string) string {
	if site == SiteEHentai {
		return EHentaiURL
	}
	return ExhentaiURL
}

const (
	// upstreamDocTimeout bounds each HTML document fetch so a hung
	// upstream connection cannot stall a request indefinitely.
	upstreamDocTimeout = 15 * time.Second

	// maxDocBytes caps an upstream HTML/JSON body before parsing, so an
	// oversized or hostile gzip response cannot expand without bound.
	maxDocBytes = 16 << 20
)

func httpGet(ctx context.Context, client *http.Client, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/139.0.0.0 Safari/537.36")
	req.Header.Set("Referer", ExhentaiURL+"/")
	return client.Do(req)
}

// httpGetPage fetches an upstream page body. Identical GETs are coalesced and
// shared for a short window (see fetchOnce) so different endpoints deriving
// data from the same page trigger one upstream request.
func httpGetPage(ctx context.Context, client *http.Client, target string) ([]byte, error) {
	value, err := fetchOnce(ctx, client, fetchCacheKey(client, "GET", target), func(fetchCtx context.Context) (any, error) {
		return fetchPage(fetchCtx, client, target)
	})
	if err != nil {
		return nil, err
	}
	return value.([]byte), nil
}

// httpGetPageDirect fetches a page without the short-lived dedup window. The
// single-page thumbnail fallback uses it so it never joins a stuck shared page
// walk; it always issues its own bounded request.
func httpGetPageDirect(ctx context.Context, client *http.Client, target string) ([]byte, error) {
	fetchCtx, cancel := context.WithTimeout(ctx, upstreamDocTimeout)
	defer cancel()
	return fetchPage(fetchCtx, client, target)
}

func fetchPage(ctx context.Context, client *http.Client, target string) ([]byte, error) {
	return doPage(ctx, client, target, func(ctx context.Context) (*http.Response, error) {
		return httpGet(ctx, client, target)
	})
}

// igneousHealCooldown is how long a failed heal suppresses further retries. A
// stale igneous cookie heals on the first retry, but when the retry fails too the
// session problem is the credentials or the IP, and every request would
// otherwise fire twice.
const igneousHealCooldown = 10 * time.Minute

// healGates tracks the retry window per client identity. Sessions are per
// user; a failing account must not suppress another user's recovery attempt.
var healGates sync.Map // map[string]*healGateState

// healGateState tracks when retries are allowed again after a failed heal.
type healGateState struct {
	mu           sync.Mutex
	blockedUntil time.Time
}

// allow reports whether a sad-panda heal may run now.
func (g *healGateState) allow() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return !time.Now().Before(g.blockedUntil)
}

// record closes or reopens the gate depending on whether the heal worked.
func healGateFor(client *http.Client) *healGateState {
	value, _ := healGates.LoadOrStore(clientCacheID(client), &healGateState{})
	return value.(*healGateState)
}

func (g *healGateState) record(ok bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if ok {
		g.blockedUntil = time.Time{}
		return
	}
	g.blockedUntil = time.Now().Add(igneousHealCooldown)
}

// doPage runs one page request and retries once without the igneous cookie
// when ExHentai answers with the empty "sad panda" page.
//
// A stale igneous cookie is worse than no igneous cookie: ExHentai validates it
// against the account's current session and serves the sad panda page when it no
// longer matches, even though ipb_member_id/ipb_pass_hash are still valid. That
// happens routinely after signing in again elsewhere, which rotates igneous and
// leaves the stored per-user value dead. Without the cookie the same credentials
// authenticate and the response's Set-Cookie installs a fresh igneous in the
// jar, so the user recovers without re-entering the cookie.
func doPage(ctx context.Context, client *http.Client, target string, do func(context.Context) (*http.Response, error)) ([]byte, error) {
	data, err := doPageOnce(ctx, target, do)
	gate := healGateFor(client)
	if !errors.Is(err, ErrSadPanda) || !gate.allow() || !dropIgneous(client, target) {
		return data, err
	}
	slog.Warn("exhentai rejected the igneous cookie; retrying without it",
		"url", target,
		"hint", "the user should re-save the cookie in settings to stop the extra round trip")
	healed, healErr := doPageOnce(ctx, target, do)
	gate.record(healErr == nil)
	return healed, healErr
}

// dropIgneous expires the igneous cookie in the client's jar so the next request
// authenticates with ipb_member_id/ipb_pass_hash alone. It reports whether a
// cookie was actually present: without one the sad panda is about the
// credentials, and retrying only doubles upstream traffic.
func dropIgneous(client *http.Client, target string) bool {
	if client == nil || client.Jar == nil {
		return false
	}
	u, err := url.Parse(target)
	if err != nil || u.Host == "" {
		return false
	}
	present := false
	for _, c := range client.Jar.Cookies(u) {
		if c.Name == "igneous" {
			present = true
			break
		}
	}
	if !present {
		return false
	}
	// Expire both shapes: the domain cookie the production client seeds for
	// *.exhentai.org, and a host-only cookie another client may have set.
	expired := []*http.Cookie{
		{Name: "igneous", Value: "", Path: "/", Domain: exhentaiCookieDomain, MaxAge: -1, Expires: time.Unix(1, 0)},
		{Name: "igneous", Value: "", Path: "/", MaxAge: -1, Expires: time.Unix(1, 0)},
	}
	client.Jar.SetCookies(u, expired)
	return true
}

// doPageOnce issues one request and classifies the response body.
func doPageOnce(ctx context.Context, target string, do func(context.Context) (*http.Response, error)) ([]byte, error) {
	resp, err := do(ctx)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	data, err := readPage(resp.Body)
	if err != nil {
		return nil, err
	}

	// The status decides transient vs permanent; body heuristics only classify
	// an otherwise successful response. Running them first would turn an empty
	// 429/5xx body into ErrSadPanda and retry or suppress the wrong error.
	if resp.StatusCode != http.StatusOK {
		metrics.ObserveClassification(metrics.Endpoint(target), metrics.OutcomeHTTPError, resp.StatusCode)
		return nil, &httpStatusError{code: resp.StatusCode}
	}

	switch classifyPage(data) {
	case pageSadPanda:
		metrics.ObserveClassification(metrics.Endpoint(target), metrics.OutcomeSadPanda, resp.StatusCode)
		return nil, ErrSadPanda
	case pageIPBanned:
		metrics.ObserveClassification(metrics.Endpoint(target), metrics.OutcomeIPBanned, resp.StatusCode)
		return nil, ErrIPBanned
	}
	return data, nil
}

// httpPostFormPage POSTs an application/x-www-form-urlencoded form and returns
// the response body, applying the same User-Agent/Referer and auth-failure
// checks as httpGetPage. Identical POSTs share one upstream request for a short
// window.
func httpPostFormPage(ctx context.Context, client *http.Client, target string, form url.Values) ([]byte, error) {
	key := fetchCacheKey(client, "POST", target+"\n"+form.Encode())
	value, err := fetchOnce(ctx, client, key, func(fetchCtx context.Context) (any, error) {
		return postFormPage(fetchCtx, client, target, form)
	})
	if err != nil {
		return nil, err
	}
	return value.([]byte), nil
}

func postFormPage(ctx context.Context, client *http.Client, target string, form url.Values) ([]byte, error) {
	return doPage(ctx, client, target, func(ctx context.Context) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, "POST", target, strings.NewReader(form.Encode()))
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/139.0.0.0 Safari/537.36")
		req.Header.Set("Referer", ExhentaiURL+"/")
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		return client.Do(req)
	})
}

// readPage reads an upstream body, enforcing maxDocBytes so a decompression
// bomb or oversized page cannot be buffered without limit. The cap is
// exclusive, matching the old streaming document reader.
func readPage(body io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(body, maxDocBytes))
	if err != nil {
		return nil, err
	}
	if len(data) >= maxDocBytes {
		return nil, fmt.Errorf("upstream document exceeds %d bytes", maxDocBytes)
	}
	return data, nil
}

type pageClass int

const (
	pageOK pageClass = iota
	pageSadPanda
	pageIPBanned
)

// classifyPage inspects a body once for the two authentication failure pages.
// A sad panda page has no text at all (only the image); an IP ban carries the
// marker in body text. Script and style text is ignored for the marker, just
// as nodeText skipped it in the old DOM walk.
func classifyPage(data []byte) pageClass {
	z := html.NewTokenizer(bytes.NewReader(data))
	hasText := false
	inBody := false
	ipBanned := false
	rawDepth := 0
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			break
		}
		switch tt {
		case html.StartTagToken, html.SelfClosingTagToken:
			name, _ := z.TagName()
			switch string(name) {
			case "body":
				inBody = true
			case "script", "style":
				rawDepth++
			}
		case html.EndTagToken:
			name, _ := z.TagName()
			switch string(name) {
			case "body":
				inBody = false
			case "script", "style":
				if rawDepth > 0 {
					rawDepth--
				}
			}
		case html.TextToken:
			text := z.Text()
			if len(text) > 0 {
				hasText = true
			}
			if inBody && rawDepth == 0 && bytes.Contains(text, ipBannedMarker) {
				ipBanned = true
			}
		}
	}
	switch {
	case !hasText:
		return pageSadPanda
	case ipBanned:
		return pageIPBanned
	default:
		return pageOK
	}
}

// sadPandaCheck reports whether a body is the empty ExHentai rejection page.
func sadPandaCheck(data []byte) bool { return classifyPage(data) == pageSadPanda }

// ipBannedCheck reports whether a body carries the temporary IP-ban marker.
func ipBannedCheck(data []byte) bool {
	z := html.NewTokenizer(bytes.NewReader(data))
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			return false
		}
		if tt == html.TextToken && bytes.Contains(z.Text(), ipBannedMarker) {
			return true
		}
	}
}
