package exhentai

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"

	parser "github.com/yusgsysh/e-hentai-parser"
)

// GalleryURLAt builds a gallery page URL on the given site base, so a user
// browsing e-hentai gets e-hentai pages with the same id/token.
func GalleryURLAt(base, id, token string) string {
	return base + "/g/" + id + "/" + token + "/"
}

func ValidateThumbnailURL(rawURL string) error {
	return validateThumbnailURL(rawURL)
}

func ValidatePageURL(rawURL string) error {
	return validatePageURL(rawURL)
}

// ValidatePageThumbnailURL validates a sprite image URL used by the page
// thumbnail crop API. Sprites are served from the e-hentai image CDN, which is
// a different host set than the gallery cover thumbnails.
func ValidatePageThumbnailURL(rawURL string) error {
	return validatePageThumbnailURL(rawURL)
}

var allowedThumbnailHosts = map[string]struct{}{
	"s.exhentai.org":  {},
	"ehgt.org":        {},
	"ul.e-hentai.org": {},
}

func validateThumbnailURL(rawURL string) error {
	if rawURL == "" {
		return fmt.Errorf("missing url parameter")
	}

	u, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("invalid url")
	}

	if u.Scheme != "https" {
		return fmt.Errorf("unsupported URL scheme: %s", u.Scheme)
	}

	host := u.Hostname()
	if host == "" {
		return fmt.Errorf("invalid url: missing host")
	}

	if isBlockedInternalHost(host) {
		return fmt.Errorf("unsupported URL: internal address not allowed")
	}

	if _, ok := allowedThumbnailHosts[host]; !ok {
		return fmt.Errorf("unsupported URL: domain not allowed")
	}

	return nil
}

// allowedPageThumbnailHosts lists the image CDN hosts that may serve gallery
// thumbnail sprites. Matching is by exact host or as a dot-suffixed subdomain.
var allowedPageThumbnailHosts = []string{
	"hath.network",
	"e-hentai.org",
	"exhentai.org",
	"ehgt.org",
}

func validatePageThumbnailURL(rawURL string) error {
	if rawURL == "" {
		return fmt.Errorf("missing url parameter")
	}

	u, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("invalid url")
	}

	if u.Scheme != "https" {
		return fmt.Errorf("unsupported URL scheme: %s", u.Scheme)
	}

	host := u.Hostname()
	if host == "" {
		return fmt.Errorf("invalid url: missing host")
	}

	if isBlockedInternalHost(host) {
		return fmt.Errorf("unsupported URL: internal address not allowed")
	}

	for _, allowed := range allowedPageThumbnailHosts {
		if host == allowed || strings.HasSuffix(host, "."+allowed) {
			return nil
		}
	}
	return fmt.Errorf("unsupported URL: domain not allowed")
}

func validatePageURL(rawURL string) error {
	if rawURL == "" {
		return fmt.Errorf("missing url parameter")
	}

	u, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("invalid url")
	}

	if u.Scheme != "https" {
		return fmt.Errorf("unsupported URL scheme: %s", u.Scheme)
	}

	host := u.Hostname()
	if host == "" {
		return fmt.Errorf("invalid url: missing host")
	}

	if isBlockedInternalHost(host) {
		return fmt.Errorf("unsupported URL: internal address not allowed")
	}

	allowed := host == "exhentai.org" || host == "e-hentai.org"

	if !allowed {
		return fmt.Errorf("unsupported URL: domain not allowed")
	}

	return nil
}

// allowedUpstreamSuffixes covers every host this client legitimately talks
// to: gallery pages (exhentai/e-hentai), cover thumbnails (ehgt.org) and the
// image CDN (hath.network and its subdomains).
var allowedUpstreamSuffixes = []string{
	"exhentai.org",
	"e-hentai.org",
	"ehgt.org",
	"hath.network",
}

// validateUpstreamURL is the redirect/fetch guard for requests the backend
// makes on the user's behalf. It keeps a 30x from an allowlisted host from
// becoming an SSRF primitive against localhost or a metadata service.
func validateUpstreamURL(rawURL string) error {
	if rawURL == "" {
		return fmt.Errorf("missing url")
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("invalid url")
	}
	if u.Scheme != "https" {
		return fmt.Errorf("unsupported URL scheme: %s", u.Scheme)
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return fmt.Errorf("invalid url: missing host")
	}
	if isBlockedInternalHost(host) {
		return fmt.Errorf("unsupported URL: internal address not allowed")
	}
	for _, allowed := range allowedUpstreamSuffixes {
		if host == allowed || strings.HasSuffix(host, "."+allowed) {
			return nil
		}
	}
	return fmt.Errorf("unsupported URL: domain not allowed")
}

func isBlockedInternalHost(host string) bool {
	if host == "localhost" || host == "127.0.0.1" || host == "::1" {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast()
	}
	return false
}

// VerifySession performs one authenticated upstream request and reports whether
// the session in client is accepted. It is used by the per-user cookie
// verification endpoint; it never logs or returns the cookie itself.
func VerifySession(ctx context.Context, client *http.Client) error {
	if client == nil {
		return errors.New("http client is not configured")
	}
	_, err := sdkDo(ctx, client, myTagsURL(0), "verify session", func(c *parser.Client) (struct{}, error) {
		status, err := c.CheckAuth(ctx)
		if err != nil {
			return struct{}{}, err
		}
		return struct{}{}, authStatusError(status)
	})
	return err
}

func authStatusError(status *parser.AuthStatus) error {
	if status == nil {
		return errors.New("empty auth status")
	}
	if status.Authenticated {
		return nil
	}
	switch status.State {
	case parser.AuthIPBanned:
		return ErrIPBanned
	case parser.AuthSessionExpired, parser.AuthNotLoggedIn:
		return ErrSadPanda
	case parser.AuthPermissionDenied, parser.AuthRateLimited:
		code := status.StatusCode
		if code == 0 {
			code = http.StatusForbidden
			if status.State == parser.AuthRateLimited {
				code = http.StatusTooManyRequests
			}
		}
		return &httpStatusError{code: code}
	case parser.AuthAccessBlocked:
		return fmt.Errorf("session verification blocked: %s", status.Reason)
	default:
		if status.Reason != "" {
			return fmt.Errorf("session verification inconclusive: %s", status.Reason)
		}
		return errors.New("session verification inconclusive")
	}
}
