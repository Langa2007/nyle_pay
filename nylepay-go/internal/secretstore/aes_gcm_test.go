package secretstore

import (
	"bytes"
	"encoding/base64"
	"testing"
)

func TestEncryptAndDecryptAESGCM(t *testing.T) {
	const secret = "encryption-key-that-is-at-least-thirty-two-bytes"
	plaintext := []byte("nylepay merchant secret")
	encrypted, err := EncryptAESGCM(secret, plaintext)
	if err != nil {
		t.Fatal(err)
	}
	decrypted, err := DecryptAESGCM(secret, encrypted)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(decrypted, plaintext) {
		t.Fatalf("decrypted value = %q, want %q", decrypted, plaintext)
	}
	if _, err := DecryptAESGCM("different-encryption-key-that-is-at-least-32-bytes", encrypted); err == nil {
		t.Fatal("ciphertext decrypted with an unrelated key")
	}
}

func TestDecryptAESGCMRejectsTamperedCiphertext(t *testing.T) {
	const secret = "encryption-key-that-is-at-least-thirty-two-bytes"
	encrypted, err := EncryptAESGCM(secret, []byte("secret"))
	if err != nil {
		t.Fatal(err)
	}
	ciphertext, err := base64.StdEncoding.DecodeString(encrypted)
	if err != nil {
		t.Fatal(err)
	}
	ciphertext[len(ciphertext)-1] ^= 0xff
	if _, err := DecryptAESGCM(secret, base64.StdEncoding.EncodeToString(ciphertext)); err == nil {
		t.Fatal("tampered ciphertext passed authentication")
	}
}
