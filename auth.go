package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// hmac-signed requests from casu-mcp. signature covers
// timestamp.nonce.method.path.body; 300s window; nonce replay cache.
// loopback binding is the first wall, this is the second.
type signer struct {
	secret []byte
	mu     sync.Mutex
	nonces map[string]int64 // nonce -> expiry unix
	now    func() time.Time
}

func newSigner(secret string) *signer {
	return &signer{secret: []byte(secret), nonces: map[string]int64{}, now: time.Now}
}

func (s *signer) sign(ts, nonce, method, path string, body []byte) string {
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(ts + "." + nonce + "." + method + "." + path + "."))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

func (s *signer) verify(r *http.Request, body []byte) bool {
	ts := r.Header.Get("x-casu-timestamp")
	nonce := r.Header.Get("x-casu-nonce")
	sig := r.Header.Get("x-casu-signature")
	if ts == "" || nonce == "" || sig == "" || len(nonce) > 128 {
		return false
	}
	tsInt, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return false
	}
	now := s.now().Unix()
	if tsInt < now-300 || tsInt > now+300 {
		return false
	}
	want := s.sign(ts, nonce, r.Method, r.URL.Path, body)
	if !hmac.Equal([]byte(want), []byte(sig)) {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for n, exp := range s.nonces {
		if exp < now {
			delete(s.nonces, n)
		}
	}
	if _, seen := s.nonces[nonce]; seen {
		return false // replay
	}
	s.nonces[nonce] = now + 600
	return true
}

func readBody(r *http.Request) ([]byte, error) {
	defer r.Body.Close()
	return io.ReadAll(io.LimitReader(r.Body, 1<<20))
}
