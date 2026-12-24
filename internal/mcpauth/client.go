package mcpauth

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"
)

// ClaudeClientID: claude.ai (Web、デスクトップ、スマホ) の Client ID Metadata Document
const ClaudeClientID = "https://claude.ai/oauth/mcp-oauth-client-metadata"

const (
	clientCacheTTL    = time.Hour
	maxClientDocBytes = 64 * 1024
)

// clientDoc: Client ID Metadata Document のうち、使う項目
type clientDoc struct {
	ClientID                string   `json:"client_id"`
	ClientName              string   `json:"client_name"`
	RedirectURIs            []string `json:"redirect_uris"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
}

// clientStore: client_id の URL からクライアントの情報を取る。
//
// CIMD では client_id に任意の URL を書けるため、そのまま取りに行くと
// 内部ネットワークへのリクエストを踏み台にされる (SSRF)。許可した URL だけを取得する。
type clientStore struct {
	allowed map[string]bool
	http    *http.Client
	now     func() time.Time

	mu    sync.Mutex
	cache map[string]cachedClient
}

type cachedClient struct {
	doc   *clientDoc
	until time.Time
}

func newClientStore(allowed ...string) *clientStore {
	s := &clientStore{
		allowed: map[string]bool{},
		http: &http.Client{
			Timeout: 5 * time.Second,
			// 許可した URL の外へ連れ出されないよう、リダイレクトは追わない
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		now:   time.Now,
		cache: map[string]cachedClient{},
	}
	for _, id := range allowed {
		s.allowed[id] = true
	}
	return s
}

func (s *clientStore) get(ctx context.Context, clientID string) (*clientDoc, error) {
	if !s.allowed[clientID] {
		return nil, fmt.Errorf("client is not allowed")
	}
	s.mu.Lock()
	c, ok := s.cache[clientID]
	s.mu.Unlock()
	if ok && s.now().Before(c.until) {
		return c.doc, nil
	}

	doc, err := s.fetch(ctx, clientID)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.cache[clientID] = cachedClient{doc: doc, until: s.now().Add(clientCacheTTL)}
	s.mu.Unlock()
	return doc, nil
}

func (s *clientStore) fetch(ctx context.Context, clientID string) (*clientDoc, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, clientID, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	res, err := s.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch client metadata: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch client metadata: status %d", res.StatusCode)
	}
	var doc clientDoc
	if err := json.NewDecoder(io.LimitReader(res.Body, maxClientDocBytes)).Decode(&doc); err != nil {
		return nil, fmt.Errorf("parse client metadata: %w", err)
	}
	if doc.ClientID != clientID {
		return nil, fmt.Errorf("client metadata has a different client_id")
	}
	if doc.TokenEndpointAuthMethod != "none" {
		return nil, fmt.Errorf("client is not a public client")
	}
	if len(doc.RedirectURIs) == 0 {
		return nil, fmt.Errorf("client metadata has no redirect_uris")
	}
	return &doc, nil
}
