package exhentai

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"

	parser "github.com/yusgsysh/e-hentai-parser"

	"manga-reader/internal/metrics"
)

// maxSDKRedirects matches the production client's redirect hop limit. The SDK
// client enforces a stricter same-origin five-hop policy, but ExHentai bounce
// pages can legally redirect across its own hosts (for example e-hentai.org to
// forums.e-hentai.org). The transport follows redirects itself so the host
// allowlist in validatingTransport and the per-request Referer/cookie rules
// stay authoritative.
const maxSDKRedirects = 10

type docCacheBypassKey struct{}

func withDocCacheBypass(ctx context.Context) context.Context {
	return context.WithValue(ctx, docCacheBypassKey{}, true)
}

func docCacheBypassActive(ctx context.Context) bool {
	bypass, _ := ctx.Value(docCacheBypassKey{}).(bool)
	return bypass
}

// sdkRoundTripper adapts the per-user HTTP client to the SDK's request shape.
// It injects the same Referer raw requests send, follows redirects under the
// package's allowlist instead of the SDK's same-origin policy, and shares clean
// gallery GET documents through the fetch cache so GetGallery and
// GetGalleryPages derive their values from one upstream request.
type sdkRoundTripper struct {
	next          http.RoundTripper
	jar           http.CookieJar
	clientID      string
	checkRedirect func(*http.Request, []*http.Request) error
}

func (t *sdkRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req == nil || req.URL == nil {
		return nil, errors.New("sdk request is missing a URL")
	}
	outReq := req.Clone(req.Context())
	outReq.Header = req.Header.Clone()
	if outReq.Header == nil {
		outReq.Header = make(http.Header)
	}
	if outReq.Header.Get("User-Agent") == "" {
		outReq.Header.Set("User-Agent", upstreamUserAgent)
	}
	if outReq.Header.Get("Referer") == "" {
		outReq.Header.Set("Referer", ExhentaiURL+"/")
	}

	if !shouldCacheSDKDocument(outReq) {
		return t.fetchDocument(outReq.Context(), outReq)
	}

	key := fetchCacheKeyForClientID(t.clientID, "GETDOC", outReq.URL.String())
	value, err := fetchOnceConditional(outReq.Context(), key, func(fetchCtx context.Context) (any, bool, error) {
		resp, fetchErr := t.fetchDocument(fetchCtx, outReq)
		if fetchErr != nil {
			return nil, false, fetchErr
		}
		if resp.Body != nil {
			defer resp.Body.Close()
		}
		finalURL := outReq.URL.String()
		if resp.Request != nil && resp.Request.URL != nil {
			finalURL = resp.Request.URL.String()
		}
		doc := sdkDocResponse{
			statusCode: resp.StatusCode,
			status:     resp.Status,
			header:     resp.Header.Clone(),
			finalURL:   finalURL,
		}
		if resp.StatusCode != http.StatusOK {
			// The SDK only classifies the status for non-200 responses and
			// drains a bounded prefix itself; do not buffer an error body.
			if resp.Body != nil {
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
			}
			return doc, false, nil
		}
		body, readErr := readSDKDocument(resp.Body)
		if readErr != nil {
			return nil, false, readErr
		}
		doc.body = body
		// Error and challenge pages must go through the normal heal path, and
		// caching them would replay a sad panda for the whole TTL after the
		// session recovered.
		cacheable := classifyPage(body) == pageOK
		return doc, cacheable, nil
	})
	if err != nil {
		return nil, err
	}
	doc, ok := value.(sdkDocResponse)
	if !ok {
		return nil, errors.New("unexpected gallery document cache value")
	}
	return doc.toResponse(outReq), nil
}

func shouldCacheSDKDocument(req *http.Request) bool {
	if req.Method != http.MethodGet || req.URL == nil {
		return false
	}
	if docCacheBypassActive(req.Context()) {
		return false
	}
	return strings.HasPrefix(req.URL.Path, "/g/")
}

func readSDKDocument(body io.Reader) ([]byte, error) {
	if body == nil {
		return nil, nil
	}
	data, err := io.ReadAll(io.LimitReader(body, maxDocBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxDocBytes {
		return nil, fmt.Errorf("%w: upstream page exceeds %d bytes", parser.ErrResponseTooLarge, maxDocBytes)
	}
	return data, nil
}

// fetchDocument issues one request and follows redirects for GET requests,
// updating the shared jar and Referer on every hop. The production transport
// still validates each target host, and the client's own redirect policy is
// consulted for every hop when configured.
func (t *sdkRoundTripper) fetchDocument(ctx context.Context, req *http.Request) (*http.Response, error) {
	current := req.Clone(ctx)
	current.Header = req.Header.Clone()
	via := make([]*http.Request, 0, 2)
	hops := 0
	for {
		resp, err := t.next.RoundTrip(current)
		if err != nil {
			return nil, err
		}
		if !isRedirectStatus(resp.StatusCode) || current.Method != http.MethodGet {
			t.absorbCookies(current.URL, resp)
			resp.Request = current
			return resp, nil
		}
		location := resp.Header.Get("Location")
		if location == "" {
			t.absorbCookies(current.URL, resp)
			resp.Request = current
			return resp, nil
		}
		if hops >= maxSDKRedirects {
			drainAndClose(resp.Body)
			return nil, fmt.Errorf("%w: limit %d", parser.ErrTooManyRedirects, maxSDKRedirects)
		}
		nextURL, err := current.URL.Parse(location)
		if err != nil || nextURL.User != nil || nextURL.Host == "" ||
			(nextURL.Scheme != "http" && nextURL.Scheme != "https") {
			drainAndClose(resp.Body)
			if err != nil {
				return nil, fmt.Errorf("%w: %v", parser.ErrInvalidURL, err)
			}
			return nil, fmt.Errorf("%w: invalid redirect target", parser.ErrInvalidURL)
		}
		t.absorbCookies(current.URL, resp)
		drainAndClose(resp.Body)

		nextReq := current.Clone(ctx)
		nextReq.URL = nextURL
		nextReq.Host = ""
		nextReq.Header = current.Header.Clone()
		nextReq.Header.Del("Cookie")
		nextReq.Header.Del("Referer")
		if !(current.URL.Scheme == "https" && nextURL.Scheme == "http") {
			nextReq.Header.Set("Referer", current.URL.String())
		}
		if t.jar != nil {
			for _, cookie := range t.jar.Cookies(nextURL) {
				nextReq.AddCookie(cookie)
			}
		}
		via = append(via, current)
		if t.checkRedirect != nil {
			if err := t.checkRedirect(nextReq, via); err != nil {
				return nil, err
			}
		}
		current = nextReq
		hops++
	}
}

func isRedirectStatus(code int) bool {
	switch code {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
		http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return true
	default:
		return false
	}
}

// absorbCookies stores response cookies in the shared jar under the URL that
// actually produced the response and removes them from the returned headers.
// Because redirects are followed inside the transport, net/http would otherwise
// attribute the final response's cookies to the original request URL.
func (t *sdkRoundTripper) absorbCookies(u *url.URL, resp *http.Response) {
	if t.jar == nil || resp == nil {
		return
	}
	cookies := resp.Cookies()
	if len(cookies) == 0 {
		return
	}
	t.jar.SetCookies(u, cookies)
	resp.Header.Del("Set-Cookie")
}

func drainAndClose(body io.ReadCloser) {
	if body == nil {
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(body, 64<<10))
	_ = body.Close()
}

type sdkDocResponse struct {
	statusCode int
	status     string
	header     http.Header
	body       []byte
	finalURL   string
}

func (d sdkDocResponse) fetchCacheWeight() int {
	weight := len(d.body) + len(d.finalURL) + len(d.status) + 48
	for name, values := range d.header {
		weight += len(name) + 16
		for _, value := range values {
			weight += len(value)
		}
	}
	return weight
}

func (d sdkDocResponse) toResponse(req *http.Request) *http.Response {
	finalReq := req
	if d.finalURL != "" && req != nil {
		if u, err := url.Parse(d.finalURL); err == nil {
			clone := req.Clone(req.Context())
			clone.URL = u
			finalReq = clone
		}
	}
	header := d.header.Clone()
	if header == nil {
		header = make(http.Header)
	}
	return &http.Response{
		StatusCode:    d.statusCode,
		Status:        d.status,
		Header:        header,
		Body:          io.NopCloser(bytes.NewReader(d.body)),
		ContentLength: int64(len(d.body)),
		Request:       finalReq,
	}
}

// sdkClient builds an SDK Client around the per-user HTTP client. The host
// already owns retry, pacing and timeout policy, so the SDK layers are
// disabled except for the document size bound: permanent statuses must never
// be retried, and the fetch cache/direct callers supply their own deadlines.
func sdkClient(raw *http.Client, target string) (*parser.Client, error) {
	if raw == nil {
		return nil, errors.New("http client is not configured")
	}
	transport := raw.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	jar := raw.Jar
	if jar == nil {
		var err error
		jar, err = cookiejar.New(nil)
		if err != nil {
			return nil, fmt.Errorf("create cookie jar: %w", err)
		}
	}
	hc := *raw
	hc.Jar = jar
	hc.Transport = &sdkRoundTripper{
		next:          transport,
		jar:           jar,
		clientID:      clientCacheID(raw),
		checkRedirect: raw.CheckRedirect,
	}
	cfg := parser.Config{
		Site:             parser.SiteExHentai,
		HTTPClient:       &hc,
		UserAgent:        upstreamUserAgent,
		Timeout:          upstreamDocTimeout,
		MaxRetries:       -1,
		RequestInterval:  -1,
		MaxResponseBytes: maxDocBytes,
	}
	if u, err := url.Parse(target); err == nil {
		host := strings.ToLower(u.Hostname())
		switch {
		case host == "e-hentai.org":
			cfg.Site = parser.SiteEHentai
		case host == "exhentai.org":
			cfg.Site = parser.SiteExHentai
		case host != "" && u.Scheme != "":
			base := *u
			base.Path = "/"
			base.RawQuery = ""
			base.Fragment = ""
			cfg.BaseURL = &base
		}
	}
	return parser.NewClient(cfg)
}

// sdkErr maps SDK errors onto this package's long-standing error contract:
// status errors stay status errors, authentication rejections collapse to the
// sad-panda/IP-ban sentinels, and parse failures keep both ErrParsingFailed and
// parser.ErrParse visible to errors.Is.
func sdkErr(op, target string, err error) error {
	if err == nil {
		return nil
	}
	var statusErr *parser.HTTPStatusError
	if errors.As(err, &statusErr) {
		metrics.ObserveClassification(metrics.Endpoint(target), metrics.OutcomeHTTPError, statusErr.StatusCode)
		return &httpStatusError{code: statusErr.StatusCode}
	}
	var authErr *parser.AuthError
	if errors.As(err, &authErr) {
		switch authErr.State {
		case parser.AuthIPBanned:
			metrics.ObserveClassification(metrics.Endpoint(target), metrics.OutcomeIPBanned, http.StatusOK)
			return ErrIPBanned
		case parser.AuthPermissionDenied:
			metrics.ObserveClassification(metrics.Endpoint(target), metrics.OutcomeHTTPError, http.StatusForbidden)
			return &httpStatusError{code: http.StatusForbidden}
		case parser.AuthAccessBlocked:
			// A bot challenge/access gate is not a permission verdict about
			// the stored cookie and must not be treated as a permanent 403.
			return fmt.Errorf("%w: %w", ErrRequestFailed, authErr)
		case parser.AuthRateLimited:
			metrics.ObserveClassification(metrics.Endpoint(target), metrics.OutcomeHTTPError, http.StatusTooManyRequests)
			return &httpStatusError{code: http.StatusTooManyRequests}
		default:
			metrics.ObserveClassification(metrics.Endpoint(target), metrics.OutcomeSadPanda, http.StatusOK)
			return ErrSadPanda
		}
	}
	if errors.Is(err, parser.ErrIPBanned) {
		metrics.ObserveClassification(metrics.Endpoint(target), metrics.OutcomeIPBanned, http.StatusOK)
		return ErrIPBanned
	}
	if errors.Is(err, parser.ErrGalleryUnavailable) {
		metrics.ObserveClassification(metrics.Endpoint(target), metrics.OutcomeHTTPError, http.StatusNotFound)
		return &httpStatusError{code: http.StatusNotFound}
	}
	if errors.Is(err, parser.ErrNotAuthenticated) || errors.Is(err, parser.ErrSessionExpired) {
		metrics.ObserveClassification(metrics.Endpoint(target), metrics.OutcomeSadPanda, http.StatusOK)
		return ErrSadPanda
	}
	if errors.Is(err, parser.ErrPermissionDenied) {
		metrics.ObserveClassification(metrics.Endpoint(target), metrics.OutcomeHTTPError, http.StatusForbidden)
		return &httpStatusError{code: http.StatusForbidden}
	}
	if errors.Is(err, parser.ErrRateLimited) {
		metrics.ObserveClassification(metrics.Endpoint(target), metrics.OutcomeHTTPError, http.StatusTooManyRequests)
		return &httpStatusError{code: http.StatusTooManyRequests}
	}
	if errors.Is(err, parser.ErrAccessBlocked) {
		return fmt.Errorf("%w: %w", ErrRequestFailed, err)
	}
	if errors.Is(err, parser.ErrTooManyRedirects) || errors.Is(err, parser.ErrCrossOriginRedirect) ||
		errors.Is(err, parser.ErrResponseTooLarge) || errors.Is(err, parser.ErrInvalidURL) ||
		errors.Is(err, parser.ErrInvalidArgument) || errors.Is(err, parser.ErrInvalidConfig) {
		return fmt.Errorf("%w: %w", ErrRequestFailed, err)
	}
	if errors.Is(err, parser.ErrParse) || errors.Is(err, parser.ErrEmptyInput) ||
		errors.Is(err, parser.ErrNoResultsTable) || errors.Is(err, parser.ErrUnexpectedPage) {
		if parsed := (*parser.ParseError)(nil); errors.As(err, &parsed) {
			return wrapParsingFailed(parsed)
		}
		return wrapParsingFailed(&parser.ParseError{Op: op, Err: err})
	}
	return err
}

// sdkDo runs one SDK call and applies the same stale-igneous heal-once rule as
// the raw document path. The retry reuses the SDK client (and therefore the
// same jar) after ignoring the stale cookie, and the per-client gate stops a
// broken session from doubling every request.
func sdkDo[T any](
	ctx context.Context,
	client *http.Client,
	target, op string,
	call func(*parser.Client) (T, error),
) (T, error) {
	var zero T
	sdk, err := sdkClient(client, target)
	if err != nil {
		return zero, sdkErr(op, target, err)
	}
	value, err := call(sdk)
	if err == nil {
		return value, nil
	}
	mapped := sdkErr(op, target, err)
	if !errors.Is(mapped, ErrSadPanda) {
		return value, mapped
	}
	gate := healGateFor(client)
	if !gate.allow() || !dropIgneous(client, target) {
		return value, mapped
	}
	slog.Warn("exhentai rejected the igneous cookie; retrying without it",
		"url", target,
		"hint", "the user should re-save the cookie in settings to stop the extra round trip")
	healed, healErr := call(sdk)
	if healErr != nil {
		gate.record(false)
		return healed, sdkErr(op, target, healErr)
	}
	gate.record(true)
	return healed, nil
}
