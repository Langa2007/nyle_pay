package store

import "testing"

func TestPIIEncryptionAndEmailLookupIndex(t *testing.T) {
	const key = "test-encryption-key-at-least-32-bytes-long"
	postgres := &Postgres{encryptionKey: key}

	encrypted, err := postgres.encryptPII("private@example.test")
	if err != nil {
		t.Fatal(err)
	}
	if encrypted == "private@example.test" {
		t.Fatal("encrypted field contains plaintext")
	}
	decrypted, err := postgres.decryptPII(encrypted)
	if err != nil {
		t.Fatal(err)
	}
	if decrypted != "private@example.test" {
		t.Fatalf("decrypted value = %q, want original value", decrypted)
	}

	firstHash, err := postgres.piiLookupHash("email", " Private@Example.Test ")
	if err != nil {
		t.Fatal(err)
	}
	secondHash, err := postgres.piiLookupHash("email", "private@example.test")
	if err != nil {
		t.Fatal(err)
	}
	if firstHash != secondHash {
		t.Fatal("email lookup hash does not normalize whitespace and case")
	}
}

func TestPIIEncryptionRejectsMissingKey(t *testing.T) {
	postgres := &Postgres{}
	if _, err := postgres.encryptPII("private"); err == nil {
		t.Fatal("encryption succeeded without a key")
	}
	if _, err := postgres.piiLookupHash("email", "private@example.test"); err == nil {
		t.Fatal("lookup index succeeded without a key")
	}
}
