package wallet

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/hex"
	"regexp"
	"testing"

	secp256k1 "github.com/decred/dcrd/dcrec/secp256k1/v4"
	"golang.org/x/crypto/sha3"
)

func TestCreateCustodyKeyDerivesEVMAddressAndEncryptsPrivateKey(t *testing.T) {
	const secret = "wallet-encryption-secret-for-tests"
	key, err := CreateCustodyKey(secret)
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^0x[0-9a-f]{40}$`).MatchString(key.Address) {
		t.Fatalf("wallet address has invalid format: %q", key.Address)
	}
	if key.EncryptedPrivateKey == "" || key.EncryptedPrivateKey == key.Address {
		t.Fatal("private key was not encrypted")
	}

	encoded, err := base64.StdEncoding.DecodeString(key.EncryptedPrivateKey)
	if err != nil {
		t.Fatalf("encrypted private key is not base64 encoded: %v", err)
	}
	encryptionKey := make([]byte, 32)
	copy(encryptionKey, []byte(secret))
	block, err := aes.NewCipher(encryptionKey)
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	privateBytes, err := gcm.Open(nil, encoded[:gcm.NonceSize()], encoded[gcm.NonceSize():], nil)
	if err != nil {
		t.Fatalf("private key did not decrypt: %v", err)
	}
	privateKeyBytes, err := hex.DecodeString(string(privateBytes))
	if err != nil || len(privateKeyBytes) != 32 {
		t.Fatalf("decrypted key is not a 32-byte private key: %v", err)
	}
	privateKey := secp256k1.PrivKeyFromBytes(privateKeyBytes)
	publicKey := privateKey.PubKey().SerializeUncompressed()
	hash := sha3.NewLegacyKeccak256()
	_, _ = hash.Write(publicKey[1:])
	addressHash := hash.Sum(nil)
	derivedAddress := "0x" + hex.EncodeToString(addressHash[len(addressHash)-20:])
	if key.Address != derivedAddress {
		t.Fatalf("address %s does not match encrypted key %s", key.Address, derivedAddress)
	}
}

func TestCreateCustodyKeyRequiresEncryptionSecret(t *testing.T) {
	if _, err := CreateCustodyKey(""); err == nil {
		t.Fatal("expected an empty encryption secret to be rejected")
	}
	if _, err := CreateCustodyKey("too-short"); err == nil {
		t.Fatal("expected a short encryption secret to be rejected")
	}
}
