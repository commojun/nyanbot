package handler

import (
	"context"
	"crypto/subtle"
	"fmt"
	"net/http"

	"github.com/commojun/nyanbot/internal/config"
	"github.com/commojun/nyanbot/internal/linebot"
)

// tokenMatches: トークンを定数時間で比較する。
// サーバー側のトークンが未設定なら、空のトークンで通ってしまわないよう常に不一致にする。
func tokenMatches(want, got string) bool {
	if want == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(want), []byte(got)) == 1
}

func makeMessageAPI(cfg config.Config) API {
	return API{
		Name: "/message",
		Post: func(ctx context.Context, req *http.Request, res *Response) error {
			var parsedReq struct {
				RoomKey string `json:"room_key"`
				Message string `json:"message"`
				Token   string `json:"token"`
			}
			if err := parseJSONRequest(req, &parsedReq); err != nil {
				res.Status = http.StatusBadRequest
				return err
			}

			if !tokenMatches(cfg.MessageToken, parsedReq.Token) {
				res.Status = http.StatusUnauthorized
				return fmt.Errorf("Token does not match")
			}

			if parsedReq.RoomKey == "" || parsedReq.Message == "" {
				res.Status = http.StatusBadRequest
				return fmt.Errorf("room_key and message are required")
			}

			bot, err := linebot.New(cfg)
			if err != nil {
				res.Status = http.StatusInternalServerError
				return err
			}

			if err := bot.TextMessageWithRoomKey(ctx, parsedReq.Message, parsedReq.RoomKey); err != nil {
				res.Status = http.StatusInternalServerError
				return err
			}
			return nil
		},
	}
}
