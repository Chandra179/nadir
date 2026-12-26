package server

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"nadir/internal/bootstrap/budget"
	config "nadir/internal/bootstrap/configuration"
	api "nadir/internal/edge/http"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/stretchr/testify/require"
)

func TestPrivateWorkspaceRequiresValidGoogleIdentity(t *testing.T) {
	const issuer = googleIssuer
	const audience = "nadir-audience"
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	otherKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	verifier := oidc.NewVerifier(issuer, &oidc.StaticKeySet{
		PublicKeys: []crypto.PublicKey{&key.PublicKey},
	}, &oidc.Config{ClientID: audience})
	opened := []string{}
	router := newPrivateWorkspaces(func(ctx context.Context, raw string) (string, error) {
		return (&googleLogin{verifier: verifier}).googleSubject(ctx, raw, "test-nonce")
	},
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }),
		func(_ context.Context, subject string) (workspace, error) {
			opened = append(opened, subject)
			return workspace{handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
			})}, nil
		}, slog.Default())
	handler := http.NewCrossOriginProtection().Handler(router)

	valid := testGoogleClaims(issuer, audience)
	for _, tc := range []struct {
		name, path string
		assertion  string
		fetchSite  string
		status     int
	}{
		{"liveness", api.RouteHealth, "", "", http.StatusNoContent},
		{"unauthenticated", api.RouteSessions, "", "", http.StatusUnauthorized},
		{"retired workspace", "/api/v1/auth/guest", "", "", http.StatusUnauthorized},
		{"signed-out documents", api.RouteDocuments, "", "", http.StatusUnauthorized},
		{"signed-out chat", api.RouteTurns, "", "", http.StatusUnauthorized},
		{"malformed token", api.RouteSessions, "bad-token", "", http.StatusUnauthorized},
		{"forged signature", api.RouteSessions, signGoogleClaims(t, otherKey, valid), "", http.StatusUnauthorized},
		{"wrong audience", api.RouteSessions, signGoogleClaims(t, key, testGoogleClaims(issuer, "other")), "", http.StatusUnauthorized},
		{"wrong issuer", api.RouteSessions, signGoogleClaims(t, key, testGoogleClaims("https://other.example", audience)), "", http.StatusUnauthorized},
		{"expired", api.RouteSessions, signGoogleClaims(t, key, withTestClaim(valid, "exp", time.Now().Add(-time.Hour).Unix())), "", http.StatusUnauthorized},
		{"missing subject", api.RouteSessions, signGoogleClaims(t, key, withTestClaim(valid, "sub", "")), "", http.StatusUnauthorized},
		{"wrong nonce", api.RouteSessions, signGoogleClaims(t, key, withTestClaim(valid, "nonce", "other")), "", http.StatusUnauthorized},
		{"missing email", api.RouteSessions, signGoogleClaims(t, key, withTestClaim(valid, "email", "")), "", http.StatusUnauthorized},
		{"cross-site reset", api.RouteDocumentsReset, signGoogleClaims(t, key, valid), "cross-site", http.StatusForbidden},
		{"valid", api.RouteSessions, signGoogleClaims(t, key, valid), "", http.StatusOK},
		{"same user", api.RouteSessions, signGoogleClaims(t, key, withTestClaim(valid, "email", "updated@example.com")), "", http.StatusOK},
		{"second user", api.RouteSessions, signGoogleClaims(t, key, withTestClaim(valid, "sub", "bob")), "", http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			method := http.MethodGet
			if tc.path == api.RouteTurns || tc.path == api.RouteDocumentsReset || tc.path == "/api/v1/auth/guest" {
				method = http.MethodPost
			}
			req := httptest.NewRequest(method, tc.path, nil)
			if tc.assertion != "" {
				req.AddCookie(&http.Cookie{Name: sessionCookie, Value: tc.assertion})
			}
			req.Header.Set("Sec-Fetch-Site", tc.fetchSite)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, req)
			require.Equal(t, tc.status, response.Code)
			if tc.status == http.StatusOK {
				require.Equal(t, "no-store", response.Header().Get("Cache-Control"))
			}
		})
	}
	require.Equal(t, []string{"alice", "bob"}, opened)
}

func testGoogleClaims(issuer, audience string) map[string]any {
	return map[string]any{
		"iss": issuer, "aud": []string{audience}, "exp": time.Now().Add(time.Hour).Unix(),
		"sub": "alice", "nonce": "test-nonce", "email_verified": true, "email": "alice@example.com",
	}
}

func withTestClaim(claims map[string]any, key string, value any) map[string]any {
	copy := make(map[string]any, len(claims))
	for name, claim := range claims {
		copy[name] = claim
	}
	copy[key] = value
	return copy
}

func signGoogleClaims(t *testing.T, key *rsa.PrivateKey, claims map[string]any) string {
	t.Helper()
	body, err := json.Marshal(claims)
	require.NoError(t, err)
	encode := base64.RawURLEncoding.EncodeToString
	input := encode([]byte(`{"alg":"RS256","typ":"JWT"}`)) + "." + encode(body)
	digest := sha256.Sum256([]byte(input))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	require.NoError(t, err)
	return input + "." + encode(signature)
}

func TestPrivateWorkspaceCollectionScope(t *testing.T) {
	cfg := &config.Config{
		Qdrant:        config.QdrantConfig{Collection: "documents"},
		SemanticCache: config.SemanticCacheConfig{Collection: "cache"},
		History:       config.HistoryConfig{Collection: "history"},
		Documents:     config.DocumentsConfig{Paths: []string{"/shared"}, Mode: config.DocumentsModeMirror},
	}
	alice := scopeWorkspaceConfig(cfg, "alice")
	bob := scopeWorkspaceConfig(cfg, "bob")
	require.Equal(t, alice, scopeWorkspaceConfig(cfg, "alice"))
	require.NotEqual(t, alice.Qdrant.Collection, bob.Qdrant.Collection)
	require.NotEqual(t, alice.SemanticCache.Collection, bob.SemanticCache.Collection)
	require.NotEqual(t, alice.History.Collection, bob.History.Collection)
	require.NotEqual(t, cfg.Qdrant.Collection, alice.Qdrant.Collection)
	require.Equal(t, []string{"/shared"}, cfg.Documents.Paths)
	require.Empty(t, alice.Documents.Paths)
	require.Equal(t, config.DocumentsModeUploadOnly, alice.Documents.Mode)
}

func TestVerifiedAccountBudgetAllowsReadsAfterExhaustion(t *testing.T) {
	ledger, err := budget.Open(config.AIBudgetConfig{UsageDirectory: t.TempDir(), DailyCallsPerUser: 1, DailyMicroUSD: 10, MaxRequestMicroUSD: 1})
	require.NoError(t, err)
	private := newPrivateWorkspaces(func(_ context.Context, assertion string) (string, error) {
		if assertion == "new-alice-token" {
			return "alice", nil
		}
		return assertion, nil
	}, http.NotFoundHandler(), func(context.Context, string) (workspace, error) {
		return workspace{handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost {
				require.NoError(t, ledger.Reserve(context.WithoutCancel(r.Context())))
			}
			w.WriteHeader(http.StatusOK)
		})}, nil
	}, slog.Default())
	private.ledger = ledger
	private.issuer = googleIssuer
	for _, tc := range []struct {
		token, method, path string
		status              int
	}{
		{"alice", "POST", api.RouteDocuments, 200},
		{"new-alice-token", "POST", api.RouteTurns, 429},
		{"alice", "POST", api.RouteVerifyClaims, 429},
		{"alice", "GET", api.RouteDocuments, 200},
		{"bob", "POST", api.RouteTurns, 200},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: tc.token})
		resp := httptest.NewRecorder()
		private.ServeHTTP(resp, req)
		require.Equal(t, tc.status, resp.Code)
	}
}
