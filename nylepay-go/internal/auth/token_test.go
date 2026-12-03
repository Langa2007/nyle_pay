package auth

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestIssueAndParse(t *testing.T) {
	token, err := Issue([]byte("test-secret-with-32-bytes-long-enough"), "42", "USER", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	claims, err := Parse([]byte("test-secret-with-32-bytes-long-enough"), token)
	if err != nil {
		t.Fatal(err)
	}
	if claims.Subject != "42" || claims.Role != "USER" {
		t.Fatalf("unexpected claims: %+v", claims)
	}
}

func TestParseRejectsTamperedAndExpiredTokens(t *testing.T) {
	key := []byte("test-secret-with-32-bytes-long-enough")
	token, err := Issue(key, "42", "USER", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	tampered := token[:strings.LastIndex(token, ".")+1] + "invalid"
	if _, err := Parse(key, tampered); err == nil {
		t.Fatal("expected tampered token to be rejected")
	}
	expiredClaims := Claims{
		Subject: "42", Role: "USER", Session: "test-session",
		Issued:  time.Now().Add(-2 * time.Minute).Unix(),
		Expires: time.Now().Add(-time.Minute).Unix(),
	}
	header, _ := json.Marshal(map[string]string{"alg": "HS256", "typ": "JWT"})
	payload, _ := json.Marshal(expiredClaims)
	unsigned := base64.RawURLEncoding.EncodeToString(header) + "." +
		base64.RawURLEncoding.EncodeToString(payload)
	_, signature, err := sign(key, unsigned)
	if err != nil {
		t.Fatal(err)
	}
	expired := unsigned + "." + signature
	if _, err := Parse(key, expired); err == nil {
		t.Fatal("expected expired token to be rejected")
	}
}

func TestParseRejectsJWTWithoutPersistentSessionID(t *testing.T) {
	key := []byte("test-secret-with-32-bytes-long-enough")
	header, _ := json.Marshal(map[string]string{"alg": "HS256", "typ": "JWT"})
	payload, _ := json.Marshal(map[string]any{
		"sub": "42", "role": "USER", "iat": time.Now().Unix(),
		"exp": time.Now().Add(time.Hour).Unix(),
	})
	unsigned := base64.RawURLEncoding.EncodeToString(header) + "." +
		base64.RawURLEncoding.EncodeToString(payload)
	_, signature, err := sign(key, unsigned)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Parse(key, unsigned+"."+signature); err == nil {
		t.Fatal("expected a token without a persistent session ID to be rejected")
	}
}

func TestSigningAlgorithmMatchesJavaJwtKeyLengthSelection(t *testing.T) {
	for _, test := range []struct {
		keyLength int
		algorithm string
	}{
		{keyLength: 32, algorithm: "HS256"},
		{keyLength: 48, algorithm: "HS384"},
		{keyLength: 64, algorithm: "HS512"},
	} {
		key := []byte(strings.Repeat("k", test.keyLength))
		token, err := Issue(key, "user@example.com", "USER", time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		header, err := base64.RawURLEncoding.DecodeString(strings.Split(token, ".")[0])
		if err != nil {
			t.Fatal(err)
		}
		var parsed struct {
			Algorithm string `json:"alg"`
		}
		if err := json.Unmarshal(header, &parsed); err != nil {
			t.Fatal(err)
		}
		if parsed.Algorithm != test.algorithm {
			t.Errorf("key length %d generated %s, want %s", test.keyLength, parsed.Algorithm, test.algorithm)
		}
		if _, err := Parse(key, token); err != nil {
			t.Errorf("failed to parse %s token: %v", test.algorithm, err)
		}
	}
}
