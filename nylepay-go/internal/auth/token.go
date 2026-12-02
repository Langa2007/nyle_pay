package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"errors"
	"hash"
	"strings"
	"time"
)

type Claims struct {
	Subject string `json:"sub"`
	Role    string `json:"role"`
	Issued  int64  `json:"iat"`
	Expires int64  `json:"exp"`
}

func Issue(secret []byte, subject, role string, lifetime time.Duration) (string, error) {
	if len(secret) == 0 {
		return "", errors.New("JWT secret is required")
	}
	now := time.Now()
	claims := Claims{Subject: subject, Role: role, Issued: now.Unix(), Expires: now.Add(lifetime).Unix()}
	algorithm, _, err := sign(secret, "")
	if err != nil {
		return "", err
	}
	header, _ := json.Marshal(map[string]string{"alg": algorithm, "typ": "JWT"})
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	unsigned := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload)
	_, signature, err := sign(secret, unsigned)
	if err != nil {
		return "", err
	}
	return unsigned + "." + signature, nil
}

func Parse(secret []byte, token string) (Claims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return Claims{}, errors.New("invalid token")
	}
	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return Claims{}, errors.New("invalid token")
	}
	var header struct {
		Algorithm string `json:"alg"`
	}
	if json.Unmarshal(headerBytes, &header) != nil {
		return Claims{}, errors.New("invalid token")
	}
	unsigned := parts[0] + "." + parts[1]
	algorithm, signature, err := sign(secret, unsigned)
	if err != nil || header.Algorithm != algorithm || !hmac.Equal([]byte(signature), []byte(parts[2])) {
		return Claims{}, errors.New("invalid token")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return Claims{}, errors.New("invalid token")
	}
	var claims Claims
	if json.Unmarshal(payload, &claims) != nil || claims.Subject == "" || claims.Expires <= time.Now().Unix() {
		return Claims{}, errors.New("invalid or expired token")
	}
	return claims, nil
}

func sign(secret []byte, message string) (string, string, error) {
	var algorithm string
	var newHash func() hash.Hash
	switch {
	case len(secret) >= 64:
		algorithm, newHash = "HS512", sha512.New
	case len(secret) >= 48:
		algorithm, newHash = "HS384", sha512.New384
	case len(secret) >= 32:
		algorithm, newHash = "HS256", sha256.New
	default:
		return "", "", errors.New("JWT secret must be at least 32 bytes")
	}
	mac := hmac.New(newHash, secret)
	_, _ = mac.Write([]byte(message))
	return algorithm, base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}
