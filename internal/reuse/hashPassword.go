package reuse

import (
	"crypto/sha256"

	"golang.org/x/crypto/bcrypt"
)

// DefaultCost balances OWASP brute-force resistance (~100ms execution) and CPU DoS protection.
const DefaultCost = 11

// preparePassword handles bcrypt's 72-byte truncation limit safely.
// Passwords <= 72 bytes are used directly; longer passwords are pre-hashed via SHA-256.
func preparePassword(password string) []byte {
	passBytes := []byte(password)
	if len(passBytes) <= 72 {
		return passBytes
	}
	hash := sha256.Sum256(passBytes)
	return hash[:]
}

// HashPassword hashes a raw password string securely with SHA-256 pre-guard and cost 11.
func HashPassword(password string) (string, error) {
	prepared := preparePassword(password)
	bytes, err := bcrypt.GenerateFromPassword(prepared, DefaultCost)
	return string(bytes), err
}

// CheckPasswordHash verifies a password against a stored bcrypt hash with 100% backward compatibility.
func CheckPasswordHash(password, hash string) bool {
	prepared := preparePassword(password)
	err := bcrypt.CompareHashAndPassword([]byte(hash), prepared)
	if err == nil {
		return true
	}
	// Fallback check against raw password for legacy hashes created without SHA-256 pre-guard
	if len(password) > 72 {
		return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password[:72])) == nil
	}
	return false
}
