package nyanmcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	testPublicURL = "https://nyan.example.com/mcp"
	testIssuer    = "https://nyan.example.com"
)

type bearerTransport struct{ token string }

func (b bearerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(req)
}

// newTestHTTP: "good" というトークンだけを通す MCP サーバーを立てる
func newTestHTTP(t *testing.T) (*httptest.Server, *mockSender) {
	t.Helper()
	verify := func(_ context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
		if token != "good" {
			return nil, auth.ErrInvalidToken
		}
		return &auth.TokenInfo{UserID: "1", Expiration: time.Now().Add(time.Hour)}, nil
	}
	sender := &mockSender{}
	server, err := NewServer(sender, []string{"main"}, "test")
	if err != nil {
		t.Fatal(err)
	}
	routes, err := NewHTTPRoutes(server, verify, testPublicURL, testIssuer)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	for path, h := range routes {
		mux.Handle(path, h)
	}
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, sender
}

func TestHTTP_RejectsWithoutValidToken(t *testing.T) {
	srv, sender := newTestHTTP(t)
	for _, token := range []string{"", "bad"} {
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
		res.Body.Close()
		if res.StatusCode != http.StatusUnauthorized {
			t.Errorf("token %q: status = %d, want 401", token, res.StatusCode)
		}
		want := `resource_metadata="https://nyan.example.com/.well-known/oauth-protected-resource/mcp"`
		if got := res.Header.Get("WWW-Authenticate"); !strings.Contains(got, want) {
			t.Errorf("WWW-Authenticate = %q, want to contain %q", got, want)
		}
	}
	if len(sender.sent) != 0 {
		t.Errorf("sent = %v, want none", sender.sent)
	}
}

func TestHTTP_SayWithValidToken(t *testing.T) {
	srv, sender := newTestHTTP(t)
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
	if res.IsError || len(sender.sent) != 1 || sender.sent[0] != (sent{"main", "hi"}) {
		t.Errorf("isError = %t, sent = %v", res.IsError, sender.sent)
	}
}

func TestHTTP_Metadata(t *testing.T) {
	srv, _ := newTestHTTP(t)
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
		if got.Resource != testPublicURL || len(got.Servers) != 1 || got.Servers[0] != testIssuer {
			t.Errorf("%s: metadata = %+v", path, got)
		}
	}
}

func TestHTTP_InvalidSettings(t *testing.T) {
	for _, u := range []string{"http://nyan.example.com/mcp", "https://nyan.example.com", "https://nyan.example.com/mcp/", "https:///mcp"} {
		if _, err := NewHTTPRoutes(nil, nil, u, testIssuer); err == nil {
			t.Errorf("%q should be an error", u)
		}
	}
}
