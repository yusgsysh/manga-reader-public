package exhentai

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"

	parser "github.com/yusgsysh/e-hentai-parser"

	"manga-reader/internal/metrics"
)

// MaxImageBytes limits the size of a single image response to prevent OOM.
const MaxImageBytes = 30 << 20 // 30 MiB

func ScrapePageImageURL(ctx context.Context, client *http.Client, pageURL string) (imgURL string, fallbackURL string, err error) {
	body, status, err := fetchImagePageDocument(ctx, client, pageURL)
	if err != nil {
		return "", "", err
	}
	// A non-OK status here means the page URL itself is gone (e.g. a stale
	// cached page URL after a gallery was replaced). Surface it as a status
	// error so callers can classify it as permanent and refresh the gallery
	// cache, instead of the generic "could not find image src" parse failure.
	if status != http.StatusOK {
		metrics.ObserveClassification(metrics.Endpoint(pageURL), metrics.OutcomeHTTPError, status)
		return "", "", &httpStatusError{code: status}
	}

	img, onclick, ok, parseErr := parser.ParsePageImageWithError(body)
	if parseErr == nil && ok {
		return img, BuildNlFallbackURL(pageURL, onclick), nil
	}

	// A page without an image can be a session rejection or an IP ban rather
	// than changed markup. Classify those before falling back to a generic
	// parse error, and heal a stale igneous cookie once just like document
	// fetches do.
	if class := classifyPage(body); class != pageOK {
		if class == pageIPBanned {
			metrics.ObserveClassification(metrics.Endpoint(pageURL), metrics.OutcomeIPBanned, status)
			return "", "", ErrIPBanned
		}
		metrics.ObserveClassification(metrics.Endpoint(pageURL), metrics.OutcomeSadPanda, status)
		gate := healGateFor(client)
		if gate.allow() && dropIgneous(client, pageURL) {
			slog.Warn("exhentai rejected the igneous cookie; retrying without it",
				"url", pageURL,
				"hint", "the user should re-save the cookie in settings to stop the extra round trip")
			body, status, err = fetchImagePageDocument(ctx, client, pageURL)
			if err != nil {
				gate.record(false)
				return "", "", err
			}
			if status != http.StatusOK {
				metrics.ObserveClassification(metrics.Endpoint(pageURL), metrics.OutcomeHTTPError, status)
				gate.record(false)
				return "", "", &httpStatusError{code: status}
			}
			retryImg, retryOnclick, retryOK, retryErr := parser.ParsePageImageWithError(body)
			if retryErr == nil && retryOK {
				gate.record(true)
				return retryImg, BuildNlFallbackURL(pageURL, retryOnclick), nil
			}
			retryClass := classifyPage(body)
			gate.record(retryClass != pageSadPanda && retryClass != pageIPBanned)
			if retryClass == pageIPBanned {
				metrics.ObserveClassification(metrics.Endpoint(pageURL), metrics.OutcomeIPBanned, status)
				return "", "", ErrIPBanned
			}
			if retryErr != nil && retryClass == pageOK {
				return "", "", wrapParsingFailed(retryErr)
			}
		}
		return "", "", ErrSadPanda
	}
	if parseErr != nil {
		return "", "", wrapParsingFailed(parseErr)
	}

	return "", "", fmt.Errorf("could not find image src")
}

// fetchImagePageDocument fetches one page-image document, enforcing the same
// body cap as the other HTML fetches so a hostile page cannot buffer without
// bound. It deliberately returns the status instead of rejecting non-200 so
// callers can observe the classification metric for that endpoint.
func fetchImagePageDocument(ctx context.Context, client *http.Client, target string) ([]byte, int, error) {
	resp, err := httpGet(ctx, client, target)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxDocBytes))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	if len(data) >= maxDocBytes {
		return nil, resp.StatusCode, fmt.Errorf("upstream page exceeds %d bytes", maxDocBytes)
	}
	return data, resp.StatusCode, nil
}

// BuildNlFallbackURL builds the retry URL for a page whose full-size image
// failed to load by copying the nl() token from the fail anchor onclick.
func BuildNlFallbackURL(pageURL, onclick string) string {
	return parser.BuildNlFallbackURL(pageURL, onclick)
}

const MaxNlRetries = 2

func FetchPageImage(ctx context.Context, client *http.Client, pageURL string) (data []byte, contentType string, err error) {
	imgURL, fallbackURL, err := ScrapePageImageURL(ctx, client, pageURL)
	if err != nil {
		return nil, "", err
	}

	data, contentType, err = ProxyImage(ctx, client, imgURL)
	if err != nil && fallbackURL != "" {
		for range MaxNlRetries {
			metrics.ObserveUpstreamRetry(metrics.Endpoint(pageURL), "nl_fallback")
			imgURL, fallbackURL, err = ScrapePageImageURL(ctx, client, fallbackURL)
			if err != nil {
				break
			}
			data, contentType, err = ProxyImage(ctx, client, imgURL)
			if err == nil {
				break
			}
		}
	}
	return data, contentType, err
}

// ImageStream is an upstream image whose body has not been read into memory
// yet, so callers can proxy it to a client at constant memory. Body must be
// closed by the caller. Size is the upstream Content-Length, or -1 when
// unknown.
type ImageStream struct {
	Body        io.ReadCloser
	ContentType string
	Size        int64
}

// imageBody pairs a (possibly prefixed) reader with the upstream body closer.
type imageBody struct {
	io.Reader
	io.Closer
}

// ProxyImageStream opens imgURL without buffering the image. A leading probe
// read makes an empty body fail before the caller commits response headers,
// so retry strategies (e.g. the nl fallback) still apply; everything after
// the probe streams through.
func ProxyImageStream(ctx context.Context, client *http.Client, imgURL string) (*ImageStream, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", imgURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/139.0.0.0 Safari/537.36")
	req.Header.Set("Referer", ExhentaiURL+"/")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		metrics.ObserveClassification(metrics.Endpoint(imgURL), metrics.OutcomeHTTPError, resp.StatusCode)
		return nil, &httpStatusError{code: resp.StatusCode}
	}
	if resp.ContentLength > MaxImageBytes {
		resp.Body.Close()
		return nil, ErrImageTooLarge
	}

	probe := make([]byte, 512)
	n, err := io.ReadFull(resp.Body, probe)
	if n == 0 {
		resp.Body.Close()
		if err == nil || err == io.EOF {
			err = fmt.Errorf("empty image body from upstream")
		}
		return nil, err
	}

	contentType, err := safeImageContentType(resp.Header.Get("Content-Type"), probe[:n])
	if err != nil {
		resp.Body.Close()
		return nil, err
	}

	return &ImageStream{
		Body: &imageBody{
			Reader: io.MultiReader(bytes.NewReader(probe[:n]), resp.Body),
			Closer: resp.Body,
		},
		ContentType: contentType,
		Size:        resp.ContentLength,
	}, nil
}

// FetchPageImageStream is the streaming counterpart of FetchPageImage: it
// scrapes the page URL (buffered, small) and returns the image body without
// reading it, keeping the same nl-fallback retry semantics for failures
// detected before the caller starts writing a response.
func FetchPageImageStream(ctx context.Context, client *http.Client, pageURL string) (*ImageStream, error) {
	imgURL, fallbackURL, err := ScrapePageImageURL(ctx, client, pageURL)
	if err != nil {
		return nil, err
	}

	stream, err := ProxyImageStream(ctx, client, imgURL)
	if err != nil && fallbackURL != "" {
		for range MaxNlRetries {
			metrics.ObserveUpstreamRetry(metrics.Endpoint(pageURL), "nl_fallback")
			imgURL, fallbackURL, err = ScrapePageImageURL(ctx, client, fallbackURL)
			if err != nil {
				break
			}
			stream, err = ProxyImageStream(ctx, client, imgURL)
			if err == nil {
				break
			}
		}
	}
	return stream, err
}

func ProxyImage(ctx context.Context, client *http.Client, imgURL string) (data []byte, contentType string, err error) {
	req, err := http.NewRequestWithContext(ctx, "GET", imgURL, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/139.0.0.0 Safari/537.36")
	req.Header.Set("Referer", ExhentaiURL+"/")

	resp, err := client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		metrics.ObserveClassification(metrics.Endpoint(imgURL), metrics.OutcomeHTTPError, resp.StatusCode)
		return nil, "", &httpStatusError{code: resp.StatusCode}
	}

	data, err = io.ReadAll(io.LimitReader(resp.Body, MaxImageBytes+1))
	if err != nil {
		return nil, "", err
	}
	if len(data) > MaxImageBytes {
		return nil, "", ErrImageTooLarge
	}
	contentType, err = safeImageContentType(resp.Header.Get("Content-Type"), data)
	if err != nil {
		return nil, "", err
	}
	return data, contentType, nil
}

// safeImageContentType rejects content types that could be rendered as HTML
// or script from the app's own origin (the image proxy has no CSP), and
// prefers the sniffed type when upstream mislabels an image.
func safeImageContentType(upstream string, sniff []byte) (string, error) {
	mediaType := strings.ToLower(strings.TrimSpace(strings.Split(upstream, ";")[0]))
	detected := http.DetectContentType(sniff)
	if isDangerousContentType(mediaType) || isDangerousContentType(detected) {
		return "", fmt.Errorf("upstream returned non-image content type %q", upstream)
	}
	if strings.HasPrefix(mediaType, "image/") {
		return upstream, nil
	}
	if strings.HasPrefix(detected, "image/") {
		return detected, nil
	}
	return "", fmt.Errorf("upstream returned non-image content type %q", upstream)
}

func isDangerousContentType(mediaType string) bool {
	switch strings.ToLower(strings.TrimSpace(mediaType)) {
	case "text/html", "application/xhtml+xml", "image/svg+xml",
		"application/javascript", "text/javascript", "application/xml", "text/xml":
		return true
	default:
		return false
	}
}
