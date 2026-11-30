package reuse

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"math/big"
	"strings"
)

// normalizePhoneForHash extracts the last 10 digits of a phone number
// ensuring +91 or formatting differences do not cause false OTP hash mismatches.
func normalizePhoneForHash(phone string) string {
	var digits strings.Builder
	digits.Grow(12)
	for i := 0; i < len(phone); i++ {
		c := phone[i]
		if c >= '0' && c <= '9' {
			digits.WriteByte(c)
		}
	}
	s := digits.String()
	if len(s) > 10 {
		return s[len(s)-10:]
	}
	return s
}

// GenerateCryptoSecureOTP generates an unpredictable 6-digit numeric OTP (100000 - 999999)
// using cryptographic random bytes to prevent pseudo-random prediction attacks.
func GenerateCryptoSecureOTP() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(900000))
	if err != nil {
		return "", fmt.Errorf("failed to generate cryptographically secure OTP: %w", err)
	}
	return fmt.Sprintf("%06d", n.Int64()+100000), nil
}

// HashOTP computes a SHA-256 keyed hash combining normalized phone, OTP, and secret key without string concats.
func HashOTP(phone, otp, secret string) string {
	cleanPhone := normalizePhoneForHash(phone)
	h := sha256.New()
	h.Write([]byte(cleanPhone))
	h.Write([]byte{':'})
	h.Write([]byte(otp))
	h.Write([]byte{':'})
	h.Write([]byte(secret))
	return hex.EncodeToString(h.Sum(nil))
}

// VerifyOTPHash validates an input OTP against an expected hash in constant time
// to eliminate side-channel timing attack vectors.
func VerifyOTPHash(phone, otp, secret, expectedHash string) bool {
	if strings.TrimSpace(expectedHash) == "" {
		return false
	}
	computed := HashOTP(phone, otp, secret)
	return subtle.ConstantTimeCompare([]byte(computed), []byte(expectedHash)) == 1
}
