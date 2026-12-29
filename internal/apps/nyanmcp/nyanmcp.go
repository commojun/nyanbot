// Package nyanmcp: nyan を MCP サーバーとして公開する。
//
// claude.ai や Claude Code などの MCP クライアントから、nyan に LINE でしゃべらせるためのもの。
// nyan server の /mcp で動き、利用者は internal/mcpauth で絞る。
package nyanmcp

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// maxTextLength: LINE のテキストメッセージの上限 (5000文字)
const maxTextLength = 5000

// Sender: ルームキーを指定して LINE にテキストを送る
type Sender interface {
	Send(ctx context.Context, roomKey, text string) error
}

type sayArgs struct {
	Room string `json:"room" jsonschema:"送り先のルームキー"`
	Text string `json:"text" jsonschema:"送るテキスト。LINE にそのまま表示される"`
}

// NewServer: say ツールを持つ MCP サーバーを作る。
// rooms は送信を許可するルームキーで、ツールの選択肢 (enum) にもなる。
func NewServer(sender Sender, rooms []string, version string) (*mcp.Server, error) {
	rooms = normalizeRooms(rooms)
	if len(rooms) == 0 {
		return nil, fmt.Errorf("no allowed rooms")
	}

	schema, err := jsonschema.For[sayArgs](nil)
	if err != nil {
		return nil, fmt.Errorf("build say schema: %w", err)
	}
	roomEnum := make([]any, len(rooms))
	for i, r := range rooms {
		roomEnum[i] = r
	}
	schema.Properties["room"].Enum = roomEnum

	server := mcp.NewServer(&mcp.Implementation{Name: "nyan", Version: version}, nil)
	server.AddReceivingMiddleware(logToolCalls)
	mcp.AddTool(server, &mcp.Tool{
		Name: "say",
		Description: "nyan (LINE ボット) として、指定したルームにテキストを送る。" +
			"作業の完了や、相手に知らせたいことがある時に使う。" +
			"LINE の Push 通知になり、送れる数に月ごとの上限があるので、必要な時だけ短く送ること。",
		InputSchema: schema,
		// クライアントが、確認なしで呼んでよいツールかを決める手がかりになる
		Annotations: &mcp.ToolAnnotations{
			Title:           "LINE にメッセージを送る",
			ReadOnlyHint:    false,
			DestructiveHint: new(false),
			IdempotentHint:  false, // 呼ぶたびに通知が飛ぶ
			OpenWorldHint:   new(true),
		},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args sayArgs) (*mcp.CallToolResult, any, error) {
		if !slices.Contains(rooms, args.Room) {
			return nil, nil, fmt.Errorf("room %q is not allowed (allowed: %s)", args.Room, strings.Join(rooms, ", "))
		}
		if strings.TrimSpace(args.Text) == "" {
			return nil, nil, fmt.Errorf("text is empty")
		}
		if n := utf8.RuneCountInString(args.Text); n > maxTextLength {
			return nil, nil, fmt.Errorf("text is too long: %d chars (max %d)", n, maxTextLength)
		}
		if err := sender.Send(ctx, args.Room, args.Text); err != nil {
			return nil, nil, fmt.Errorf("send failed: %w", err)
		}
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf("sent to %s", args.Room)}},
		}, nil, nil
	})

	return server, nil
}

// normalizeRooms: 前後の空白を除き、空と重複を取り除く
func normalizeRooms(rooms []string) []string {
	var out []string
	for _, r := range rooms {
		r = strings.TrimSpace(r)
		if r == "" || slices.Contains(out, r) {
			continue
		}
		out = append(out, r)
	}
	return out
}
