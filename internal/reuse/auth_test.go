package reuse

import (
	"crypto/sha256"
	"os"
	"strings"
	"testing"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
)

func TestHashPasswordAndCheck(t *testing.T) {
	password := "SecretPass123!"

	hash, err := HashPassword(password)
	if err != nil {
		t.Fatalf("unexpected error hashing password: %v", err)
	}

	if hash == password {
		t.Fatalf("hash should not equal plain password")
	}

	if !CheckPasswordHash(password, hash) {
		t.Fatal("expected password to match hash")
	}

	if CheckPasswordHash("WrongPassword", hash) {
		t.Fatalf("expected wrong password to fail matching hash")
	}
}

func TestCheckPasswordHashSupportsLegacyBcrypt(t *testing.T) {
	password := "legacy-password"
	hash, err := bcrypt.GenerateFromPassword(prepareBcryptPassword(password), bcrypt.DefaultCost)
	if err != nil {
		t.Fatalf("failed to create legacy hash: %v", err)
	}

	if !CheckPasswordHash(password, string(hash)) {
		t.Fatal("expected legacy bcrypt password to verify")
	}
	if CheckPasswordHash("wrong-password", string(hash)) {
		t.Fatal("expected wrong password not to verify")
	}
}

func TestCheckPasswordHashSupportsLegacyLongBcrypt(t *testing.T) {
	password := strings.Repeat("p", 80)
	prepared := sha256.Sum256([]byte(password))
	hash, err := bcrypt.GenerateFromPassword(prepared[:], bcrypt.DefaultCost)
	if err != nil {
		t.Fatalf("failed to create pre-hashed legacy hash: %v", err)
	}
	if !CheckPasswordHash(password, string(hash)) {
		t.Fatal("expected pre-hashed legacy password to verify")
	}

	rawHash, err := bcrypt.GenerateFromPassword([]byte(password[:72]), bcrypt.DefaultCost)
	if err != nil {
		t.Fatalf("failed to create raw legacy hash: %v", err)
	}
	if !CheckPasswordHash(password, string(rawHash)) {
		t.Fatal("expected raw legacy password to verify")
	}
}

func TestValidateStruct(t *testing.T) {
	type Sample struct {
		Email    string `validate:"required,email"`
		Password string `validate:"required,min=6"`
	}

	valid := Sample{
		Email:    "test@example.com",
		Password: "password123",
	}
	if err := ValidateStruct(&valid); err != nil {
		t.Fatalf("expected valid struct to pass, got: %v", err)
	}

	invalid := Sample{
		Email:    "not-an-email",
		Password: "123",
	}
	err := ValidateStruct(&invalid)
	if err == nil {
		t.Fatalf("expected invalid struct to fail validation")
	}
}

func TestGenerateAndVerifyResetToken(t *testing.T) {
	secret := "test-secret-key-123"
	userID := "user-uuid-1234-5678"
	email := "user@example.com"
	initialPasswordHash := "$2a$10$abcdefghijklmnopqrstuvwxyz123456"

	// 1. Generate reset token
	token, err := GenerateResetToken(userID, email, initialPasswordHash, secret)
	if err != nil {
		t.Fatalf("failed to generate reset token: %v", err)
	}

	// 2. Extract user ID
	extractedID, err := ExtractUserIDFromResetToken(token)
	if err != nil {
		t.Fatalf("failed to extract user id: %v", err)
	}
	if extractedID != userID {
		t.Fatalf("expected extracted user id %s, got %s", userID, extractedID)
	}

	// 3. Verify valid token with current password hash
	claims, err := VerifyResetToken(token, secret, initialPasswordHash)
	if err != nil {
		t.Fatalf("failed to verify valid reset token: %v", err)
	}
	if claims.UserID != userID || claims.Email != email {
		t.Fatalf("unexpected claims: %+v", claims)
	}

	// 4. Verify token invalidation when password hash changes
	newPasswordHash := "$2a$10$updatedhash9876543210zyxwvutsrqpo"
	_, err = VerifyResetToken(token, secret, newPasswordHash)
	if err == nil {
		t.Fatalf("expected token to be invalid after password hash change")
	}

	// 5. Verify tampered token fails
	tamperedToken := token + "tamper"
	_, err = VerifyResetToken(tamperedToken, secret, initialPasswordHash)
	if err == nil {
		t.Fatalf("expected tampered token to fail verification")
	}
}

func TestGenerateJwt(t *testing.T) {
	_ = os.Setenv("PORT", "8080")
	_ = os.Setenv("DATABASE_URL", "postgres://localhost/test")
	_ = os.Setenv("JWT_SECRET", "super-secret-jwt-key")
	_ = os.Setenv("R2_BUCKET", "bucket")
	_ = os.Setenv("R2_ACCESS_KEY", "access")
	_ = os.Setenv("R2_SECRET_KEY", "secret")
	_ = os.Setenv("R2_ENDPOINT", "endpoint")

	tokenStr, err := GenerateJwt("test-id", "test@example.com", "customer")
	if err != nil {
		t.Fatalf("failed to generate jwt: %v", err)
	}

	token, err := jwt.Parse(tokenStr, func(token *jwt.Token) (interface{}, error) {
		return []byte("super-secret-jwt-key"), nil
	})
	if err != nil || !token.Valid {
		t.Fatalf("failed to parse generated jwt: %v", err)
	}

	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok {
		t.Fatalf("failed to cast claims")
	}
	if claims["user_id"] != "test-id" || claims["email"] != "test@example.com" || claims["role"] != "customer" {
		t.Fatalf("unexpected claims in token: %+v", claims)
	}
}

func TestPhoneVerificationToken(t *testing.T) {
	secret := "verification-secret-test-key"
	phone := "9876543210"
	verificationID := "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11"

	tokenStr, err := GeneratePhoneVerificationToken(phone, verificationID, secret)
	if err != nil {
		t.Fatalf("unexpected error generating verification token: %v", err)
	}

	claims, err := VerifyPhoneVerificationToken(tokenStr, secret)
	if err != nil {
		t.Fatalf("unexpected error verifying token: %v", err)
	}
	if claims.Phone != phone {
		t.Fatalf("expected phone %s, got %s", phone, claims.Phone)
	}
	if claims.VerificationID != verificationID {
		t.Fatalf("expected verificationID %s, got %s", verificationID, claims.VerificationID)
	}
	if claims.Purpose != "phone_registration" {
		t.Fatalf("expected purpose phone_registration, got %s", claims.Purpose)
	}

	// Tampered secret should fail
	_, err = VerifyPhoneVerificationToken(tokenStr, "wrong-secret")
	if err == nil {
		t.Fatalf("expected verification to fail with wrong secret")
	}

	// Tampered token string should fail
	_, err = VerifyPhoneVerificationToken(tokenStr+"extra", secret)
	if err == nil {
		t.Fatalf("expected verification to fail with tampered token string")
	}
}
