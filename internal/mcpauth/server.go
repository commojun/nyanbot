// Package mcpauth: nyan の MCP エンドポイント用の OAuth 認可サーバー。
//
//	claude.ai ──CIMD / PKCE──> nyan ──本人確認だけ──> Google
//
// クライアントは Client ID Metadata Document (CIMD) で識別し、許可したものだけを通す。
// トークンは中身を暗号化した文字列で、サーバー側に保存先を持たない。
// そのためレプリカが複数でも動き、再起動してもログインが残る。
//
// 保存先がないことによる制約:
//   - トークンを1本だけ取り消すことはできない。止めるには、許可メールから外すか、鍵を替える
//   - 更新のたびに新しいリフレッシュトークンを返すが、古いものも期限までは使える
//   - 認可コードの使い回しは、同じプロセスに届いた時しか検出できない (PKCE と60秒の期限で補う)
package mcpauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
)

const (
	metadataPath  = "/.well-known/oauth-authorization-server"
	authorizePath = "/oauth2/authorize"
	consentPath   = "/oauth2/consent"
	callbackPath  = "/oauth2/callback"
	tokenPath     = "/oauth2/token"

	loginTTL   = 10 * time.Minute
	codeTTL    = time.Minute
	accessTTL  = time.Hour
	refreshTTL = 30 * 24 * time.Hour
	// maxLoginAge: 更新を続けていても、これを過ぎたらログインし直してもらう
	maxLoginAge = 180 * 24 * time.Hour

	// browserCookie: 認可を始めたブラウザと、Google から戻ってきたブラウザが同じかを確かめる。
	// 値は Google に対する PKCE の code_verifier を兼ねる。
	browserCookie = "__Host-nyan_oauth"

	maxFormBytes  = 64 * 1024
	maxStateBytes = 2048
)

var (
	codeChallengePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	codeVerifierPattern  = regexp.MustCompile(`^[A-Za-z0-9._~-]{43,128}$`)
)

type Config struct {
	// Resource: MCP エンドポイントの公開 URL (https://<host>/mcp)
	Resource           string
	GoogleClientID     string
	GoogleClientSecret string
	AllowedEmails      []string
	// TokenKey: トークンを暗号化する鍵の元。変えると、発行済みのトークンはすべて無効になる
	TokenKey string
	// StaticToken: 無人で動くクライアント (サーバー内の claude -p など) 用の、期限のないトークン。
	// ログイン画面を通れない相手のためのもので、空なら使えない。止めるには値を替える。
	StaticToken string
}

type Server struct {
	resource string
	issuer   string
	emails   []string
	sealer   *sealer
	static   string
	clients  *clientStore
	google   *googleLogin
	now      func() time.Time

	mu        sync.Mutex
	usedCodes map[string]time.Time
}

func New(cfg Config) (*Server, error) {
	u, err := url.Parse(cfg.Resource)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, fmt.Errorf("resource must be an https URL")
	}
	if cfg.GoogleClientID == "" || cfg.GoogleClientSecret == "" {
		return nil, fmt.Errorf("google client ID and secret are required")
	}
	var emails []string
	for _, e := range cfg.AllowedEmails {
		if e = normalizeEmail(e); e != "" {
			emails = append(emails, e)
		}
	}
	if len(emails) == 0 {
		return nil, fmt.Errorf("no allowed emails")
	}
	sealer, err := newSealer(cfg.TokenKey, cfg.Resource)
	if err != nil {
		return nil, err
	}
	if cfg.StaticToken != "" && len(cfg.StaticToken) < minKeyLength {
		return nil, fmt.Errorf("static token is too short: need at least %d characters", minKeyLength)
	}
	if cfg.StaticToken != "" && cfg.StaticToken == cfg.TokenKey {
		return nil, fmt.Errorf("static token must differ from token key")
	}
	issuer := "https://" + u.Host
	return &Server{
		resource: cfg.Resource,
		issuer:   issuer,
		emails:   emails,
		sealer:   sealer,
		static:   cfg.StaticToken,
		clients:  newClientStore(ClaudeClientID),
		google: &googleLogin{
			clientID:     cfg.GoogleClientID,
			clientSecret: cfg.GoogleClientSecret,
			redirectURI:  issuer + callbackPath,
			authURL:      googleAuthURL,
			tokenURL:     googleTokenURL,
			http:         &http.Client{Timeout: 8 * time.Second},
			now:          time.Now,
		},
		now:       time.Now,
		usedCodes: map[string]time.Time{},
	}, nil
}

// Issuer: 認可サーバーの識別子。MCP 側のメタデータで案内する
func (s *Server) Issuer() string { return s.issuer }

// Routes: 認可サーバーのハンドラーを、パスごとに返す
func (s *Server) Routes() map[string]http.Handler {
	return map[string]http.Handler{
		"GET " + metadataPath:  http.HandlerFunc(s.handleMetadata),
		"GET " + authorizePath: http.HandlerFunc(s.handleAuthorize),
		"POST " + consentPath:  http.HandlerFunc(s.handleConsent),
		"GET " + callbackPath:  http.HandlerFunc(s.handleCallback),
		"POST " + tokenPath:    http.HandlerFunc(s.handleToken),
	}
}

// Verify: MCP エンドポイントに届いたアクセストークンを検証する (auth.TokenVerifier)
func (s *Server) Verify(_ context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
	if s.static != "" && subtle.ConstantTimeCompare([]byte(token), []byte(s.static)) == 1 {
		return &auth.TokenInfo{UserID: "static", Expiration: s.now().Add(accessTTL)}, nil
	}
	c, err := s.sealer.open(kindAccess, token)
	if err != nil || !s.emailAllowed(c.Email) {
		return nil, auth.ErrInvalidToken
	}
	return &auth.TokenInfo{UserID: c.Subject, Expiration: time.Unix(c.ExpiresAt, 0)}, nil
}

func (s *Server) handleMetadata(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                         s.issuer,
		"authorization_endpoint":                         s.issuer + authorizePath,
		"token_endpoint":                                 s.issuer + tokenPath,
		"response_types_supported":                       []string{"code"},
		"response_modes_supported":                       []string{"query"},
		"grant_types_supported":                          []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":               []string{"S256"},
		"token_endpoint_auth_methods_supported":          []string{"none"},
		"client_id_metadata_document_supported":          true,
		"authorization_response_iss_parameter_supported": true,
	})
}

// handleAuthorize: 認可リクエストを確かめて、同意画面を出す
func (s *Server) handleAuthorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	clientID, redirectURI, state := q.Get("client_id"), q.Get("redirect_uri"), q.Get("state")

	// クライアントと戻り先が確かめられるまでは、エラーでもリダイレクトしない (オープンリダイレクト対策)
	client, err := s.clients.get(r.Context(), clientID)
	if err != nil {
		log.Printf("[mcpauth] authorize: %s", err)
		s.errorPage(w, http.StatusBadRequest, "このクライアントは使えません。")
		return
	}
	if !slices.Contains(client.RedirectURIs, redirectURI) {
		s.errorPage(w, http.StatusBadRequest, "戻り先の URL が、クライアントの登録内容と一致しません。")
		return
	}
	if len(state) > maxStateBytes {
		s.errorPage(w, http.StatusBadRequest, "state が長すぎます。")
		return
	}

	switch {
	case q.Get("response_type") != "code":
		s.redirectError(w, r, redirectURI, state, "unsupported_response_type")
		return
	case q.Get("code_challenge_method") != "S256" || !codeChallengePattern.MatchString(q.Get("code_challenge")):
		s.redirectError(w, r, redirectURI, state, "invalid_request")
		return
	case !s.resourceMatches(q["resource"]):
		s.redirectError(w, r, redirectURI, state, "invalid_target")
		return
	}

	browser := base64.RawURLEncoding.EncodeToString(randomBytes(32))
	token, err := s.sealer.seal(kindConsent, claims{
		ClientID:      clientID,
		RedirectURI:   redirectURI,
		CodeChallenge: q.Get("code_challenge"),
		State:         state,
		BrowserHash:   s256(browser),
	}, s.now().Add(loginTTL))
	if err != nil {
		s.redirectError(w, r, redirectURI, state, "server_error")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: browserCookie, Value: browser, Path: "/", MaxAge: int(loginTTL.Seconds()),
		Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
	ru, _ := url.Parse(redirectURI)
	s.page(w, http.StatusOK, consentPage, map[string]string{
		"Client": client.ClientName, "Host": ru.Host, "Action": consentPath, "Token": token,
	})
}

// handleConsent: 同意を受けて、Google のログインに送る。
// 同意を挟まないと、Google にログイン済みの人がリンクを踏んだだけで連携が成立しうる (confused deputy)。
func (s *Server) handleConsent(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	c, err := s.sealer.open(kindConsent, r.PostFormValue("request"))
	if err != nil || browserValue(r, c) == "" {
		s.errorPage(w, http.StatusBadRequest, "期限が切れたか、別のブラウザで開かれました。最初からやり直してください。")
		return
	}
	if r.PostFormValue("action") != "allow" {
		s.redirectError(w, r, c.RedirectURI, c.State, "access_denied")
		return
	}
	state, err := s.sealer.seal(kindState, c, time.Unix(c.ExpiresAt, 0))
	if err != nil {
		s.redirectError(w, r, c.RedirectURI, c.State, "server_error")
		return
	}
	noStore(w)
	http.Redirect(w, r, s.google.loginURL(state, c.BrowserHash), http.StatusSeeOther)
}

// handleCallback: Google から戻ってきた人を確かめて、認可コードを発行する
func (s *Server) handleCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	c, err := s.sealer.open(kindState, q.Get("state"))
	browser := browserValue(r, c)
	if err != nil || browser == "" {
		s.errorPage(w, http.StatusBadRequest, "期限が切れたか、別のブラウザで開かれました。最初からやり直してください。")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: browserCookie, Path: "/", MaxAge: -1, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
	if q.Get("error") != "" || q.Get("code") == "" {
		s.redirectError(w, r, c.RedirectURI, c.State, "access_denied")
		return
	}

	user, err := s.google.exchange(r.Context(), q.Get("code"), browser)
	if err != nil {
		log.Printf("[mcpauth] google login failed: %s", err)
		s.redirectError(w, r, c.RedirectURI, c.State, "server_error")
		return
	}
	if !s.emailAllowed(user.Email) {
		log.Printf("[mcpauth] login rejected: account is not allowed")
		s.redirectError(w, r, c.RedirectURI, c.State, "access_denied")
		return
	}

	now := s.now()
	code, err := s.sealer.seal(kindCode, claims{
		ClientID:      c.ClientID,
		RedirectURI:   c.RedirectURI,
		CodeChallenge: c.CodeChallenge,
		Subject:       user.Subject,
		Email:         normalizeEmail(user.Email),
		AuthTime:      now.Unix(),
	}, now.Add(codeTTL))
	if err != nil {
		s.redirectError(w, r, c.RedirectURI, c.State, "server_error")
		return
	}
	s.redirect(w, r, c.RedirectURI, c.State, url.Values{"code": {code}})
}

// handleToken: 認可コードかリフレッシュトークンを、アクセストークンに引き換える
func (s *Server) handleToken(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	if err := r.ParseForm(); err != nil {
		tokenError(w, "invalid_request")
		return
	}
	f := r.PostForm
	if !s.resourceMatches(f["resource"]) {
		tokenError(w, "invalid_target")
		return
	}

	var c claims
	var err error
	switch f.Get("grant_type") {
	case "authorization_code":
		c, err = s.sealer.open(kindCode, f.Get("code"))
		if err != nil || c.ClientID != f.Get("client_id") || c.RedirectURI != f.Get("redirect_uri") ||
			!pkceMatches(c.CodeChallenge, f.Get("code_verifier")) || !s.useCode(c) {
			tokenError(w, "invalid_grant")
			return
		}
	case "refresh_token":
		c, err = s.sealer.open(kindRefresh, f.Get("refresh_token"))
		if err != nil || c.ClientID != f.Get("client_id") {
			tokenError(w, "invalid_grant")
			return
		}
	default:
		tokenError(w, "unsupported_grant_type")
		return
	}

	now := s.now()
	loginLimit := time.Unix(c.AuthTime, 0).Add(maxLoginAge)
	// 許可メールから外した人は、手元のトークンが残っていても更新させない
	if !s.emailAllowed(c.Email) || !now.Before(loginLimit) {
		tokenError(w, "invalid_grant")
		return
	}

	next := claims{ClientID: c.ClientID, Subject: c.Subject, Email: c.Email, AuthTime: c.AuthTime}
	access, err := s.sealer.seal(kindAccess, next, now.Add(accessTTL))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "server_error"})
		return
	}
	refreshExpiry := now.Add(refreshTTL)
	if loginLimit.Before(refreshExpiry) {
		refreshExpiry = loginLimit
	}
	refresh, err := s.sealer.seal(kindRefresh, next, refreshExpiry)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "server_error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token":  access,
		"token_type":    "Bearer",
		"expires_in":    int(accessTTL.Seconds()),
		"refresh_token": refresh,
	})
}

// useCode: 認可コードを使用済みにする。すでに使われていたら false
func (s *Server) useCode(c claims) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for id, until := range s.usedCodes {
		if !now.Before(until) {
			delete(s.usedCodes, id)
		}
	}
	if _, used := s.usedCodes[c.ID]; used {
		return false
	}
	s.usedCodes[c.ID] = time.Unix(c.ExpiresAt, 0)
	return true
}

func (s *Server) emailAllowed(email string) bool {
	return slices.Contains(s.emails, normalizeEmail(email))
}

// resourceMatches: resource は省略を許すが、指定するなら nyan の MCP でなければならない
func (s *Server) resourceMatches(resources []string) bool {
	for _, r := range resources {
		if r != s.resource {
			return false
		}
	}
	return true
}

// redirect: 確認済みの戻り先に、結果を付けて返す
func (s *Server) redirect(w http.ResponseWriter, r *http.Request, redirectURI, state string, params url.Values) {
	u, err := url.Parse(redirectURI)
	if err != nil {
		s.errorPage(w, http.StatusBadRequest, "戻り先の URL が不正です。")
		return
	}
	q := u.Query()
	for k, v := range params {
		q[k] = v
	}
	if state != "" {
		q.Set("state", state)
	}
	q.Set("iss", s.issuer)
	u.RawQuery = q.Encode()
	noStore(w)
	http.Redirect(w, r, u.String(), http.StatusSeeOther)
}

func (s *Server) redirectError(w http.ResponseWriter, r *http.Request, redirectURI, state, code string) {
	s.redirect(w, r, redirectURI, state, url.Values{"error": {code}})
}

var consentPage = template.Must(template.New("consent").Parse(pageHead + `
<h1>nyan との連携</h1>
<p><strong>{{.Client}}</strong> が、nyan として LINE にメッセージを送れるようになります。</p>
<p>許可すると <strong>{{.Host}}</strong> に戻ります。自分で連携を始めた覚えがなければ、拒否してください。</p>
<form method="post" action="{{.Action}}">
<input type="hidden" name="request" value="{{.Token}}">
<button name="action" value="allow">許可して Google でログイン</button>
<button name="action" value="deny">拒否</button>
</form>`))

var errorPageTemplate = template.Must(template.New("error").Parse(pageHead + `
<h1>連携できませんでした</h1>
<p>{{.Message}}</p>`))

const pageHead = `<!DOCTYPE html>
<html lang="ja"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>nyan</title>`

func (s *Server) page(w http.ResponseWriter, status int, t *template.Template, data any) {
	noStore(w)
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", "default-src 'none'; base-uri 'none'; frame-ancestors 'none'")
	h.Set("X-Frame-Options", "DENY")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	if err := t.Execute(w, data); err != nil {
		log.Printf("[mcpauth] render page: %s", err)
	}
}

func (s *Server) errorPage(w http.ResponseWriter, status int, message string) {
	s.page(w, status, errorPageTemplate, map[string]string{"Message": message})
}

func tokenError(w http.ResponseWriter, code string) {
	writeJSON(w, http.StatusBadRequest, map[string]string{"error": code})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	noStore(w)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}

func noStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
}

// browserValue: リクエストの Cookie が、認可を始めた時のものならその値を返す
func browserValue(r *http.Request, c claims) string {
	cookie, err := r.Cookie(browserCookie)
	if err != nil || c.BrowserHash == "" ||
		subtle.ConstantTimeCompare([]byte(s256(cookie.Value)), []byte(c.BrowserHash)) != 1 {
		return ""
	}
	return cookie.Value
}

func pkceMatches(challenge, verifier string) bool {
	return codeVerifierPattern.MatchString(verifier) &&
		subtle.ConstantTimeCompare([]byte(s256(verifier)), []byte(challenge)) == 1
}

func s256(v string) string {
	sum := sha256.Sum256([]byte(v))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	rand.Read(b)
	return b
}

func normalizeEmail(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}
