package reuse

import (
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// ---------------------------------------------------------------------------
// Constants & sentinel errors
// ---------------------------------------------------------------------------

const (
	// sessionTokenExpiry is how long a login session JWT stays valid.
	sessionTokenExpiry = 30 * 24 * time.Hour // 30 days

	// shortTokenExpiry is for reset-password and phone-verification tokens.
	shortTokenExpiry = 15 * time.Minute

	// jwtIssuer is the "iss" claim — identifies OUR backend as the token source.
	// Verifiers can reject tokens issued by other services.
	jwtIssuer = "shopsilo"

	// purposePhoneRegistration is the fixed purpose claim for phone verification tokens.
	purposePhoneRegistration = "phone_registration"
)

var (
	errEmptyUserID    = errors.New("user_id must not be empty")
	errEmptyEmail     = errors.New("email must not be empty")
	errEmptyRole      = errors.New("role must not be empty")
	errEmptyPhone     = errors.New("phone must not be empty")
	errEmptyVerifID   = errors.New("verification_id must not be empty")
	errEmptySecret    = errors.New("signing secret must not be empty")
	errMissingUserID  = errors.New("missing user_id in token")
	errInvalidToken   = errors.New("invalid or expired token")
	errInvalidSigning = errors.New("unexpected signing method")
)

// ---------------------------------------------------------------------------
// Claims structs
// ---------------------------------------------------------------------------

// SessionClaims is the typed claims struct for login session JWTs.
// Using typed claims instead of MapClaims avoids runtime type-assertions
// and gives compile-time safety on all fields.
type SessionClaims struct {
	UserID string `json:"user_id"`
	Email  string `json:"email"`
	Role   string `json:"role"`
	jwt.RegisteredClaims
}

// ResetClaims stores the claims for password-reset tokens.
type ResetClaims struct {
	UserID string `json:"user_id"`
	Email  string `json:"email"`
	jwt.RegisteredClaims
}

// PhoneVerificationClaims stores the verified phone and verification record ID.
type PhoneVerificationClaims struct {
	Phone          string `json:"phone"`
	VerificationID string `json:"verification_id"`
	Purpose        string `json:"purpose"`
	jwt.RegisteredClaims
}

// ---------------------------------------------------------------------------
// Shared helpers (DRY)
// ---------------------------------------------------------------------------

// hmacKeyFunc returns a jwt.Keyfunc that validates HMAC signing method
// and provides the given key. Reused by every verify/parse function.
func hmacKeyFunc(key []byte) jwt.Keyfunc {
	return func(t *jwt.Token) (interface{}, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("%w: %v", errInvalidSigning, t.Header["alg"])
		}
		return key, nil
	}
}

// signToken creates and signs a JWT with HS256 in one step.
func signToken(claims jwt.Claims, key []byte) (string, error) {
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(key)
}

// nowClaims returns RegisteredClaims with iat, exp, and iss set consistently
// from a single time.Now() call — prevents iat/exp clock drift.
func nowClaims(expiry time.Duration) jwt.RegisteredClaims {
	now := time.Now()
	return jwt.RegisteredClaims{
		Issuer:    jwtIssuer,
		IssuedAt:  jwt.NewNumericDate(now),
		ExpiresAt: jwt.NewNumericDate(now.Add(expiry)),
	}
}

// resetSigningKey builds the composite signing key for reset tokens.
// Using string concat instead of fmt.Sprintf — zero allocation, faster.
func resetSigningKey(secret, passwordHash string) []byte {
	return []byte(secret + ":" + passwordHash)
}

// ---------------------------------------------------------------------------
// Session JWT (login token)
// ---------------------------------------------------------------------------

// GenerateJwt creates a signed session JWT for the authenticated user.
// Token contains user_id, email, role, and standard iss/iat/exp claims.
func GenerateJwt(userID, email, role string) (string, error) {
	if userID == "" {
		return "", errEmptyUserID
	}
	if email == "" {
		return "", errEmptyEmail
	}
	if role == "" {
		return "", errEmptyRole
	}

	claims := SessionClaims{
		UserID:           userID,
		Email:            email,
		Role:             role,
		RegisteredClaims: nowClaims(sessionTokenExpiry),
	}
	// Subject = user_id for standard JWT interoperability
	claims.Subject = userID

	return signToken(claims, []byte(getCfg().Jwt))
}

// ---------------------------------------------------------------------------
// Token refresh
// ---------------------------------------------------------------------------

// ParseTokenForRefresh securely validates token signature (even if expired)
// and extracts user_id for refresh. The signature MUST be valid, but
// expiration is intentionally skipped so users can refresh expired sessions.
func ParseTokenForRefresh(tokenStr string) (string, error) {
	secret := []byte(getCfg().Jwt)
	claims := &SessionClaims{}

	token, err := jwt.ParseWithClaims(tokenStr, claims, hmacKeyFunc(secret),
		jwt.WithoutClaimsValidation(), // allow expired tokens for refresh
	)
	if err != nil || token == nil || !token.Valid {
		return "", errors.New("invalid token signature")
	}

	if claims.UserID == "" {
		return "", errMissingUserID
	}
	return claims.UserID, nil
}

// ---------------------------------------------------------------------------
// Password reset tokens
// ---------------------------------------------------------------------------

// GenerateResetToken generates a short-lived (15 min) token tied to the
// current password hash. If the user's password changes, the token auto-invalidates
// because the signing key includes the password hash.
func GenerateResetToken(userID, email, passwordHash, secret string) (string, error) {
	if userID == "" {
		return "", errEmptyUserID
	}
	if secret == "" {
		return "", errEmptySecret
	}

	claims := ResetClaims{
		UserID:           userID,
		Email:            email,
		RegisteredClaims: nowClaims(shortTokenExpiry),
	}
	claims.Subject = userID

	return signToken(claims, resetSigningKey(secret, passwordHash))
}

// VerifyResetToken validates the reset token signature and expiration
// using the user's current password hash.
func VerifyResetToken(tokenStr, secret, passwordHash string) (*ResetClaims, error) {
	key := resetSigningKey(secret, passwordHash)
	claims := &ResetClaims{}

	token, err := jwt.ParseWithClaims(tokenStr, claims, hmacKeyFunc(key))
	if err != nil || !token.Valid {
		return nil, errors.New("invalid or expired reset token")
	}

	return claims, nil
}

// ExtractUserIDFromResetToken extracts the user_id without verifying the
// signature. Used to look up the user's password hash BEFORE full verification.
func ExtractUserIDFromResetToken(tokenStr string) (string, error) {
	claims := &ResetClaims{}
	if _, _, err := jwt.NewParser().ParseUnverified(tokenStr, claims); err != nil {
		return "", errors.New("invalid reset token format")
	}
	if claims.UserID == "" {
		return "", errMissingUserID
	}
	return claims.UserID, nil
}

// ---------------------------------------------------------------------------
// Phone verification tokens
// ---------------------------------------------------------------------------

// GeneratePhoneVerificationToken generates a short-lived (15 min) cryptographically
// signed token indicating that the specified phone number has been verified via OTP.
func GeneratePhoneVerificationToken(phone, verificationID, secret string) (string, error) {
	if phone == "" {
		return "", errEmptyPhone
	}
	if verificationID == "" {
		return "", errEmptyVerifID
	}
	if secret == "" {
		return "", errEmptySecret
	}

	claims := PhoneVerificationClaims{
		Phone:            phone,
		VerificationID:   verificationID,
		Purpose:          purposePhoneRegistration,
		RegisteredClaims: nowClaims(shortTokenExpiry),
	}

	return signToken(claims, []byte(secret))
}

// VerifyPhoneVerificationToken verifies the signature, expiration, and
// claims of a phone verification token.
func VerifyPhoneVerificationToken(tokenStr, secret string) (*PhoneVerificationClaims, error) {
	claims := &PhoneVerificationClaims{}

	token, err := jwt.ParseWithClaims(tokenStr, claims, hmacKeyFunc([]byte(secret)))
	if err != nil || !token.Valid {
		return nil, errors.New("invalid or expired phone verification token")
	}

	if claims.Purpose != purposePhoneRegistration || claims.Phone == "" || claims.VerificationID == "" {
		return nil, errors.New("invalid phone verification token claims")
	}

	return claims, nil
}
