package mcpauth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// tokenKind: トークンの用途。認可コードをアクセストークンとして使う、といった取り違えを防ぐ
type tokenKind string

const (
	kindConsent tokenKind = "consent" // 同意画面のフォーム
	kindState   tokenKind = "state"   // Google に渡す state
	kindCode    tokenKind = "code"    // 認可コード
	kindAccess  tokenKind = "access"
	kindRefresh tokenKind = "refresh"
)

const minKeyLength = 32

var errInvalidToken = errors.New("invalid or expired token")

// claims: トークンの中身。用途によって使う項目が違う
type claims struct {
	ID        string `json:"id"`
	ExpiresAt int64  `json:"exp"`
	ClientID  string `json:"cid"`

	// 認可リクエストの内容 (consent, state, code)
	RedirectURI   string `json:"ru,omitempty"`
	CodeChallenge string `json:"cc,omitempty"`
	State         string `json:"st,omitempty"`
	BrowserHash   string `json:"bh,omitempty"`

	// ログインした人 (code, access, refresh)
	Subject  string `json:"sub,omitempty"`
	Email    string `json:"em,omitempty"`
	AuthTime int64  `json:"at,omitempty"`
}

// sealer: 保存先を持たずに済むよう、claims そのものを暗号化してトークンにする (AES-256-GCM)。
// 改ざんは復号の時に検出される。
type sealer struct {
	aead cipher.AEAD
	// audience: 別の環境で同じ鍵を使っても、トークンを使い回せないようにする
	audience string
	now      func() time.Time
}

func newSealer(secret, audience string) (*sealer, error) {
	if len(secret) < minKeyLength {
		return nil, fmt.Errorf("token key is too short: need at least %d characters", minKeyLength)
	}
	key, err := hkdf.Key(sha256.New, []byte(secret), nil, "nyan mcp token v1", 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &sealer{aead: aead, audience: audience, now: time.Now}, nil
}

func (s *sealer) aad(kind tokenKind) []byte {
	return []byte(string(kind) + "\x00" + s.audience)
}

func (s *sealer) seal(kind tokenKind, c claims, expiresAt time.Time) (string, error) {
	c.ID = rand.Text()
	c.ExpiresAt = expiresAt.Unix()
	plain, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, s.aead.NonceSize())
	rand.Read(nonce)
	return base64.RawURLEncoding.EncodeToString(s.aead.Seal(nonce, nonce, plain, s.aad(kind))), nil
}

func (s *sealer) open(kind tokenKind, token string) (claims, error) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) < s.aead.NonceSize() {
		return claims{}, errInvalidToken
	}
	n := s.aead.NonceSize()
	plain, err := s.aead.Open(nil, raw[:n], raw[n:], s.aad(kind))
	if err != nil {
		return claims{}, errInvalidToken
	}
	var c claims
	if err := json.Unmarshal(plain, &c); err != nil {
		return claims{}, errInvalidToken
	}
	if s.now().Unix() >= c.ExpiresAt {
		return claims{}, errInvalidToken
	}
	return c, nil
}
