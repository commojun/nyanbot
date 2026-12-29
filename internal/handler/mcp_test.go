package handler

import (
	"strings"
	"testing"

	"github.com/commojun/nyanbot/internal/config"
)

func TestNewMCPRoutes(t *testing.T) {
	full := config.Config{
		ChannelAccessToken:    "x",
		MCPPublicURL:          "https://nyan.example.com/mcp",
		MCPGoogleClientID:     "cid",
		MCPGoogleClientSecret: "secret",
		MCPTokenKey:           strings.Repeat("k", 32),
		MCPAllowedEmails:      []string{"me@example.com"},
		MCPRooms:              []string{"main"},
	}
	if routes, err := newMCPRoutes(full, "test"); err != nil || routes["/mcp"] == nil || routes["POST /oauth2/token"] == nil {
		t.Errorf("full config: routes = %v, err = %v", routes, err)
	}

	disabled := full
	disabled.MCPPublicURL = ""
	if routes, err := newMCPRoutes(disabled, "test"); err != nil || len(routes) != 0 {
		t.Errorf("disabled: routes = %v, err = %v", routes, err)
	}

	noClient, noSecret, noKey, shortStatic, noEmails, noRooms := full, full, full, full, full, full
	noSecret.MCPGoogleClientSecret = ""
	noKey.MCPTokenKey = ""
	shortStatic.MCPStaticToken = "short"
	noClient.MCPGoogleClientID = ""
	noEmails.MCPAllowedEmails = nil
	noRooms.MCPRooms = nil
	for name, cfg := range map[string]config.Config{"client ID": noClient, "client secret": noSecret, "token key": noKey, "static token (short)": shortStatic, "emails": noEmails, "rooms": noRooms} {
		if _, err := newMCPRoutes(cfg, "test"); err == nil {
			t.Errorf("invalid %s should be an error", name)
		}
	}
}
