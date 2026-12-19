package nyanmcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type sent struct {
	room, text string
}

type mockSender struct {
	sent []sent
	err  error
}

func (m *mockSender) Send(_ context.Context, room, text string) error {
	if m.err != nil {
		return m.err
	}
	m.sent = append(m.sent, sent{room, text})
	return nil
}

// connect: サーバーとクライアントをメモリ上でつなぐ
func connect(t *testing.T, sender Sender, rooms []string) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()

	server, err := NewServer(sender, rooms, "test")
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	st, ct := mcp.NewInMemoryTransports()
	if _, err := server.Connect(ctx, st, nil); err != nil {
		t.Fatalf("server connect: %v", err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client"}, nil)
	cs, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

func callSay(t *testing.T, cs *mcp.ClientSession, room, text string) *mcp.CallToolResult {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "say",
		Arguments: map[string]any{"room": room, "text": text},
	})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	return res
}

func resultText(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

func TestNewServer_NoRooms_Error(t *testing.T) {
	if _, err := NewServer(&mockSender{}, []string{" ", ""}, "test"); err == nil {
		t.Fatal("ルームが空ならエラーになるべき")
	}
}

func TestSay_ListToolsHasRoomEnum(t *testing.T) {
	cs := connect(t, &mockSender{}, []string{"main", " jun ", "main"})

	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	if len(res.Tools) != 1 || res.Tools[0].Name != "say" {
		t.Fatalf("tools = %+v, want [say]", res.Tools)
	}

	b, _ := json.Marshal(res.Tools[0].InputSchema)
	var schema struct {
		Properties map[string]struct {
			Enum []string `json:"enum"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(b, &schema); err != nil {
		t.Fatalf("schema unmarshal: %v", err)
	}
	got := schema.Properties["room"].Enum
	if strings.Join(got, ",") != "main,jun" {
		t.Errorf("room enum = %v, want [main jun] (空白除去・重複排除)", got)
	}
}

func TestSay_Sends(t *testing.T) {
	m := &mockSender{}
	cs := connect(t, m, []string{"main"})

	res := callSay(t, cs, "main", "おわったよ")
	if res.IsError {
		t.Fatalf("unexpected error result: %s", resultText(res))
	}
	if len(m.sent) != 1 || m.sent[0] != (sent{"main", "おわったよ"}) {
		t.Errorf("sent = %+v", m.sent)
	}
}

func TestSay_Rejects(t *testing.T) {
	cases := []struct {
		name, room, text, wantMsg string
	}{
		// enum のスキーマ検証で、ハンドラーに届く前に弾かれる
		{"許可していないルーム", "other", "hi", "other"},
		{"空のテキスト", "main", "  \n", "empty"},
		{"長すぎるテキスト", "main", strings.Repeat("あ", maxTextLength+1), "too long"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := &mockSender{}
			cs := connect(t, m, []string{"main"})

			res := callSay(t, cs, c.room, c.text)
			if !res.IsError {
				t.Fatal("エラー結果になるべき")
			}
			if !strings.Contains(resultText(res), c.wantMsg) {
				t.Errorf("message = %q, want contains %q", resultText(res), c.wantMsg)
			}
			if len(m.sent) != 0 {
				t.Errorf("送信されてはいけない: %+v", m.sent)
			}
		})
	}
}

func TestSay_SenderError(t *testing.T) {
	cs := connect(t, &mockSender{err: errors.New("boom")}, []string{"main"})

	res := callSay(t, cs, "main", "hi")
	if !res.IsError || !strings.Contains(resultText(res), "boom") {
		t.Errorf("送信失敗がエラー結果として返るべき: %+v", resultText(res))
	}
}

func TestMessageAPISender(t *testing.T) {
	var got map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &got)
		if got["token"] != "secret" {
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, "token mismatch")
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	ctx := context.Background()
	if err := NewMessageAPISender(srv.URL, "secret").Send(ctx, "main", "hello"); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if got["room_key"] != "main" || got["message"] != "hello" {
		t.Errorf("body = %+v", got)
	}

	err := NewMessageAPISender(srv.URL, "wrong").Send(ctx, "main", "hello")
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Errorf("401 がエラーとして返るべき: %v", err)
	}
}
