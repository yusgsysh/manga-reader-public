package exhentai

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	parser "github.com/yusgsysh/e-hentai-parser"

	"manga-reader/internal/metrics"
)

// sdkClient builds an SDK Client around the per-user HTTP client. The host
// already owns retry, pacing and timeout policy, so the SDK layers are
// disabled except for the document size bound: permanent statuses must never
// be retried, and the fetch cache/direct callers supply their own deadlines.
func sdkClient(raw *http.Client, target string) (*parser.Client, error) {
	if raw == nil {
		return nil, errors.New("http client is not configured")
	}
	cfg := parser.Config{
		Site:             parser.SiteExHentai,
		HTTPClient:       raw,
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
		case parser.AuthPermissionDenied, parser.AuthAccessBlocked:
			metrics.ObserveClassification(metrics.Endpoint(target), metrics.OutcomeHTTPError, http.StatusForbidden)
			return &httpStatusError{code: http.StatusForbidden}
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
		return zero, err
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
