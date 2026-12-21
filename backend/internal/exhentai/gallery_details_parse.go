package exhentai

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"

	parser "github.com/yusgsysh/e-hentai-parser"

	"manga-reader/internal/metrics"
	"manga-reader/internal/model"
)

// scrapeGalleryDetails fetches the gallery page and extracts its fields with a
// single streaming pass. Unlike the previous goquery implementation it never
// builds a DOM: the tokenizer emits tags and text in document order and a small
// state machine copies the fields into buffers.
func scrapeGalleryDetails(ctx context.Context, client *http.Client, galleryURL string) (model.GalleryDetail, error) {
	data, status, err := fetchGalleryDetailBytes(ctx, client, galleryURL)
	if err != nil {
		return model.GalleryDetail{}, err
	}
	if status != http.StatusOK {
		metrics.ObserveClassification(metrics.Endpoint(galleryURL), metrics.OutcomeHTTPError, status)
		return model.GalleryDetail{}, &httpStatusError{code: status}
	}
	parseDetail := func(data []byte) (model.GalleryDetail, parser.DetailClass, error) {
		detail, class, perr := parser.ParseGalleryDetailWithError(galleryURL, data)
		if perr == nil {
			return detail, class, nil
		}
		// Sad-panda and IP-ban documents carry no usable detail fields, so the
		// parser reports them as empty/parse failures before authentication is
		// classified. Match the SDK client: classify the content first and
		// only surface the parse error for a non-authentication page.
		switch classifyPage(data) {
		case pageSadPanda:
			return detail, parser.DetailSadPanda, nil
		case pageIPBanned:
			return detail, parser.DetailIPBanned, nil
		}
		return model.GalleryDetail{}, parser.DetailParseError, wrapParsingFailed(perr)
	}

	detail, class, parseErr := parseDetail(data)
	if parseErr != nil {
		return model.GalleryDetail{}, parseErr
	}

	if class == parser.DetailSadPanda {
		metrics.ObserveClassification(metrics.Endpoint(galleryURL), metrics.OutcomeSadPanda, status)
		// A stale igneous cookie is the usual cause; retry once without it,
		// matching the document fetch path.
		if gate := healGateFor(client); gate.allow() && dropIgneous(client, galleryURL) {
			slog.Warn("exhentai rejected the igneous cookie; retrying without it",
				"url", galleryURL,
				"hint", "the user should re-save the cookie in settings to stop the extra round trip")
			if data, status, err = fetchGalleryDetailBytes(ctx, client, galleryURL); err != nil {
				return model.GalleryDetail{}, err
			}
			if status != http.StatusOK {
				metrics.ObserveClassification(metrics.Endpoint(galleryURL), metrics.OutcomeHTTPError, status)
				return model.GalleryDetail{}, &httpStatusError{code: status}
			}
			detail, class, parseErr = parseDetail(data)
			if parseErr != nil {
				gate.record(false)
				return model.GalleryDetail{}, parseErr
			}
			gate.record(class != parser.DetailSadPanda)
		}
	}
	switch class {
	case parser.DetailSadPanda:
		return model.GalleryDetail{}, ErrSadPanda
	case parser.DetailIPBanned:
		metrics.ObserveClassification(metrics.Endpoint(galleryURL), metrics.OutcomeIPBanned, status)
		return model.GalleryDetail{}, ErrIPBanned
	}
	return detail, nil
}

func fetchGalleryDetailBytes(ctx context.Context, client *http.Client, target string) ([]byte, int, error) {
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
		return nil, resp.StatusCode, fmt.Errorf("upstream document exceeds %d bytes", maxDocBytes)
	}
	return data, resp.StatusCode, nil
}
