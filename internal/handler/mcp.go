package handler

import (
	"context"
	"fmt"
	"maps"
	"net/http"

	"github.com/commojun/nyanbot/internal/apps/nyanmcp"
	"github.com/commojun/nyanbot/internal/config"
	"github.com/commojun/nyanbot/internal/linebot"
	"github.com/commojun/nyanbot/internal/mcpauth"
)

// botSender: 同じプロセスの LineBot で直接送る nyanmcp.Sender
type botSender struct {
	bot *linebot.LineBot
}

func (s botSender) Send(ctx context.Context, roomKey, text string) error {
	return s.bot.TextMessageWithRoomKey(ctx, text, roomKey)
}

// newMCPRoutes: claude.ai などから使う MCP のハンドラーを作る。
// MCPPublicURL が未設定なら公開しない。設定が中途半端なら、認証の穴になりうるので起動を止める。
func newMCPRoutes(cfg config.Config, version string) (map[string]http.Handler, error) {
	if cfg.MCPPublicURL == "" {
		return nil, nil
	}

	authServer, err := mcpauth.New(mcpauth.Config{
		Resource:           cfg.MCPPublicURL,
		GoogleClientID:     cfg.MCPGoogleClientID,
		GoogleClientSecret: cfg.MCPGoogleClientSecret,
		AllowedEmails:      cfg.MCPAllowedEmails,
		TokenKey:           cfg.MCPTokenKey,
		StaticToken:        cfg.MCPStaticToken,
	})
	if err != nil {
		return nil, fmt.Errorf("mcp: %w", err)
	}
	bot, err := linebot.New(cfg)
	if err != nil {
		return nil, fmt.Errorf("mcp: %w", err)
	}
	server, err := nyanmcp.NewServer(botSender{bot}, cfg.MCPRooms, version)
	if err != nil {
		return nil, fmt.Errorf("mcp: %w", err)
	}
	routes, err := nyanmcp.NewHTTPRoutes(server, authServer.Verify, cfg.MCPPublicURL, authServer.Issuer())
	if err != nil {
		return nil, fmt.Errorf("mcp: %w", err)
	}
	maps.Copy(routes, authServer.Routes())
	return routes, nil
}
