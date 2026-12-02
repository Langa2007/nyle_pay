package wallet

import (
	"encoding/hex"
	"fmt"

	secp256k1 "github.com/decred/dcrd/dcrec/secp256k1/v4"
	"github.com/nyle/nylepay/internal/secretstore"
	"golang.org/x/crypto/sha3"
)

var ErrInvalidEncryptionSecret = secretstore.ErrInvalidEncryptionSecret

type CustodyKey struct {
	Address             string
	EncryptedPrivateKey string
}

func CreateCustodyKey(encryptionSecret string) (CustodyKey, error) {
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

	encryptedPrivateKey, err := secretstore.EncryptAESGCM(encryptionSecret, encodedPrivateKey)
	if err != nil {
		return CustodyKey{}, err
	}
	return CustodyKey{Address: address, EncryptedPrivateKey: encryptedPrivateKey}, nil
}
