package nyanmcp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const testPublicURL = "https://nyan.example.com/mcp"

type recordingSender struct{ sent []string }

func (s *recordingSender) Send(_ context.Context, room, text string) error {
	s.sent = append(s.sent, room+":"+text)
	return nil
}

type bearerTransport struct{ token string }

func (b bearerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(req)
}

// newTestHTTP: 偽の tokeninfo と、それで検証する MCP サーバーを立てる。calls は tokeninfo が呼ばれた回数
func newTestHTTP(t *testing.T) (srv *httptest.Server, sender *recordingSender, calls *atomic.Int32) {
	t.Helper()
	calls = &atomic.Int32{}
	future := time.Now().Add(time.Hour).Unix()
	past := time.Now().Add(-time.Minute).Unix()
	body := func(aud, email, verified string, exp int64) string {
		return fmt.Sprintf(`{"aud":%q,"sub":"1","email":%q,"email_verified":%q,"exp":"%d","scope":"openid https://www.googleapis.com/auth/userinfo.email"}`, aud, email, verified, exp)
	}
	tokens := map[string]string{
		"good":       body("cid", "Me@example.com", "true", future),
		"other-aud":  body("other", "me@example.com", "true", future),
		"other-user": body("cid", "you@example.com", "true", future),
		"unverified": body("cid", "me@example.com", "false", future),
		"expired":    body("cid", "me@example.com", "true", past),
		"no-email":   fmt.Sprintf(`{"aud":"cid","sub":"1","exp":"%d"}`, future),
	}
	google := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.RawQuery != "" {
			t.Errorf("token leaked into query: %s", r.URL.RawQuery)
		}
		token := r.PostFormValue("access_token")
		if token == "google-down" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		res, ok := tokens[token]
		if !ok {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		io.WriteString(w, res)
	}))
	t.Cleanup(google.Close)

	verifier, err := NewGoogleVerifier("cid", []string{" me@example.com "})
	if err != nil {
		t.Fatal(err)
	}
	verifier.url = google.URL

	sender = &recordingSender{}
	server, err := NewServer(sender, []string{"main"}, "test")
	if err != nil {
		t.Fatal(err)
	}
	routes, err := NewHTTPRoutes(server, verifier.Verify, testPublicURL)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	for path, h := range routes {
		mux.Handle(path, h)
	}
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, sender, calls
}

func TestHTTP_Rejects(t *testing.T) {
	srv, sender, _ := newTestHTTP(t)
	cases := map[string]int{
		"":            http.StatusUnauthorized,
		"unknown":     http.StatusUnauthorized,
		"other-aud":   http.StatusUnauthorized,
		"other-user":  http.StatusUnauthorized,
		"unverified":  http.StatusUnauthorized,
		"expired":     http.StatusUnauthorized,
		"no-email":    http.StatusUnauthorized,
		"google-down": http.StatusInternalServerError,
	}
	for token, want := range cases {
		t.Run("token="+token, func(t *testing.T) {
			req, _ := http.NewRequest(http.MethodPost, srv.URL+HTTPPath, strings.NewReader(
				`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"say","arguments":{"room":"main","text":"hi"}}}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
			if token != "" {
				req.Header.Set("Authorization", "Bearer "+token)
			}
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			if res.StatusCode != want {
				t.Errorf("status = %d, want %d", res.StatusCode, want)
			}
			challenge := res.Header.Get("WWW-Authenticate")
			wantMeta := `resource_metadata="https://nyan.example.com/.well-known/oauth-protected-resource/mcp"`
			if want == http.StatusUnauthorized && !strings.Contains(challenge, wantMeta) {
				t.Errorf("WWW-Authenticate = %q, want to contain %q", challenge, wantMeta)
			}
		})
	}
	if len(sender.sent) != 0 {
		t.Errorf("sent = %v, want none", sender.sent)
	}
}

func TestHTTP_SayWithValidToken(t *testing.T) {
	srv, sender, calls := newTestHTTP(t)
	ctx := context.Background()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:   srv.URL + HTTPPath,
		HTTPClient: &http.Client{Transport: bearerTransport{"good"}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "say", Arguments: map[string]any{"room": "main", "text": "hi"}})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError || len(sender.sent) != 1 || sender.sent[0] != "main:hi" {
		t.Errorf("isError = %t, sent = %v", res.IsError, sender.sent)
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("tokeninfo calls = %d, want 1 (cached)", n)
	}
}

func TestHTTP_Metadata(t *testing.T) {
	srv, _, _ := newTestHTTP(t)
	for _, path := range []string{resourceMetadataPath, resourceMetadataPath + HTTPPath} {
		res, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			Resource string   `json:"resource"`
			Servers  []string `json:"authorization_servers"`
		}
		err = json.NewDecoder(res.Body).Decode(&got)
		res.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if got.Resource != testPublicURL || len(got.Servers) != 1 || got.Servers[0] != GoogleIssuer {
			t.Errorf("%s: metadata = %+v", path, got)
		}
	}
}

func TestHTTP_InvalidSettings(t *testing.T) {
	if _, err := NewGoogleVerifier("", []string{"me@example.com"}); err == nil {
		t.Error("empty client ID should be an error")
	}
	if _, err := NewGoogleVerifier("cid", []string{" "}); err == nil {
		t.Error("empty emails should be an error")
	}
	for _, u := range []string{"http://nyan.example.com/mcp", "https://nyan.example.com", "https://nyan.example.com/mcp/", "https:///mcp"} {
		if _, err := NewHTTPRoutes(nil, nil, u); err == nil {
			t.Errorf("%q should be an error", u)
		}
	}
}
