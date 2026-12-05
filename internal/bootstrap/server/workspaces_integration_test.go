//go:build integration

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	config "nadir/internal/bootstrap/configuration"
	"nadir/internal/bootstrap/runtime"
	api "nadir/internal/edge/http"
	"nadir/internal/edge/http/contract"
	"nadir/internal/providers/chatcompletion"

	"github.com/google/uuid"
	qdrant "github.com/qdrant/go-client/qdrant"
	"github.com/stretchr/testify/require"
)

// Uses real providers and uniquely named collections. Access signature
// verification is covered separately by TestPrivateWorkspaceRequiresValidAccessIdentity.
func TestHostedPrivateWorkspaceIsolation(t *testing.T) {
	if os.Getenv("NADIR_PRIVATE_LIVE") != "1" {
		t.Skip("set NADIR_PRIVATE_LIVE=1 and load hosted provider credentials")
	}
	cfg, err := config.Load("../configuration/config.yaml")
	require.NoError(t, err)
	cfg.Access = config.AccessConfig{Issuer: "https://isolation-test.cloudflareaccess.com", Audience: "test"}
	prefix := "nadir_private_" + strings.ReplaceAll(uuid.NewString(), "-", "") + "_"
	cfg.Qdrant.Collection = prefix + "docs"
	cfg.SemanticCache.Collection = prefix + "cache"
	cfg.History.Collection = prefix + "history"
	require.NoError(t, cfg.ValidateCloudCredentials())
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	graph, err := runtime.NewDependencies(cfg, log)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, graph.Close()) })
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		list, err := graph.Clients.Collections.List(ctx, &qdrant.ListCollectionsRequest{})
		require.NoError(t, err)
		for _, collection := range list.GetCollections() {
			if strings.HasPrefix(collection.GetName(), prefix) {
				_, err := graph.Clients.Collections.Delete(ctx, &qdrant.DeleteCollection{CollectionName: collection.GetName()})
				require.NoError(t, err)
			}
		}
	})
	gen := cfg.Generator
	generator := chatcompletion.New(gen.Addr, os.Getenv(gen.APIKeyEnv), gen.Model, gen.RequestTimeout, gen.MaxOutputTokens)
	router := newPrivateWorkspaces(func(_ context.Context, assertion string) (string, error) {
		if assertion != "alice" && assertion != "bob" {
			return "", errors.New("invalid test identity")
		}
		return assertion, nil
	}, http.NotFoundHandler(), func(ctx context.Context, subject string) (workspace, error) {
		scoped := scopeWorkspaceConfig(cfg, subject)
		return newWorkspace(ctx, &scoped, graph, generator, nil, nil, true, log)
	}, log)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		require.NoError(t, router.drain(ctx))
	})
	request := func(user, method, path, contentType string, body io.Reader, status int) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 70*time.Second)
		defer cancel()
		req := httptest.NewRequestWithContext(ctx, method, path, body)
		req.Header.Set("Cf-Access-Jwt-Assertion", user)
		req.Header.Set("Content-Type", contentType)
		resp := httptest.NewRecorder()
		router.ServeHTTP(resp, req)
		require.Equal(t, status, resp.Code, "%s %s for %s: %s", method, path, user, resp.Body)
		return resp.Body.String()
	}
	upload := func(user, filename, text string) {
		t.Helper()
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		part, err := form.CreateFormFile("files", filename)
		require.NoError(t, err)
		_, err = io.WriteString(part, text)
		require.NoError(t, err)
		require.NoError(t, form.Close())
		result := request(user, http.MethodPost, api.RouteDocuments, form.FormDataContentType(), &body, http.StatusOK)
		require.Contains(t, result, `"processed":1`)
	}
	upload("alice", "alice.md", "# Project passphrase\n\nThe project passphrase is violet cedar.")
	upload("bob", "bob.md", "# Project passphrase\n\nThe project passphrase is yellow birch.")

	for _, user := range []string{"alice", "bob"} {
		other := "alice"
		if user == "alice" {
			other = "bob"
		}
		inventory := request(user, http.MethodGet, api.RouteDocuments, "", nil, http.StatusOK)
		require.Contains(t, inventory, user+".md")
		require.NotContains(t, inventory, other+".md")
	}

	query := func(user string, generate bool) (contract.TurnResponse, string) {
		t.Helper()
		body, err := json.Marshal(map[string]any{"query": "What is the project passphrase?", "generate": generate})
		require.NoError(t, err)
		result := request(user, http.MethodPost, api.RouteTurns, "application/json", bytes.NewReader(body), http.StatusOK)
		var got contract.TurnResponse
		require.NoError(t, json.Unmarshal([]byte(result), &got))
		require.NotEmpty(t, got.SessionID)
		return got, result
	}
	alice, body := query("alice", true)
	require.Contains(t, body, "violet cedar")
	require.NotContains(t, body, "yellow birch")
	require.True(t, alice.Streaming)
	require.NotEmpty(t, alice.TurnID)

	events := api.RouteTurns + "/" + alice.TurnID + "/events"
	request("bob", http.MethodGet, events, "", nil, http.StatusNotFound)
	request("bob", http.MethodPost, api.RouteTurns+"/"+alice.TurnID+"/cancel", "", nil, http.StatusNotFound)
	stream := request("alice", http.MethodGet, events, "", nil, http.StatusOK)
	require.Contains(t, stream, "event: token")
	require.Contains(t, stream, "event: done")
	require.NotContains(t, stream, "event: generror")

	bob, body := query("bob", false)
	require.Contains(t, body, "yellow birch")
	require.NotContains(t, body, "violet cedar")
	aliceSession := api.RouteSessions + "/" + alice.SessionID
	request("bob", http.MethodGet, aliceSession, "", nil, http.StatusNotFound)
	request("bob", http.MethodDelete, api.RouteSessions, "", nil, http.StatusOK)
	require.NotContains(t, request("bob", http.MethodGet, api.RouteSessions, "", nil, http.StatusOK), bob.SessionID)
	require.Contains(t, request("alice", http.MethodGet, api.RouteSessions, "", nil, http.StatusOK), alice.SessionID)

	request("alice", http.MethodPost, api.RouteDocumentsReset, "", nil, http.StatusOK)
	require.NotContains(t, request("alice", http.MethodGet, api.RouteDocuments, "", nil, http.StatusOK), "alice.md")
	require.Contains(t, request("bob", http.MethodGet, api.RouteDocuments, "", nil, http.StatusOK), "bob.md")
}
