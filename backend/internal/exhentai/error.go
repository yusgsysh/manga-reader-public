package exhentai

import (
	"errors"
	"fmt"
)

var (
	ErrRequestFailed = errors.New("request failed")
	ErrNonOKStatus   = errors.New("non-ok status")
	ErrParsingFailed = errors.New("parsing failed")
	ErrAPIError      = errors.New("api error")
	ErrSadPanda      = errors.New("sad panda: ExHentai rejected the session (expired ipb_member_id/ipb_pass_hash, or a blocked outbound IP)")
	ErrIPBanned      = errors.New("ip banned")
	ErrNoMetadata    = errors.New("no metadata returned")
	ErrImageTooLarge = errors.New("image too large")
)

// httpStatusError wraps a non-OK HTTP status for error classification.
type httpStatusError struct {
	code int
}

func (e *httpStatusError) Error() string {
	return fmt.Sprintf("HTTP %d: %v", e.code, ErrNonOKStatus)
}

func (e *httpStatusError) Is(target error) bool {
	if target == ErrNonOKStatus {
		return true
	}
	_, ok := target.(*httpStatusError)
	return ok
}

// HTTPStatusCode returns the HTTP status code from an error, or 0 if not a status error.
func HTTPStatusCode(err error) int {
	if hse, ok := errors.AsType[*httpStatusError](err); ok {
		return hse.code
	}
	return 0
}

// wrapParsingFailed wraps a parser error while preserving both this package's
// ErrParsingFailed and the parser's typed sentinel errors for errors.Is.
func wrapParsingFailed(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%w: %w", ErrParsingFailed, err)
}

// IsPermanentUpstreamError classifies errors that should not be retried.
func IsPermanentUpstreamError(err error) bool {
	if errors.Is(err, ErrIPBanned) || errors.Is(err, ErrSadPanda) || errors.Is(err, ErrImageTooLarge) {
		return true
	}
	if code := HTTPStatusCode(err); code != 0 {
		// 4xx are permanent except 408 (request timeout). 429 is a rate limit:
		// retrying a hostile upstream immediately only deepens the ban, so it is
		// not retried by the image proxy either.
		if code >= 400 && code < 500 && code != 408 {
			return true
		}
	}
	return false
}
