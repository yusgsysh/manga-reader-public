package exhentai

import (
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

	"github.com/PuerkitoBio/goquery"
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

// httpGetDoc fetches and parses an upstream document. Identical GETs are
// coalesced and shared for a short window (see fetchOnce) so different
// endpoints deriving data from the same page trigger one upstream request.
func httpGetDoc(ctx context.Context, client *http.Client, target string) (*goquery.Document, error) {
	value, err := fetchOnce(ctx, client, fetchCacheKey(client, "GET", target), func(fetchCtx context.Context) (any, error) {
		return fetchDoc(fetchCtx, client, target)
	})
	if err != nil {
		return nil, err
	}
	return value.(*goquery.Document), nil
}

// httpGetDocDirect fetches a document without the short-lived dedup window. The
// single-page thumbnail fallback uses it so it never joins a stuck shared page
// walk; it always issues its own bounded request.
func httpGetDocDirect(ctx context.Context, client *http.Client, target string) (*goquery.Document, error) {
	fetchCtx, cancel := context.WithTimeout(ctx, upstreamDocTimeout)
	defer cancel()
	return fetchDoc(fetchCtx, client, target)
}

func fetchDoc(ctx context.Context, client *http.Client, target string) (*goquery.Document, error) {
	return doDoc(ctx, client, target, func(ctx context.Context) (*http.Response, error) {
		return httpGet(ctx, client, target)
	})
}

// igneousHealCooldown is how long a failed heal suppresses further retries. A
// stale igneous cookie heals on the first retry, but when the retry fails too the
// session problem is the credentials or the IP, and every request would
// otherwise fire twice.
const igneousHealCooldown = 10 * time.Minute

// healGates tracks the retry window per client. Sessions are per user; a
// failing account must not suppress another user's recovery attempt.
var healGates sync.Map // map[*http.Client]*healGateState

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
	value, _ := healGates.LoadOrStore(client, &healGateState{})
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

// doDoc runs one document request and retries once without the igneous cookie
// when ExHentai answers with the empty "sad panda" page.
//
// A stale igneous cookie is worse than no igneous cookie: ExHentai validates it
// against the account's current session and serves the sad panda page when it no
// longer matches, even though ipb_member_id/ipb_pass_hash are still valid. That
// happens routinely after signing in again elsewhere, which rotates igneous and
// leaves the stored per-user value dead. Without the cookie the same credentials
// authenticate and the response's Set-Cookie installs a fresh igneous in the
// jar, so the user recovers without re-entering the cookie.
func doDoc(ctx context.Context, client *http.Client, target string, do func(context.Context) (*http.Response, error)) (*goquery.Document, error) {
	doc, err := doDocOnce(ctx, target, do)
	gate := healGateFor(client)
	if !errors.Is(err, ErrSadPanda) || !gate.allow() || !dropIgneous(client, target) {
		return doc, err
	}
	slog.Warn("exhentai rejected the igneous cookie; retrying without it",
		"url", target,
		"hint", "the user should re-save the cookie in settings to stop the extra round trip")
	healed, healErr := doDocOnce(ctx, target, do)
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

// doDocOnce issues one request and classifies the response document.
func doDocOnce(ctx context.Context, target string, do func(context.Context) (*http.Response, error)) (*goquery.Document, error) {
	resp, err := do(ctx)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	doc, err := readDocument(resp.Body)
	if err != nil {
		return nil, err
	}

	// Content heuristics run before the status check so the specific auth
	// failure pages keep their dedicated error types.
	if sadPandaCheck(doc) {
		metrics.ObserveClassification(metrics.Endpoint(target), metrics.OutcomeSadPanda, resp.StatusCode)
		return nil, ErrSadPanda
	}
	if ipBannedCheck(doc) {
		metrics.ObserveClassification(metrics.Endpoint(target), metrics.OutcomeIPBanned, resp.StatusCode)
		return nil, ErrIPBanned
	}
	if resp.StatusCode != http.StatusOK {
		metrics.ObserveClassification(metrics.Endpoint(target), metrics.OutcomeHTTPError, resp.StatusCode)
		return nil, &httpStatusError{code: resp.StatusCode}
	}
	return doc, nil
}

// httpPostFormDoc POSTs an application/x-www-form-urlencoded form and parses the
// response document, applying the same User-Agent/Referer and auth-failure
// checks as httpGetDoc. Identical POSTs share one upstream request for a short
// window.
func httpPostFormDoc(ctx context.Context, client *http.Client, target string, form url.Values) (*goquery.Document, error) {
	key := fetchCacheKey(client, "POST", target+"\n"+form.Encode())
	value, err := fetchOnce(ctx, client, key, func(fetchCtx context.Context) (any, error) {
		return postFormDoc(fetchCtx, client, target, form)
	})
	if err != nil {
		return nil, err
	}
	return value.(*goquery.Document), nil
}

func postFormDoc(ctx context.Context, client *http.Client, target string, form url.Values) (*goquery.Document, error) {
	return doDoc(ctx, client, target, func(ctx context.Context) (*http.Response, error) {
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

// readDocument parses an upstream body, enforcing maxDocBytes so a decompression
// bomb or oversized page cannot be buffered without limit.
// errDocumentTooLarge stops parsing as soon as the body exceeds maxDocBytes,
// so an oversized response is never fully buffered.
var errDocumentTooLarge = errors.New("upstream document exceeds size limit")

type limitedReader struct {
	r io.Reader
	n int64
}

func (l *limitedReader) Read(p []byte) (int, error) {
	n, err := l.r.Read(p)
	l.n += int64(n)
	// The old io.ReadAll path rejected a body whose size reached the cap
	// exactly, so keep that boundary (max is exclusive).
	if l.n >= maxDocBytes {
		return n, errDocumentTooLarge
	}
	return n, err
}

func readDocument(body io.Reader) (*goquery.Document, error) {
	// Parse straight from the response instead of buffering it: the parser
	// reads once, so a full io.ReadAll copy is wasted work on every request.
	doc, err := goquery.NewDocumentFromReader(&limitedReader{r: body})
	if errors.Is(err, errDocumentTooLarge) {
		return nil, fmt.Errorf("upstream document exceeds %d bytes", maxDocBytes)
	}
	if err != nil {
		return nil, err
	}
	return doc, nil
}

func sadPandaCheck(doc *goquery.Document) bool {
	root := doc.Get(0)
	return root == nil || !nodeHasText(root)
}

func ipBannedCheck(doc *goquery.Document) bool {
	body := findElement(doc.Get(0), "body")
	return body != nil && strings.Contains(nodeText(body), "This IP address has been temporarily banned")
}

// nodeHasText reports whether the subtree contains any non-empty text node.
// Unlike Selection.Text it does not build the document text just to compare it
// with "", which is the common case on every fetched page.
func nodeHasText(n *html.Node) bool {
	if n.Type == html.TextNode {
		return n.Data != ""
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if nodeHasText(c) {
			return true
		}
	}
	return false
}

// findElement returns the first element with the given tag, depth-first.
func findElement(n *html.Node, tag string) *html.Node {
	if n.Type == html.ElementNode && n.Data == tag {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if found := findElement(c, tag); found != nil {
			return found
		}
	}
	return nil
}

// nodeText concatenates the subtree's text nodes directly, avoiding goquery's
// per-selection text collection.
func nodeText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		switch n.Type {
		case html.TextNode:
			b.WriteString(n.Data)
			return
		case html.ElementNode:
			if n.Data == "script" || n.Data == "style" {
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}
