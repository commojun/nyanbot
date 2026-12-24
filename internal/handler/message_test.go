package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/commojun/nyanbot/internal/config"
)

func TestTokenMatches(t *testing.T) {
	cases := []struct {
		want, got string
		ok        bool
	}{
		{"secret", "secret", true},
		{"secret", "wrong", false},
		{"secret", "", false},
		{"", "", false}, // サーバー側が未設定なら空トークンでも通さない
		{"", "anything", false},
	}
	for _, c := range cases {
		if got := tokenMatches(c.want, c.got); got != c.ok {
			t.Errorf("tokenMatches(%q, %q) = %t, want %t", c.want, c.got, got, c.ok)
		}
	}
}

// postMessage: /message API に JSON を POST して、ステータスを返す。
// LINE への送信まで進まないケース (認証・入力エラー) だけを検証する。
func postMessage(t *testing.T, cfg config.Config, contentType, body string) int {
	t.Helper()
	api := makeMessageAPI(cfg)
	_, handle := api.MakeHundleFunc()

	req := httptest.NewRequest(http.MethodPost, "/message", strings.NewReader(body))
	req.Header.Set("Content-Type", contentType)
	rec := httptest.NewRecorder()
	handle(rec, req)
	return rec.Code
}

func TestMessageAPI_Errors(t *testing.T) {
	cfg := config.Config{MessageToken: "secret"}
	cases := []struct {
		name        string
		cfg         config.Config
		contentType string
		body        string
		want        int
	}{
		{"JSON でない", cfg, "text/plain", `{}`, http.StatusBadRequest},
		{"壊れた JSON", cfg, "application/json", `{`, http.StatusBadRequest},
		{"トークン不一致", cfg, "application/json", `{"room_key":"main","message":"hi","token":"wrong"}`, http.StatusUnauthorized},
		{"トークンなし", cfg, "application/json", `{"room_key":"main","message":"hi"}`, http.StatusUnauthorized},
		{"サーバー側のトークン未設定", config.Config{}, "application/json", `{"room_key":"main","message":"hi","token":""}`, http.StatusUnauthorized},
		{"メッセージが空", cfg, "application/json", `{"room_key":"main","message":"","token":"secret"}`, http.StatusBadRequest},
		{"ルームキーが空", cfg, "application/json", `{"room_key":"","message":"hi","token":"secret"}`, http.StatusBadRequest},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := postMessage(t, c.cfg, c.contentType, c.body); got != c.want {
				t.Errorf("status = %d, want %d", got, c.want)
			}
		})
	}
}
