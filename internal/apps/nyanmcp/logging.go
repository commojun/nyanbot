package nyanmcp

import (
	"context"
	"log"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// maxLoggedError: ログに残すエラーの長さの上限 (文字)
const maxLoggedError = 300

// logToolCalls: ツールの呼び出しと結果をログに残す。
// ツールの失敗は HTTP では 200 で返るので、ここで拾わないと成功と見分けられない。
// 送った文面は家族の会話に関わるので、ログには出さない。
func logToolCalls(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		result, err := next(ctx, method, req)
		call, ok := req.(*mcp.CallToolRequest)
		if !ok {
			return result, err
		}
		user := "-"
		if extra := req.GetExtra(); extra != nil && extra.TokenInfo != nil {
			user = extra.TokenInfo.UserID
		}
		name := truncate(call.Params.Name)
		if err != nil {
			log.Printf("[mcp] tool=%q user=%s error: %q", name, user, truncate(err.Error()))
			return result, err
		}
		if res, ok := result.(*mcp.CallToolResult); ok && res.IsError {
			log.Printf("[mcp] tool=%q user=%s failed: %q", name, user, truncate(errorText(res)))
			return result, err
		}
		log.Printf("[mcp] tool=%q user=%s OK", name, user)
		return result, err
	}
}

func errorText(res *mcp.CallToolResult) string {
	for _, c := range res.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			return t.Text
		}
	}
	return ""
}

func truncate(s string) string {
	if r := []rune(s); len(r) > maxLoggedError {
		return string(r[:maxLoggedError]) + "..."
	}
	return s
}
