package nyanmcp

import (
	"fmt"
	"net/http"
	"net/url"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
)

const (
	// HTTPPath: MCP のエンドポイント
	HTTPPath = "/mcp"

	resourceMetadataPath = "/.well-known/oauth-protected-resource"

	maxHTTPBodySize = 64 * 1024
)

// NewHTTPRoutes: MCP を HTTP で公開するためのハンドラーを、パスごとに返す。
//
// publicURL は、クライアントに登録する URL そのもの (https://<host>/mcp)。
// クライアントは、メタデータの resource が登録した URL と一致するかを確かめる。
func NewHTTPRoutes(server *mcp.Server, verifier auth.TokenVerifier, publicURL string) (map[string]http.Handler, error) {
	u, err := url.Parse(publicURL)
	if err != nil {
		return nil, fmt.Errorf("invalid MCP public URL: %w", err)
	}
	if u.Scheme != "https" || u.Host == "" || u.Path != HTTPPath || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return nil, fmt.Errorf("MCP public URL must look like https://<host>%s", HTTPPath)
	}
	metadataPath := resourceMetadataPath + HTTPPath

	metadata := auth.ProtectedResourceMetadataHandler(&oauthex.ProtectedResourceMetadata{
		Resource:               publicURL,
		AuthorizationServers:   []string{GoogleIssuer},
		ScopesSupported:        []string{"openid", "email"},
		BearerMethodsSupported: []string{"header"},
		ResourceName:           "nyan",
	})

	// レプリカが複数でも動くよう、セッションを持たない。
	handler := mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{
			Stateless:           true,
			JSONResponse:        true,
			MaxRequestBodyBytes: maxHTTPBodySize,
		},
	)
	// Scopes は指定しない。Google は email を userinfo.email という別名で返すので、文字列の比較では一致しない。
	// 必要なのは email が取れることだけで、それは verifier が確かめている。
	protected := auth.RequireBearerToken(verifier, &auth.RequireBearerTokenOptions{
		ResourceMetadataURL: "https://" + u.Host + metadataPath,
	})(handler)

	return map[string]http.Handler{
		HTTPPath:             protected,
		metadataPath:         metadata,
		resourceMetadataPath: metadata,
	}, nil
}
