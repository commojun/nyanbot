package mcpauth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	googleAuthURL  = "https://accounts.google.com/o/oauth2/v2/auth"
	googleTokenURL = "https://oauth2.googleapis.com/token"
)

// googleLogin: 本人確認だけを Google に任せる。Google のトークンは保存せず、確認が済んだら捨てる。
type googleLogin struct {
	clientID     string
	clientSecret string
	redirectURI  string
	authURL      string
	tokenURL     string
	http         *http.Client
	now          func() time.Time
}

type googleUser struct {
	Subject string
	Email   string
}

func (g *googleLogin) loginURL(state, codeChallenge string) string {
	return g.authURL + "?" + url.Values{
		"client_id":             {g.clientID},
		"redirect_uri":          {g.redirectURI},
		"response_type":         {"code"},
		"scope":                 {"openid email"},
		"state":                 {state},
		"code_challenge":        {codeChallenge},
		"code_challenge_method": {"S256"},
		"prompt":                {"select_account"},
	}.Encode()
}

func (g *googleLogin) exchange(ctx context.Context, code, codeVerifier string) (*googleUser, error) {
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"client_id":     {g.clientID},
		"client_secret": {g.clientSecret},
		"redirect_uri":  {g.redirectURI},
		"code_verifier": {codeVerifier},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := g.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("google token request: %w", err)
	}
	defer res.Body.Close()
	var body struct {
		IDToken string `json:"id_token"`
		Error   string `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 64*1024)).Decode(&body); err != nil {
		return nil, fmt.Errorf("google token response (status %d): %w", res.StatusCode, err)
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("google token response: status %d, error %q", res.StatusCode, body.Error)
	}
	return g.parseIDToken(body.IDToken)
}

// parseIDToken: ID トークンの中身を確かめる。
// Google のトークンエンドポイントから TLS で直接受け取ったものなので、署名の検証は省いている
// (OpenID Connect Core 3.1.3.7 の 6)。ブラウザ経由で届いた ID トークンに使ってはいけない。
func (g *googleLogin) parseIDToken(idToken string) (*googleUser, error) {
	parts := strings.Split(idToken, ".")
	if len(parts) != 3 {
		return nil, fmt.Errorf("invalid ID token")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, fmt.Errorf("invalid ID token")
	}
	var c struct {
		Issuer        string `json:"iss"`
		Audience      string `json:"aud"`
		Subject       string `json:"sub"`
		ExpiresAt     int64  `json:"exp"`
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
	}
	if err := json.Unmarshal(payload, &c); err != nil {
		return nil, fmt.Errorf("invalid ID token")
	}
	switch {
	case c.Issuer != "https://accounts.google.com" && c.Issuer != "accounts.google.com":
		return nil, fmt.Errorf("ID token has unexpected issuer")
	case c.Audience != g.clientID:
		return nil, fmt.Errorf("ID token was issued for another client")
	case g.now().Unix() >= c.ExpiresAt:
		return nil, fmt.Errorf("ID token is expired")
	case c.Subject == "" || c.Email == "" || !c.EmailVerified:
		return nil, fmt.Errorf("ID token has no verified email")
	}
	return &googleUser{Subject: c.Subject, Email: c.Email}, nil
}
