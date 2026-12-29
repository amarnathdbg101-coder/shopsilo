package reuse

import (
	"crypto/sha256"
	"strings"

	"github.com/amarnathdbg101-coder/gox/authx"
	"golang.org/x/crypto/bcrypt"
)

func HashPassword(password string) (string, error) {
	return authx.HashPassword(password)
}

func CheckPasswordHash(password, encodedHash string) bool {
	if strings.HasPrefix(encodedHash, "$pbkdf2-sha256$") {
		return authx.VerifyPassword(password, encodedHash) == nil
	}

	if bcrypt.CompareHashAndPassword([]byte(encodedHash), prepareBcryptPassword(password)) == nil {
		return true
	}
	return len(password) > 72 &&
		bcrypt.CompareHashAndPassword([]byte(encodedHash), []byte(password[:72])) == nil
}

func prepareBcryptPassword(password string) []byte {
	passwordBytes := []byte(password)
	if len(passwordBytes) <= 72 {
		return passwordBytes
	}
	hash := sha256.Sum256(passwordBytes)
	return hash[:]
}
