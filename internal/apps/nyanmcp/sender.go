package nyanmcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// MessageAPISender: nyanbot server の /message を叩いて送る Sender
type MessageAPISender struct {
	URL    string // 例: http://server.nyan.svc:30001/message
	Token  string // NYAN_MESSAGE_TOKEN
	Client *http.Client
}

func NewMessageAPISender(url, token string) *MessageAPISender {
	return &MessageAPISender{
		URL:    url,
		Token:  token,
		Client: &http.Client{Timeout: 30 * time.Second},
	}
}

func (s *MessageAPISender) Send(ctx context.Context, roomKey, text string) error {
	body, err := json.Marshal(struct {
		RoomKey string `json:"room_key"`
		Message string `json:"message"`
		Token   string `json:"token"`
	}{roomKey, text, s.Token})
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.URL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	res, err := s.Client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 1024))
		return fmt.Errorf("message API returned %d: %s", res.StatusCode, bytes.TrimSpace(msg))
	}
	return nil
}
