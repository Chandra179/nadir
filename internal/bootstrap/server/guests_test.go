package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"nadir/internal/bootstrap/configuration"
	"nadir/internal/edge/http"
)

func TestGuestIsolationAndCleanup(t *testing.T) {
	opened, closed := 0, 0
	g := newGuests(nil, func(context.Context) (workspace, error) {
		opened++
		id := opened
		return workspace{handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(200 + id)
		}), drain: func(context.Context) error { closed++; return nil }}, nil
	})
	login := &googleLogin{}
	h := login.handler(g.wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(403) })))
	request := func(method, path, key string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, nil)
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: "private"})
		if key != "" {
			r.Header.Set(guestHeader, key)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		require.Equal(t, status, w.Code)
		require.Empty(t, w.Header().Values("Set-Cookie"))
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		return w
	}
	start := func() string {
		w := request("POST", guestPath, "", 201)
		var data struct{ Key string }
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &data))
		require.NotEmpty(t, data.Key)
		return data.Key
	}
	a, b := start(), start()
	require.NotEqual(t, a, b)
	request("GET", api.RouteSessions, "", 403)
	request("GET", api.RouteSessions, a, 201)
	request("GET", api.RouteSessions, b, 202)
	for range 5 {
		request("POST", api.RouteDocuments, a, 201)
	}
	request("POST", api.RouteDocuments, a, 429)
	request("POST", api.RouteTurns, a, 201)
	for range 19 {
		request("POST", api.RouteVerifyClaims, a, 201)
	}
	request("POST", api.RouteVerifyClaims, a, 429)
	request("POST", api.RouteTurns, a, 429)
	request("GET", api.RouteDocumentPreview, a, 201)
	request("DELETE", guestPath, a, 204)
	request("GET", api.RouteDocuments, a, 401)
	request("GET", api.RouteDocuments, b, 202)
	g.mu.Lock()
	g.entries[b].expires = time.Now().Add(-time.Second)
	g.mu.Unlock()
	g.remove(b, true)
	request("GET", api.RouteSessions, b, 401)
	require.Equal(t, 2, closed)
	for range maxGuests {
		start()
	}
	request("POST", guestPath, "", 429)
	require.NoError(t, g.drain(t.Context()))
	require.Equal(t, opened, closed)
}

func TestGuestIngestLimits(t *testing.T) {
	c := config.IngestConfig{MaxFileBytes: 32 << 20, MaxPDFBytes: 90_000_000, MaxUploadBytes: 100_000_000, MaxChunksPerFile: 10_000}
	guest := guestIngestConfig(c)
	require.Equal(t, int64(16<<20), guest.MaxFileBytes)
	require.Equal(t, 4096, guest.MaxChunksPerFile)
	require.Equal(t, int64(90_000_000), guest.MaxPDFBytes)
	require.Equal(t, int64(91_000_000), guest.MaxUploadBytes)

	c.MaxFileBytes, c.MaxChunksPerFile = 8<<20, 500
	guest = guestIngestConfig(c)
	require.Equal(t, c.MaxFileBytes, guest.MaxFileBytes)
	require.Equal(t, c.MaxChunksPerFile, guest.MaxChunksPerFile)
}
