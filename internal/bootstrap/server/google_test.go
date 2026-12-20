package server

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
	config "nadir/internal/bootstrap/configuration"
)

type tokenTransport func(*http.Request) (*http.Response, error)

func (f tokenTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestGoogleSignIn(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	g := newGoogleLogin(config.GoogleConfig{ClientID: "client", ClientSecret: "secret", RedirectURI: "https://example.org" + config.GoogleCallback, SessionSecret: strings.Repeat("s", 64)})
	g.verifier = oidc.NewVerifier(googleIssuer, &oidc.StaticKeySet{PublicKeys: []crypto.PublicKey{&key.PublicKey}}, &oidc.Config{ClientID: g.client.ClientID})
	private := newPrivateWorkspaces(g.identity, http.NotFoundHandler(), func(_ context.Context, subject string) (workspace, error) {
		require.Equal(t, "alice", subject)
		return workspace{handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })}, nil
	}, slog.Default())
	h := g.handler(private)
	var state, challenge string
	exchanges := 0
	client := &http.Client{Transport: tokenTransport(func(r *http.Request) (*http.Response, error) {
		exchanges++
		require.Equal(t, g.client.Endpoint.TokenURL, r.URL.String())
		require.NoError(t, r.ParseForm())
		require.Equal(t, "auth-code", r.Form.Get("code"))
		require.Equal(t, challenge, oauth2.S256ChallengeFromVerifier(r.Form.Get("code_verifier")))
		claims := testGoogleClaims(googleIssuer, g.client.ClientID)
		claims["nonce"] = state
		raw := signGoogleClaims(t, key, claims)
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"access_token":"test","id_token":"` + raw + `"}`))}, nil
	})}
	request := func(method, path string, cookie *http.Cookie) *http.Response {
		ctx := context.WithValue(context.Background(), oauth2.HTTPClient, client)
		r := httptest.NewRequestWithContext(ctx, method, "https://example.org"+path, nil)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec.Result()
	}
	res := request("GET", "/api/v1/auth/google", nil)
	u, err := res.Location()
	require.NoError(t, err)
	require.Equal(t, "accounts.google.com", u.Host)
	state = u.Query().Get("state")
	challenge = u.Query().Get("code_challenge")
	require.NotEmpty(t, state)
	require.Equal(t, state, u.Query().Get("nonce"))
	require.Equal(t, g.client.RedirectURL, u.Query().Get("redirect_uri"))
	flow := res.Cookies()[0]
	require.True(t, flow.HttpOnly && flow.Secure && flow.SameSite == http.SameSiteLaxMode)
	callback := config.GoogleCallback + "?code=auth-code&state="
	require.Equal(t, "/?login=failed", request("GET", callback+"bad", flow).Header.Get("Location"))
	require.Equal(t, "/?login=failed", request("GET", callback+state, nil).Header.Get("Location"))
	require.Zero(t, exchanges)
	require.Equal(t, 401, request("GET", "/api/v1/sessions", &http.Cookie{Name: sessionCookie, Value: flow.Value}).StatusCode)
	res = request("GET", callback+state, flow)
	require.Equal(t, 1, exchanges)
	require.Equal(t, "/", res.Header.Get("Location"))
	require.Len(t, res.Cookies(), 2)
	require.Negative(t, res.Cookies()[0].MaxAge)
	session := res.Cookies()[1]
	require.Equal(t, sessionCookie, session.Name)
	require.True(t, session.HttpOnly && session.Secure)
	require.Equal(t, 30*24*60*60, session.MaxAge)
	require.Equal(t, 204, request("GET", "/api/v1/sessions", session).StatusCode)
	status := request("GET", sessionPath, session)
	body, err := io.ReadAll(status.Body)
	require.NoError(t, err)
	require.JSONEq(t, `{"authenticated":true,"google":true}`, string(body))
	logout := request("POST", "/api/v1/auth/logout", session)
	require.Equal(t, 303, logout.StatusCode)
	require.Negative(t, logout.Cookies()[0].MaxAge)
	session.Value += "x"
	require.Equal(t, 401, request("GET", "/api/v1/sessions", session).StatusCode)
	expired := httptest.NewRecorder()
	require.NoError(t, g.issue(expired, sessionCookie, jwt.Claims{Subject: "alice"}, -time.Hour))
	require.Equal(t, 401, request("GET", "/api/v1/sessions", expired.Result().Cookies()[0]).StatusCode)
}
