package exhentai

import (
	"fmt"
	"net/http"
	"sync/atomic"
)

// clientIDTransport gives every production HTTP client a stable identity for
// the process. Cache keys and retry gates must not use the *http.Client
// pointer: after a cookie update the old client can be garbage-collected and a
// new client can reuse the same heap address, which would let one user's
// cached upstream document answer another user's request (or inherit a stale
// retry gate).
type clientIDTransport struct {
	next http.RoundTripper
	id   string
}

func (t *clientIDTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return t.next.RoundTrip(req)
}

func (t *clientIDTransport) CloseIdleConnections() {
	if closer, ok := t.next.(interface{ CloseIdleConnections() }); ok {
		closer.CloseIdleConnections()
	}
}

func (t *clientIDTransport) cacheClientID() string { return t.id }

var clientIDCounter atomic.Uint64

func newClientIDTransport(next http.RoundTripper) http.RoundTripper {
	return &clientIDTransport{
		next: next,
		id:   fmt.Sprintf("c%d", clientIDCounter.Add(1)),
	}
}

// clientCacheID returns the stable identity for a client built by this package.
// Tests and callers that construct an *http.Client directly still fall back to
// the pointer, which is sufficient for their lifetime; production clients
// created by usercookie always carry the non-reusable counter identity.
func clientCacheID(client *http.Client) string {
	if client == nil {
		return "nil"
	}
	if transport, ok := client.Transport.(interface{ cacheClientID() string }); ok {
		return transport.cacheClientID()
	}
	return fmt.Sprintf("p%p", client)
}
