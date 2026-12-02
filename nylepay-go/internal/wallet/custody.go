package wallet

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"

	secp256k1 "github.com/decred/dcrd/dcrec/secp256k1/v4"
	"golang.org/x/crypto/sha3"
)

var ErrInvalidEncryptionSecret = errors.New("wallet encryption key must be at least 32 bytes")

type CustodyKey struct {
	Address             string
	EncryptedPrivateKey string
}

func CreateCustodyKey(encryptionSecret string) (CustodyKey, error) {
	if len([]byte(encryptionSecret)) < 32 {
		return CustodyKey{}, ErrInvalidEncryptionSecret
	}

	privateKey, err := secp256k1.GeneratePrivateKey()
	if err != nil {
		return CustodyKey{}, fmt.Errorf("generate secp256k1 key: %w", err)
	}
	defer privateKey.Zero()

	privateBytes := privateKey.Serialize()
	defer clear(privateBytes)
	encodedPrivateKey := make([]byte, hex.EncodedLen(len(privateBytes)))
	hex.Encode(encodedPrivateKey, privateBytes)
	defer clear(encodedPrivateKey)

	publicKey := privateKey.PubKey().SerializeUncompressed()
	hash := sha3.NewLegacyKeccak256()
	_, _ = hash.Write(publicKey[1:])
	addressHash := hash.Sum(nil)
	address := "0x" + hex.EncodeToString(addressHash[len(addressHash)-20:])

	encryptedPrivateKey, err := encryptPrivateKey(encryptionSecret, encodedPrivateKey)
	if err != nil {
		return CustodyKey{}, err
	}
	return CustodyKey{Address: address, EncryptedPrivateKey: encryptedPrivateKey}, nil
}

func encryptPrivateKey(secret string, plaintext []byte) (string, error) {
	key := make([]byte, 32)
	copy(key, []byte(secret))
	defer clear(key)

	block, err := aes.NewCipher(key)
	if err != nil {
		return "", fmt.Errorf("initialize wallet encryption: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("initialize wallet encryption: %w", err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("generate wallet encryption nonce: %w", err)
	}
	ciphertext := gcm.Seal(nonce, nonce, plaintext, nil)
	return base64.StdEncoding.EncodeToString(ciphertext), nil
}
