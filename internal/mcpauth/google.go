package mcpauth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

const googleIssuer = "https://accounts.google.com"

// googleEndpoints: Google の OIDC の URL。
// discovery で起動時に取りに行くと、Google の不調で LINE の応答まで起動できなくなるので、固定で持つ。
// 署名の検証に使う公開鍵 (jwksURL) は、初めてログインがあった時に取得される。
type googleEndpoints struct {
	authURL, tokenURL, jwksURL string
}

var defaultGoogleEndpoints = googleEndpoints{
	authURL:  "https://accounts.google.com/o/oauth2/v2/auth",
	tokenURL: "https://oauth2.googleapis.com/token",
	jwksURL:  "https://www.googleapis.com/oauth2/v3/certs",
}

// googleLogin: 本人確認だけを Google に任せる。Google のトークンは保存せず、確認が済んだら捨てる。
type googleLogin struct {
	oauth    *oauth2.Config
	verifier *oidc.IDTokenVerifier
	http     *http.Client
}

type googleUser struct {
	Subject string
	Email   string
}

func newGoogleLogin(clientID, clientSecret, redirectURL string, ep googleEndpoints, now func() time.Time) *googleLogin {
	client := &http.Client{Timeout: 8 * time.Second}
	keys := oidc.NewRemoteKeySet(oidc.ClientContext(context.Background(), client), ep.jwksURL)
	return &googleLogin{
		oauth: &oauth2.Config{
			ClientID:     clientID,
			ClientSecret: clientSecret,
			RedirectURL:  redirectURL,
			Scopes:       []string{oidc.ScopeOpenID, "email"},
			Endpoint: oauth2.Endpoint{
				AuthURL: ep.authURL, TokenURL: ep.tokenURL, AuthStyle: oauth2.AuthStyleInParams,
			},
		},
		verifier: oidc.NewVerifier(googleIssuer, keys, &oidc.Config{ClientID: clientID, Now: now}),
		http:     client,
	}
}

func (g *googleLogin) loginURL(state, nonce, codeVerifier string) string {
	return g.oauth.AuthCodeURL(state,
		oidc.Nonce(nonce),
		oauth2.S256ChallengeOption(codeVerifier),
		oauth2.SetAuthURLParam("prompt", "select_account"),
	)
}

// exchange: Google の認可コードを、確認済みの本人情報に引き換える。
// ID トークンの署名、発行者、宛先、期限は verifier が確かめる。
func (g *googleLogin) exchange(ctx context.Context, code, nonce, codeVerifier string) (*googleUser, error) {
	token, err := g.oauth.Exchange(oidc.ClientContext(ctx, g.http), code, oauth2.VerifierOption(codeVerifier))
	if err != nil {
		return nil, fmt.Errorf("google code exchange: %w", err)
	}
	raw, _ := token.Extra("id_token").(string)
	if raw == "" {
		return nil, errors.New("google token response has no id_token")
	}
	idToken, err := g.verifier.Verify(ctx, raw)
	if err != nil {
		return nil, fmt.Errorf("verify id_token: %w", err)
	}
	if nonce == "" || idToken.Nonce != nonce {
		return nil, errors.New("id_token nonce mismatch")
	}
	var c struct {
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
	}
	if err := idToken.Claims(&c); err != nil {
		return nil, fmt.Errorf("id_token claims: %w", err)
	}
	if idToken.Subject == "" || c.Email == "" || !c.EmailVerified {
		return nil, errors.New("id_token has no verified email")
	}
	return &googleUser{Subject: idToken.Subject, Email: c.Email}, nil
}
