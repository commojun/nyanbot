package mcpauth

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

const (
	testResource = "https://nyan.example.com/mcp"
	testCallback = "https://claude.ai/api/mcp/auth_callback"
	testVerifier = "0123456789012345678901234567890123456789012"
	testStatic   = "static-token-static-token-static-token"
)

// testEnv: 偽の claude.ai (メタデータ) と偽の Google を相手にした認可サーバー
type testEnv struct {
	t        *testing.T
	srv      *Server
	mux      *http.ServeMux
	clientID string
	// Google が返す ID トークンの中身
	idClaims map[string]any
	// ID トークンの署名に使う鍵。公開鍵は最初の鍵のものを配る
	signKey *rsa.PrivateKey
	// Google に届いた code_verifier
	googleVerifier string
	now            time.Time
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	e := &testEnv{t: t, now: time.Now()}
	e.idClaims = map[string]any{
		"iss": "https://accounts.google.com", "aud": "cid", "sub": "42",
		"exp": e.now.Add(time.Hour).Unix(), "email": "Me@example.com", "email_verified": true,
	}

	var clientSrv *httptest.Server
	clientSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"client_id":%q,"client_name":"Claude","redirect_uris":[%q],"token_endpoint_auth_method":"none"}`, clientSrv.URL, testCallback)
	}))
	t.Cleanup(clientSrv.Close)
	e.clientID = clientSrv.URL

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	e.signKey = key
	google := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/certs" {
			fmt.Fprintf(w, `{"keys":[{"kty":"RSA","alg":"RS256","use":"sig","kid":"k","n":%q,"e":"AQAB"}]}`,
				base64.RawURLEncoding.EncodeToString(key.N.Bytes()))
			return
		}
		if r.PostFormValue("client_secret") != "secret" || r.PostFormValue("code") != "gcode" {
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"error":"invalid_grant"}`)
			return
		}
		e.googleVerifier = r.PostFormValue("code_verifier")
		// 本物と同じく、ログインごとの nonce を入れる (idClaims に nonce があれば、そちらで上書きする)
		claims := map[string]any{"nonce": s256(e.googleVerifier)}
		maps.Copy(claims, e.idClaims)
		fmt.Fprintf(w, `{"access_token":"unused","token_type":"Bearer","id_token":%q}`, signIDToken(t, e.signKey, claims))
	}))
	t.Cleanup(google.Close)

	srv, err := New(Config{
		Resource: testResource, GoogleClientID: "cid", GoogleClientSecret: "secret",
		AllowedEmails: []string{" me@example.com "}, TokenKey: strings.Repeat("k", 32), StaticToken: testStatic,
	})
	if err != nil {
		t.Fatal(err)
	}
	clock := func() time.Time { return e.now }
	srv.clients = newClientStore(e.clientID)
	srv.google = newGoogleLogin("cid", "secret", srv.Issuer()+callbackPath, googleEndpoints{
		authURL: defaultGoogleEndpoints.authURL, tokenURL: google.URL + "/token", jwksURL: google.URL + "/certs",
	}, clock)
	srv.now, srv.sealer.now = clock, clock
	e.srv = srv
	e.mux = http.NewServeMux()
	for p, h := range srv.Routes() {
		e.mux.Handle(p, h)
	}
	return e
}

func signIDToken(t *testing.T, key *rsa.PrivateKey, claims map[string]any) string {
	t.Helper()
	payload, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	enc := base64.RawURLEncoding
	signed := enc.EncodeToString([]byte(`{"alg":"RS256","kid":"k"}`)) + "." + enc.EncodeToString(payload)
	sum := sha256.Sum256([]byte(signed))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	return signed + "." + enc.EncodeToString(sig)
}

func (e *testEnv) do(req *http.Request) *http.Response {
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	return rec.Result()
}

func (e *testEnv) authorize(change func(url.Values)) *http.Response {
	q := url.Values{
		"response_type": {"code"}, "client_id": {e.clientID}, "redirect_uri": {testCallback}, "state": {"st"},
		"code_challenge": {s256(testVerifier)}, "code_challenge_method": {"S256"}, "resource": {testResource},
	}
	if change != nil {
		change(q)
	}
	return e.do(httptest.NewRequest(http.MethodGet, authorizePath+"?"+q.Encode(), nil))
}

var requestField = regexp.MustCompile(`name="request" value="([^"]+)"`)

func (e *testEnv) post(path string, form url.Values, cookies ...*http.Cookie) *http.Response {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, c := range cookies {
		req.AddCookie(c)
	}
	return e.do(req)
}

func location(t *testing.T, res *http.Response) *url.URL {
	t.Helper()
	u, err := res.Location()
	if err != nil {
		t.Fatalf("status %d: %v", res.StatusCode, err)
	}
	return u
}

// toGoogle: 同意まで進めて、Google に渡された state と Cookie を返す
func (e *testEnv) toGoogle() (state string, cookie *http.Cookie) {
	e.t.Helper()
	res := e.authorize(nil)
	body, _ := io.ReadAll(res.Body)
	m := requestField.FindSubmatch(body)
	if res.StatusCode != http.StatusOK || m == nil {
		e.t.Fatalf("authorize: status %d, body %s", res.StatusCode, body)
	}
	cookie = res.Cookies()[0]
	u := location(e.t, e.post(consentPath, url.Values{"request": {string(m[1])}, "action": {"allow"}}, cookie))
	if u.Host != "accounts.google.com" || u.Query().Get("code_challenge") != s256(cookie.Value) || u.Query().Get("nonce") == "" {
		e.t.Fatalf("google URL = %s", u)
	}
	return u.Query().Get("state"), cookie
}

func (e *testEnv) callback(state string, cookies ...*http.Cookie) *http.Response {
	req := httptest.NewRequest(http.MethodGet, callbackPath+"?"+url.Values{"code": {"gcode"}, "state": {state}}.Encode(), nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	return e.do(req)
}

func (e *testEnv) code() string {
	e.t.Helper()
	state, cookie := e.toGoogle()
	u := location(e.t, e.callback(state, cookie))
	q := u.Query()
	if !strings.HasPrefix(u.String(), testCallback) || q.Get("state") != "st" || q.Get("iss") != "https://nyan.example.com" || q.Get("code") == "" {
		e.t.Fatalf("redirect = %s", u)
	}
	return q.Get("code")
}

type tokenResponse struct {
	Access  string `json:"access_token"`
	Refresh string `json:"refresh_token"`
	Error   string `json:"error"`
}

func (e *testEnv) token(form url.Values) (int, tokenResponse) {
	e.t.Helper()
	res := e.post(tokenPath, form)
	var body tokenResponse
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		e.t.Fatal(err)
	}
	return res.StatusCode, body
}

func (e *testEnv) codeForm(code string) url.Values {
	return url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "client_id": {e.clientID},
		"redirect_uri": {testCallback}, "code_verifier": {testVerifier}, "resource": {testResource},
	}
}

func (e *testEnv) refreshForm(token string) url.Values {
	return url.Values{"grant_type": {"refresh_token"}, "refresh_token": {token}, "client_id": {e.clientID}}
}

func (e *testEnv) verifies(token string) bool {
	_, err := e.srv.Verify(e.t.Context(), token, nil)
	return err == nil
}

func TestFlow(t *testing.T) {
	e := newTestEnv(t)
	code := e.code()
	if s256(e.googleVerifier) == "" || len(e.googleVerifier) != 43 {
		t.Errorf("google code_verifier = %q", e.googleVerifier)
	}
	status, tok := e.token(e.codeForm(code))
	if status != http.StatusOK || !e.verifies(tok.Access) {
		t.Fatalf("token: status %d, %+v", status, tok)
	}
	// 用途の違うトークンは、アクセストークンとして使えない
	if e.verifies(tok.Refresh) || e.verifies(code) {
		t.Error("refresh token or code must not work as access token")
	}
	if status, body := e.token(e.refreshForm(tok.Access)); status != http.StatusBadRequest || body.Error != "invalid_grant" {
		t.Errorf("access token as refresh token: %d %+v", status, body)
	}
	// コードは1回だけ
	if status, body := e.token(e.codeForm(code)); status != http.StatusBadRequest || body.Error != "invalid_grant" {
		t.Errorf("code reuse: %d %+v", status, body)
	}

	// 期限が切れても、更新すれば使える
	e.now = e.now.Add(accessTTL + time.Second)
	if e.verifies(tok.Access) {
		t.Error("expired access token must be rejected")
	}
	status, next := e.token(e.refreshForm(tok.Refresh))
	if status != http.StatusOK || !e.verifies(next.Access) || next.Refresh == tok.Refresh {
		t.Fatalf("refresh: status %d", status)
	}
	// 許可から外すと、発行済みのトークンも効かなくなる
	e.srv.emails = []string{"someone@example.com"}
	if e.verifies(next.Access) {
		t.Error("access token of removed account must be rejected")
	}
	if status, body := e.token(e.refreshForm(next.Refresh)); status != http.StatusBadRequest || body.Error != "invalid_grant" {
		t.Errorf("refresh of removed account: %d %+v", status, body)
	}
}

func TestRefresh_Expiry(t *testing.T) {
	e := newTestEnv(t)
	_, tok := e.token(e.codeForm(e.code()))
	start := e.now
	for e.now.Sub(start) < maxLoginAge-24*time.Hour {
		status, next := e.token(e.refreshForm(tok.Refresh))
		if status != http.StatusOK {
			t.Fatalf("refresh failed after %s", e.now.Sub(start))
		}
		tok = next
		e.now = e.now.Add(20 * 24 * time.Hour)
	}
	e.now = start.Add(maxLoginAge)
	if status, _ := e.token(e.refreshForm(tok.Refresh)); status != http.StatusBadRequest {
		t.Error("refresh past maxLoginAge must be rejected")
	}
}

func TestAuthorize_Rejects(t *testing.T) {
	e := newTestEnv(t)
	// 確かめられない相手には、リダイレクトしない
	for name, change := range map[string]func(url.Values){
		"許可していないクライアント": func(q url.Values) { q.Set("client_id", "https://evil.example.com/client") },
		"登録にない戻り先":      func(q url.Values) { q.Set("redirect_uri", testCallback+"/evil") },
	} {
		if res := e.authorize(change); res.StatusCode != http.StatusBadRequest || res.Header.Get("Location") != "" {
			t.Errorf("%s: status %d, location %q", name, res.StatusCode, res.Header.Get("Location"))
		}
	}
	for want, change := range map[string]func(url.Values){
		"unsupported_response_type": func(q url.Values) { q.Set("response_type", "token") },
		"invalid_request":           func(q url.Values) { q.Set("code_challenge_method", "plain") },
		"invalid_target":            func(q url.Values) { q.Set("resource", "https://other.example.com/mcp") },
	} {
		if got := location(t, e.authorize(change)).Query().Get("error"); got != want {
			t.Errorf("error = %q, want %q", got, want)
		}
	}
	noPKCE := e.authorize(func(q url.Values) { q.Del("code_challenge") })
	if got := location(t, noPKCE).Query().Get("error"); got != "invalid_request" {
		t.Errorf("no PKCE: error = %q", got)
	}
}

func TestConsent(t *testing.T) {
	e := newTestEnv(t)
	res := e.authorize(nil)
	body, _ := io.ReadAll(res.Body)
	if !strings.Contains(string(body), "claude.ai") || res.Header.Get("X-Frame-Options") != "DENY" {
		t.Error("consent page must show the redirect host and refuse framing")
	}
	form := url.Values{"request": {string(requestField.FindSubmatch(body)[1])}, "action": {"deny"}}
	if got := e.post(consentPath, form); got.StatusCode != http.StatusBadRequest {
		t.Errorf("without cookie: status %d", got.StatusCode)
	}
	if got := location(t, e.post(consentPath, form, res.Cookies()[0])).Query().Get("error"); got != "access_denied" {
		t.Errorf("deny: error = %q", got)
	}
}

func TestCallback_Rejects(t *testing.T) {
	e := newTestEnv(t)
	state, cookie := e.toGoogle()
	other := &http.Cookie{Name: browserCookie, Value: "other"}
	for name, res := range map[string]*http.Response{
		"Cookie なし": e.callback(state),
		"別のブラウザ":    e.callback(state, other),
		"壊れた state": e.callback(state+"x", cookie),
		"空の state":  e.callback("", cookie),
	} {
		if res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: status %d", name, res.StatusCode)
		}
	}
	for name, change := range map[string]map[string]any{
		"nonce 不一致":    {"nonce": "other"},
		"許可外のアカウント":    {"email": "you@example.com"},
		"未確認のメール":      {"email_verified": false},
		"他クライアント向け":    {"aud": "other"},
		"Google 以外の発行": {"iss": "https://evil.example.com"},
		"期限切れ":         {"exp": e.now.Add(-time.Minute).Unix()},
	} {
		t.Run(name, func(t *testing.T) {
			e := newTestEnv(t)
			for k, v := range change {
				e.idClaims[k] = v
			}
			state, cookie := e.toGoogle()
			q := location(t, e.callback(state, cookie)).Query()
			if q.Get("code") != "" || q.Get("error") == "" {
				t.Errorf("redirect query = %v", q)
			}
		})
	}
}

func TestCallback_RejectsForgedSignature(t *testing.T) {
	e := newTestEnv(t)
	other, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	e.signKey = other
	state, cookie := e.toGoogle()
	if q := location(t, e.callback(state, cookie)).Query(); q.Get("code") != "" || q.Get("error") == "" {
		t.Errorf("redirect query = %v", q)
	}
}

func TestToken_Rejects(t *testing.T) {
	e := newTestEnv(t)
	for name, change := range map[string]func(url.Values){
		"verifier 不一致": func(f url.Values) { f.Set("code_verifier", strings.Repeat("x", 43)) },
		"verifier なし":  func(f url.Values) { f.Del("code_verifier") },
		"別のクライアント":     func(f url.Values) { f.Set("client_id", "other") },
		"別の戻り先":        func(f url.Values) { f.Set("redirect_uri", "https://evil.example.com") },
		"別の resource":  func(f url.Values) { f.Set("resource", "https://other.example.com/mcp") },
		"壊れたコード":       func(f url.Values) { f.Set("code", "broken") },
		"未対応の grant":   func(f url.Values) { f.Set("grant_type", "client_credentials") },
	} {
		form := e.codeForm(e.code())
		change(form)
		if status, body := e.token(form); status != http.StatusBadRequest || body.Access != "" || body.Error == "" {
			t.Errorf("%s: %d %+v", name, status, body)
		}
	}
	form := e.codeForm(e.code())
	e.now = e.now.Add(codeTTL)
	if status, _ := e.token(form); status != http.StatusBadRequest {
		t.Error("expired code must be rejected")
	}
}

func TestStaticToken(t *testing.T) {
	e := newTestEnv(t)
	if !e.verifies(testStatic) || e.verifies(testStatic+"x") || e.verifies("") {
		t.Error("only the exact static token must be accepted")
	}
	e.srv.static = ""
	if e.verifies(testStatic) || e.verifies("") {
		t.Error("static token must be disabled when empty")
	}
}

func TestClientStore_RejectsBadMetadata(t *testing.T) {
	var body string
	var status int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", "http://127.0.0.1:1/")
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	defer srv.Close()
	good := fmt.Sprintf(`{"client_id":%q,"redirect_uris":["https://a"],"token_endpoint_auth_method":"none"}`, srv.URL)
	cases := []struct {
		name   string
		status int
		body   string
		ok     bool
	}{
		{"正常", 200, good, true},
		{"リダイレクト", 302, good, false},
		{"client_id 不一致", 200, strings.Replace(good, srv.URL, "https://other", 1), false},
		{"公開クライアントでない", 200, strings.Replace(good, "none", "private_key_jwt", 1), false},
		{"JSON でない", 200, "<html>", false},
	}
	for _, c := range cases {
		status, body = c.status, c.body
		if _, err := newClientStore(srv.URL).get(t.Context(), srv.URL); (err == nil) != c.ok {
			t.Errorf("%s: err = %v", c.name, err)
		}
	}
}

func TestMetadata(t *testing.T) {
	e := newTestEnv(t)
	res := e.do(httptest.NewRequest(http.MethodGet, metadataPath, nil))
	var m map[string]any
	if err := json.NewDecoder(res.Body).Decode(&m); err != nil {
		t.Fatal(err)
	}
	if m["issuer"] != e.srv.Issuer() || m["client_id_metadata_document_supported"] != true ||
		fmt.Sprint(m["token_endpoint_auth_methods_supported"]) != "[none]" || fmt.Sprint(m["code_challenge_methods_supported"]) != "[S256]" {
		t.Errorf("metadata = %v", m)
	}
}
