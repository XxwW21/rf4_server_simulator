// Package accountauth handles the credential formats accepted by the account service.
package accountauth

import (
	"crypto/sha1"
	"encoding/hex"

	"golang.org/x/crypto/bcrypt"
)

// HashGamePassword creates the server-side verifier for the legacy game's credential.
func HashGamePassword(password string) (string, error) {
	digest := sha1.Sum([]byte(password))
	hash, err := bcrypt.GenerateFromPassword([]byte(hex.EncodeToString(digest[:])), bcrypt.DefaultCost)
	return string(hash), err
}

// NormalizeGameCredential accepts only the fixed-width hexadecimal format sent by the game.
func NormalizeGameCredential(value string) (string, bool) {
	if len(value) != hex.EncodedLen(sha1.Size) {
		return "", false
	}
	digest, err := hex.DecodeString(value)
	if err != nil {
		return "", false
	}
	return hex.EncodeToString(digest), true
}
