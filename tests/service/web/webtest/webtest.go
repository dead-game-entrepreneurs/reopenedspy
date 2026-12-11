// Package webtest serves the web services on loopback for tests and holds
// fakes of their consumer-side interfaces.
package webtest

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web/gscert"
)

// Serve serves h on a loopback port until the test ends and returns its URL.
func Serve(t testing.TB, h http.Handler) string {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv.URL
}

// Response is a received HTTP response.
type Response struct {
	Status int
	Header http.Header
	Body   string
}

// Do sends a request with optional headers ("Name: value").
func Do(t testing.TB, method, url, body string, headers ...string) Response {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range headers {
		k, v, _ := strings.Cut(h, ": ")
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return Response{Status: res.StatusCode, Header: res.Header, Body: string(b)}
}

// SOAP posts a SOAP request with action (quoted as clients send it).
func SOAP(t testing.TB, url, action, body string) Response {
	t.Helper()
	return Do(t, http.MethodPost, url, body, `SOAPAction: "`+action+`"`, "Content-Type: text/xml")
}

var (
	keysOnce          sync.Once
	signingKey, peerK *rsa.PrivateKey
)

// Keys returns a signing and a peer key generated once per test binary.
func Keys(t testing.TB) (signing, peer *rsa.PrivateKey) {
	keysOnce.Do(func() {
		var err error
		if signingKey, err = rsa.GenerateKey(rand.Reader, gscert.KeyBits); err != nil {
			panic(err)
		}
		if peerK, err = rsa.GenerateKey(rand.Reader, gscert.KeyBits); err != nil {
			panic(err)
		}
	})
	return signingKey, peerK
}

// Sessions is a fake session store: key -> profile and user.
type Sessions map[string][2]int64

// SessionProfile implements the services' Sessions interfaces.
func (s Sessions) SessionProfile(ctx context.Context, key string) (int64, int64, bool, error) {
	v, ok := s[key]
	return v[0], v[1], ok, nil
}
