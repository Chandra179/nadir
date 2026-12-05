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

	config "nadir/internal/bootstrap/configuration"
	api "nadir/internal/edge/http"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/stretchr/testify/require"
)

func TestPrivateWorkspaceRequiresValidAccessIdentity(t *testing.T) {
	const issuer = "https://nadir-test.cloudflareaccess.com"
	const audience = "nadir-audience"
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	otherKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	verifier := oidc.NewVerifier(issuer, &oidc.StaticKeySet{
		PublicKeys: []crypto.PublicKey{&key.PublicKey},
	}, &oidc.Config{ClientID: audience})
	opened := []string{}
	router := newPrivateWorkspaces(accessSubject(verifier),
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }),
		func(_ context.Context, subject string) (workspace, error) {
			opened = append(opened, subject)
			return workspace{handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
			})}, nil
		}, slog.Default())
	handler := http.NewCrossOriginProtection().Handler(router)

	valid := testAccessClaims(issuer, audience)
	for _, tc := range []struct {
		name, path string
		assertion  string
		fetchSite  string
		status     int
	}{
		{"liveness", api.RouteHealth, "", "", http.StatusNoContent},
		{"unauthenticated", api.RouteSessions, "", "", http.StatusUnauthorized},
		{"malformed token", api.RouteSessions, "bad-token", "", http.StatusUnauthorized},
		{"forged signature", api.RouteSessions, signAccessClaims(t, otherKey, valid), "", http.StatusUnauthorized},
		{"wrong audience", api.RouteSessions, signAccessClaims(t, key, testAccessClaims(issuer, "other")), "", http.StatusUnauthorized},
		{"wrong issuer", api.RouteSessions, signAccessClaims(t, key, testAccessClaims("https://other.example", audience)), "", http.StatusUnauthorized},
		{"expired", api.RouteSessions, signAccessClaims(t, key, withTestClaim(valid, "exp", time.Now().Add(-time.Hour).Unix())), "", http.StatusUnauthorized},
		{"missing subject", api.RouteSessions, signAccessClaims(t, key, withTestClaim(valid, "sub", "")), "", http.StatusUnauthorized},
		{"global session token", api.RouteSessions, signAccessClaims(t, key, withTestClaim(valid, "type", "org")), "", http.StatusUnauthorized},
		{"service token", api.RouteSessions, signAccessClaims(t, key, withTestClaim(valid, "email", "")), "", http.StatusUnauthorized},
		{"cross-site reset", api.RouteDocumentsReset, signAccessClaims(t, key, valid), "cross-site", http.StatusForbidden},
		{"valid", api.RouteSessions, signAccessClaims(t, key, valid), "", http.StatusOK},
		{"same user", api.RouteSessions, signAccessClaims(t, key, withTestClaim(valid, "email", "updated@example.com")), "", http.StatusOK},
		{"second user", api.RouteSessions, signAccessClaims(t, key, withTestClaim(valid, "sub", "bob")), "", http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			method := http.MethodGet
			if tc.path == api.RouteDocumentsReset {
				method = http.MethodPost
			}
			req := httptest.NewRequest(method, tc.path, nil)
			if tc.assertion != "" {
				req.Header.Set("Cf-Access-Jwt-Assertion", tc.assertion)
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

func testAccessClaims(issuer, audience string) map[string]any {
	return map[string]any{
		"iss": issuer, "aud": []string{audience}, "exp": time.Now().Add(time.Hour).Unix(),
		"sub": "alice", "type": "app", "email": "alice@example.com",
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

func signAccessClaims(t *testing.T, key *rsa.PrivateKey, claims map[string]any) string {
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
		Access:        config.AccessConfig{Issuer: "https://team.cloudflareaccess.com"},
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
