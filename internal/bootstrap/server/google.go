package server

import (
	"context"
	"errors"
	"net/http"
	"time"

	config "nadir/internal/bootstrap/configuration"
	"nadir/internal/edge/http/respond"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"golang.org/x/oauth2"
)

const (
	googleIssuer  = "https://accounts.google.com"
	sessionCookie = "__Host-nadir-session"
	flowCookie    = "__Host-nadir-google"
	sessionPath   = "/api/v1/auth/session"
)

type googleLogin struct {
	client   oauth2.Config
	verifier *oidc.IDTokenVerifier
	key      []byte
}

func newGoogleLogin(g config.GoogleConfig) *googleLogin {
	client := &http.Client{Timeout: 10 * time.Second}
	keys := oidc.NewRemoteKeySet(oidc.ClientContext(context.Background(), client), "https://www.googleapis.com/oauth2/v3/certs")
	return &googleLogin{
		client: oauth2.Config{ClientID: g.ClientID, ClientSecret: g.ClientSecret, RedirectURL: g.RedirectURI,
			Scopes:   []string{oidc.ScopeOpenID, "email"},
			Endpoint: oauth2.Endpoint{AuthURL: googleIssuer + "/o/oauth2/v2/auth", TokenURL: "https://oauth2.googleapis.com/token", AuthStyle: oauth2.AuthStyleInParams}},
		verifier: oidc.NewVerifier(googleIssuer, keys, &oidc.Config{ClientID: g.ClientID}),
		key:      []byte(g.SessionSecret),
	}
}

func setCookie(w http.ResponseWriter, name, value string, seconds int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: seconds})
}

// Bind each signed cookie to its purpose and this OAuth client. Google tokens
// never leave the callback handler.
func (g *googleLogin) issue(w http.ResponseWriter, name string, claims jwt.Claims, ttl time.Duration) error {
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.HS256, Key: g.key}, nil)
	if err != nil {
		return err
	}
	claims.Issuer = name
	claims.Audience = jwt.Audience{g.client.ClientID}
	claims.Expiry = jwt.NewNumericDate(time.Now().Add(ttl))
	raw, err := jwt.Signed(signer).Claims(claims).Serialize()
	if err != nil {
		return err
	}
	setCookie(w, name, raw, int(ttl.Seconds()))
	return nil
}

func (g *googleLogin) read(name, raw string) (jwt.Claims, error) {
	token, err := jwt.ParseSigned(raw, []jose.SignatureAlgorithm{jose.HS256})
	if err != nil {
		return jwt.Claims{}, err
	}
	var c jwt.Claims
	if err = token.Claims(g.key, &c); err != nil {
		return jwt.Claims{}, err
	}
	if c.Expiry == nil || c.Subject == "" {
		return jwt.Claims{}, errors.New("invalid session")
	}
	return c, c.ValidateWithLeeway(jwt.Expected{Issuer: name, AnyAudience: jwt.Audience{g.client.ClientID}, Time: time.Now()}, 0)
}

func (g *googleLogin) identity(_ context.Context, raw string) (string, error) {
	c, err := g.read(sessionCookie, raw)
	return c.Subject, err
}

func (g *googleLogin) start(w http.ResponseWriter, r *http.Request) {
	state, verifier := oauth2.GenerateVerifier(), oauth2.GenerateVerifier()
	if err := g.issue(w, flowCookie, jwt.Claims{ID: state, Subject: verifier}, 10*time.Minute); err != nil {
		http.Error(w, "Could not start sign-in", 500)
		return
	}
	http.Redirect(w, r, g.client.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier), oidc.Nonce(state)), http.StatusSeeOther)
}

func (g *googleLogin) callback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Referrer-Policy", "no-referrer")
	setCookie(w, flowCookie, "", -1)
	fail := func() { http.Redirect(w, r, "/?login=failed", http.StatusSeeOther) }
	cookie, err := r.Cookie(flowCookie)
	if err != nil {
		fail()
		return
	}
	flow, err := g.read(flowCookie, cookie.Value)
	q := r.URL.Query()
	if err != nil || flow.ID == "" || q.Get("state") != flow.ID || q.Get("code") == "" || q.Has("error") {
		fail()
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	token, err := g.client.Exchange(ctx, q.Get("code"), oauth2.VerifierOption(flow.Subject))
	if err != nil {
		fail()
		return
	}
	raw, _ := token.Extra("id_token").(string)
	subject, err := g.googleSubject(ctx, raw, flow.ID)
	if err != nil || g.issue(w, sessionCookie, jwt.Claims{Subject: subject}, 30*24*time.Hour) != nil {
		fail()
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (g *googleLogin) googleSubject(ctx context.Context, raw, nonce string) (string, error) {
	token, err := g.verifier.Verify(ctx, raw)
	if err != nil {
		return "", err
	}
	var claims struct {
		Email           string `json:"email"`
		Verified        bool   `json:"email_verified"`
		AuthorizedParty string `json:"azp"`
	}
	if token.Claims(&claims) != nil || token.Subject == "" || token.Nonce != nonce || nonce == "" || !claims.Verified || claims.Email == "" || (claims.AuthorizedParty != "" && claims.AuthorizedParty != g.client.ClientID) {
		return "", errors.New("invalid Google identity")
	}
	return token.Subject, nil
}

func (g *googleLogin) handler(private http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/auth/google", g.start)
	mux.HandleFunc("GET "+config.GoogleCallback, g.callback)
	mux.HandleFunc("GET "+sessionPath, func(w http.ResponseWriter, r *http.Request) {
		signedIn := false
		if c, err := r.Cookie(sessionCookie); err == nil {
			_, err = g.identity(r.Context(), c.Value)
			signedIn = err == nil
		}
		respond.JSON(w, 200, map[string]bool{"authenticated": signedIn, "google": true})
	})
	mux.HandleFunc("POST /api/v1/auth/logout", func(w http.ResponseWriter, r *http.Request) {
		setCookie(w, sessionCookie, "", -1)
		setCookie(w, flowCookie, "", -1)
		http.Redirect(w, r, "/", http.StatusSeeOther)
	})
	mux.Handle("/", private)
	protected := http.NewCrossOriginProtection().Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		protected.ServeHTTP(w, r)
	})
}
