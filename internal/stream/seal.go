package stream

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
)

// sealer makes the references clients get: encrypted and authenticated, so
// they neither read nor make one. The keys live as long as the process; the
// same text seals to the same reference, so a browser keeps what it fetched.
type sealer struct {
	aead  cipher.AEAD
	nonce []byte
}

func newSealer() *sealer {
	k := make([]byte, 64)
	rand.Read(k) // never fails
	block, err := aes.NewCipher(k[:32])
	if err != nil {
		panic(err) // a 32-byte key never fails
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		panic(err)
	}
	return &sealer{aead: aead, nonce: k[32:]}
}

// seal binds text to scope: it opens only there.
func (s *sealer) seal(scope, text string) string {
	m := hmac.New(sha256.New, s.nonce)
	m.Write([]byte(scope))
	m.Write([]byte{0})
	m.Write([]byte(text))
	nonce := m.Sum(nil)[:s.aead.NonceSize()]
	return base64.RawURLEncoding.EncodeToString(s.aead.Seal(nonce, nonce, []byte(text), []byte(scope)))
}

func (s *sealer) open(scope, ref string) (string, bool) {
	if len(ref) > 8<<10 {
		return "", false
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(ref)
	n := s.aead.NonceSize()
	if err != nil || len(b) < n+s.aead.Overhead() {
		return "", false
	}
	out, err := s.aead.Open(nil, b[:n], b[n:], []byte(scope))
	return string(out), err == nil
}
