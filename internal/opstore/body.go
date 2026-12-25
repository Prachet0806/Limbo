package opstore

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/redis/go-redis/v9"
)

var ErrBodyUnavailable = errors.New("replay body unavailable")

type ReplayRequest struct {
	Path        string      `json:"path"`
	RawPath     string      `json:"raw_path,omitempty"`
	RawQuery    string      `json:"raw_query,omitempty"`
	ContentType string      `json:"content_type,omitempty"`
	Headers     http.Header `json:"headers,omitempty"`
	Body        []byte      `json:"body"`
}

type BodyInput struct {
	Encrypted []byte
	TTL       time.Duration
}

func NewCipher(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func EncryptBody(aead cipher.AEAD, id string, request ReplayRequest, ttl time.Duration) (BodyInput, error) {
	if aead == nil {
		return BodyInput{}, ErrBodyUnavailable
	}
	body, err := json.Marshal(request)
	if err != nil {
		return BodyInput{}, err
	}
	return BodyInput{Encrypted: aead.Seal(nil, nil, body, []byte(id)), TTL: ttl}, nil
}

func (s *Store) ReplayBody(ctx context.Context, aead cipher.AEAD, id string) (ReplayRequest, error) {
	if aead == nil {
		return ReplayRequest{}, ErrBodyUnavailable
	}
	encrypted, err := s.db.Get(ctx, s.body(id)).Bytes()
	if errors.Is(err, redis.Nil) {
		return ReplayRequest{}, ErrBodyUnavailable
	}
	if err != nil {
		return ReplayRequest{}, err
	}
	body, err := aead.Open(nil, nil, encrypted, []byte(id))
	if err != nil {
		return ReplayRequest{}, ErrBodyUnavailable
	}
	var request ReplayRequest
	if err := json.Unmarshal(body, &request); err != nil {
		return ReplayRequest{}, ErrBodyUnavailable
	}
	return request, nil
}

func (s *Store) body(id string) string {
	return s.prefix + "body:" + id
}
