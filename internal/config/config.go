package config

type Config struct {
	ServerPort               int    `default:"8999" env:"NYAN_SERVER_PORT" help:"Server port"`
	ChannelSecret            string `required:"" env:"NYAN_CHANNEL_SECRET" help:"LINE channel secret"`
	ChannelAccessToken       string `required:"" env:"NYAN_ACCESS_TOKEN" help:"LINE access token"`
	DefaultRoomID            string `env:"NYAN_DEFAULT_ROOM_ID" help:"Default LINE room ID"`
	MessageToken             string `env:"NYAN_MESSAGE_TOKEN" help:"Message API auth token"`
	GoogleClientEmail        string `required:"" env:"NYAN_GOOGLE_CLIENT_EMAIL" help:"Google client email"`
	GooglePrivateKey         string `required:"" env:"NYAN_GOOGLE_PRIVATE_KEY" help:"Google private key"`
	GooglePrivateKeyID       string `env:"NYAN_GOOGLE_PRIVATE_KEY_ID" help:"Google private key ID"`
	GoogleTokenURL           string `env:"NYAN_GOOGLE_TOKEN_URL" help:"Google token URL"`
	SheetID                  string `required:"" env:"NYAN_SHEET_ID" help:"Google Sheet ID"`
	AlarmBaseMinuteDuration  int    `default:"1" env:"NYAN_ALARM_BASE_MINUTE_DURATION" help:"Alarm base minute duration (cron interval)"`

	// MCP の HTTP 公開 (server のみ)。MCPPublicURL が空なら公開しない
	MCPPublicURL      string   `name:"mcp-public-url" env:"NYAN_MCP_PUBLIC_URL" help:"Public URL of the MCP endpoint (https://<host>/mcp). MCP over HTTP is disabled if empty"`
	MCPGoogleClientID string   `name:"mcp-google-client-id" env:"NYAN_MCP_GOOGLE_CLIENT_ID" help:"Google OAuth client ID that access tokens must be issued for"`
	MCPAllowedEmails  []string `name:"mcp-allowed-emails" env:"NYAN_MCP_ALLOWED_EMAILS" sep:"," help:"Google accounts allowed to use MCP over HTTP (comma separated)"`
	MCPRooms          []string `name:"mcp-rooms" env:"NYAN_MCP_ROOMS" sep:"," help:"Room keys the say tool may send to (comma separated)"`
}
