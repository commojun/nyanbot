package nyanmcp

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
)

const (
	// GoogleIssuer: MCP クライアントに案内する認可サーバー
	GoogleIssuer = "https://accounts.google.com"

	googleTokenInfoURL = "https://oauth2.googleapis.com/tokeninfo"

	// tokenCacheTTL: 検証結果を使い回す時間。長くすると、Google 側でのアクセス取り消しに気づくのが遅れる
	tokenCacheTTL = 5 * time.Minute
)

// GoogleVerifier: Google のアクセストークンを検証する。
//
// Google のアクセストークンは JWT ではないため、手元で署名を確かめられない。
// tokeninfo に問い合わせ、自分のクライアント向けに発行されたものか (aud) と、許可した人か (email) を見る。
// aud を見ないと、他のアプリ向けに発行されたトークンの使い回しで通れてしまう。
type GoogleVerifier struct {
	clientID string
	emails   []string
	url      string
	client   *http.Client

	mu    sync.Mutex
	cache map[[sha256.Size]byte]cachedToken
}

type cachedToken struct {
	info  *auth.TokenInfo
	until time.Time
}

// NewGoogleVerifier: clientID 向けに発行された、emails の持ち主のトークンだけを通す検証器を作る
func NewGoogleVerifier(clientID string, emails []string) (*GoogleVerifier, error) {
	clientID = strings.TrimSpace(clientID)
	if clientID == "" {
		return nil, fmt.Errorf("google client ID is empty")
	}
	var normalized []string
	for _, e := range emails {
		if e = normalizeEmail(e); e != "" {
			normalized = append(normalized, e)
		}
	}
	if len(normalized) == 0 {
		return nil, fmt.Errorf("no allowed emails")
	}
	return &GoogleVerifier{
		clientID: clientID,
		emails:   normalized,
		url:      googleTokenInfoURL,
		client:   &http.Client{Timeout: 10 * time.Second},
		cache:    map[[sha256.Size]byte]cachedToken{},
	}, nil
}

func normalizeEmail(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

// googleTokenInfo: tokeninfo の応答。数値や真偽値も文字列で返ってくる
type googleTokenInfo struct {
	Aud           string `json:"aud"`
	Sub           string `json:"sub"`
	Scope         string `json:"scope"`
	Exp           string `json:"exp"`
	Email         string `json:"email"`
	EmailVerified string `json:"email_verified"`
}

// Verify: auth.TokenVerifier の実装。
// エラーの文言はクライアントに返るので、詳しい理由はログにだけ出す。
func (v *GoogleVerifier) Verify(ctx context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
	key := sha256.Sum256([]byte(token))
	now := time.Now()
	if info := v.cached(key, now); info != nil {
		return info, nil
	}

	ti, err := v.fetch(ctx, token)
	if err != nil {
		return nil, err
	}

	exp, err := strconv.ParseInt(ti.Exp, 10, 64)
	if err != nil {
		log.Printf("[mcp] tokeninfo returned invalid exp")
		return nil, auth.ErrInvalidToken
	}
	expiration := time.Unix(exp, 0)
	switch {
	case ti.Aud != v.clientID:
		log.Printf("[mcp] rejected: token was issued for another client")
		return nil, auth.ErrInvalidToken
	case ti.Sub == "":
		log.Printf("[mcp] rejected: token has no subject")
		return nil, auth.ErrInvalidToken
	case ti.EmailVerified != "true" || !slices.Contains(v.emails, normalizeEmail(ti.Email)):
		log.Printf("[mcp] rejected: account is not allowed")
		return nil, auth.ErrInvalidToken
	case !expiration.After(now):
		return nil, auth.ErrInvalidToken
	}

	info := &auth.TokenInfo{
		Scopes:     strings.Fields(ti.Scope),
		Expiration: expiration,
		UserID:     ti.Sub,
	}
	v.store(key, info, now)
	return info, nil
}

// fetch: tokeninfo に問い合わせる。
// トークンが URL やエラー文に残らないよう、クエリではなく POST の本文で渡す。
func (v *GoogleVerifier) fetch(ctx context.Context, token string) (*googleTokenInfo, error) {
	form := url.Values{"access_token": {token}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, v.url, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("token verification unavailable")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	res, err := v.client.Do(req)
	if err != nil {
		log.Printf("[mcp] tokeninfo request failed: %s", err)
		return nil, fmt.Errorf("token verification unavailable")
	}
	defer res.Body.Close()

	// 400 系のうちトークンの不正を表すものだけを 401 にする。
	// 429 や 5xx まで 401 にすると、Google の不調のたびに再ログインを求めてしまう。
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusBadRequest, http.StatusUnauthorized:
		return nil, auth.ErrInvalidToken
	default:
		log.Printf("[mcp] tokeninfo returned status %d", res.StatusCode)
		return nil, fmt.Errorf("token verification unavailable")
	}

	var ti googleTokenInfo
	if err := json.NewDecoder(io.LimitReader(res.Body, 64*1024)).Decode(&ti); err != nil {
		log.Printf("[mcp] tokeninfo returned invalid JSON: %s", err)
		return nil, fmt.Errorf("token verification unavailable")
	}
	return &ti, nil
}

func (v *GoogleVerifier) cached(key [sha256.Size]byte, now time.Time) *auth.TokenInfo {
	v.mu.Lock()
	defer v.mu.Unlock()
	c, ok := v.cache[key]
	if !ok || !now.Before(c.until) {
		return nil
	}
	return c.info
}

// store: 検証に通ったトークンだけを覚える (不正なトークンでメモリを埋められないように)
func (v *GoogleVerifier) store(key [sha256.Size]byte, info *auth.TokenInfo, now time.Time) {
	until := now.Add(tokenCacheTTL)
	if info.Expiration.Before(until) {
		until = info.Expiration
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	for k, c := range v.cache {
		if !now.Before(c.until) {
			delete(v.cache, k)
		}
	}
	v.cache[key] = cachedToken{info: info, until: until}
}
