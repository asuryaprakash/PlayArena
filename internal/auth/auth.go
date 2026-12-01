package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const tokenTTL = 24 * time.Hour

// Claims represents authenticated employee identity inside a signed bearer token.
type Claims struct {
	EmployeeID string `json:"sub"`
	Username   string `json:"username"`
	FullName   string `json:"full_name"`
	Role       string `json:"role"`
	ExpiresAt  int64  `json:"exp"`
}

// HashPassword produces a salted, iterated SHA-256 hash ("sha256$<salt>$<hex>").
func HashPassword(password string) (string, error) {
	saltBytes := make([]byte, 16)
	if _, err := rand.Read(saltBytes); err != nil {
		return "", err
	}
	salt := hex.EncodeToString(saltBytes)
	digest := deriveHash(password, salt)
	return fmt.Sprintf("sha256$%s$%s", salt, digest), nil
}

// VerifyPassword checks a plaintext password against a stored salted hash.
func VerifyPassword(password, stored string) bool {
	parts := strings.Split(stored, "$")
	if len(parts) != 3 || parts[0] != "sha256" {
		return false
	}
	expected := deriveHash(password, parts[1])
	return subtle.ConstantTimeCompare([]byte(expected), []byte(parts[2])) == 1
}

func deriveHash(password, salt string) string {
	data := []byte(salt + ":" + password)
	sum := sha256.Sum256(data)
	for i := 0; i < 10000; i++ {
		h := sha256.New()
		h.Write(sum[:])
		h.Write([]byte(salt))
		copy(sum[:], h.Sum(nil))
	}
	return hex.EncodeToString(sum[:])
}

// SignToken creates an HMAC-SHA256 signed JWT-like token.
func SignToken(secret string, claims Claims) (string, error) {
	if claims.ExpiresAt == 0 {
		claims.ExpiresAt = time.Now().Add(tokenTTL).Unix()
	}
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	payloadBytes, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	payload := base64.RawURLEncoding.EncodeToString(payloadBytes)
	signingInput := header + "." + payload
	sig := computeHMAC(secret, signingInput)
	return signingInput + "." + sig, nil
}

// ParseToken verifies signature and expiration and returns Claims.
func ParseToken(secret, token string) (*Claims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, errors.New("invalid token format")
	}
	signingInput := parts[0] + "." + parts[1]
	expectedSig := computeHMAC(secret, signingInput)
	if subtle.ConstantTimeCompare([]byte(expectedSig), []byte(parts[2])) != 1 {
		return nil, errors.New("invalid token signature")
	}
	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, errors.New("invalid token payload")
	}
	var claims Claims
	if err := json.Unmarshal(payloadBytes, &claims); err != nil {
		return nil, errors.New("corrupt token claims")
	}
	if time.Now().Unix() > claims.ExpiresAt {
		return nil, errors.New("token expired")
	}
	return &claims, nil
}

func computeHMAC(secret, input string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(input))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// NewID generates a compact random prefixed identifier (e.g. "mem_a1b2c3d4e5f6").
func NewID(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}

// NewQRToken generates a high-entropy scannable QR pass token (e.g. "PA-9F2A-7C1D-4E8B").
func NewQRToken() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	h := strings.ToUpper(hex.EncodeToString(b))
	return fmt.Sprintf("PA-%s-%s-%s", h[0:4], h[4:8], h[8:12])
}
