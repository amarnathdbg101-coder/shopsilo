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

	// maxRefreshGracePeriod is the hard upper limit beyond expiration during which a refresh is accepted (60 days).
	maxRefreshGracePeriod = 60 * 24 * time.Hour

	// shortTokenExpiry is for reset-password and phone-verification tokens.
	shortTokenExpiry = 15 * time.Minute

	// jwtIssuer is the "iss" claim — identifies OUR backend as the token source.
	jwtIssuer = "shopsilo"

	// purposePhoneRegistration is the fixed purpose claim for phone verification tokens.
	purposePhoneRegistration = "phone_registration"
)

var (
	errEmptyUserID     = errors.New("user_id must not be empty")
	errEmptyEmail      = errors.New("email must not be empty")
	errEmptyRole       = errors.New("role must not be empty")
	errEmptyPhone      = errors.New("phone must not be empty")
	errEmptyVerifID    = errors.New("verification_id must not be empty")
	errEmptySecret     = errors.New("signing secret must not be empty")
	errMissingUserID   = errors.New("missing user_id in token")
	errInvalidToken    = errors.New("invalid or expired token")
	errInvalidSigning  = errors.New("unexpected signing method")
	errRefreshExceeded = errors.New("session token has exceeded maximum refresh window; please sign in again")
)

// ---------------------------------------------------------------------------
// Claims structs
// ---------------------------------------------------------------------------

// SessionClaims is the typed claims struct for login session JWTs.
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

func hmacKeyFunc(key []byte) jwt.Keyfunc {
	return func(t *jwt.Token) (interface{}, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("%w: %v", errInvalidSigning, t.Header["alg"])
		}
		return key, nil
	}
}

func signToken(claims jwt.Claims, key []byte) (string, error) {
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(key)
}

func nowClaims(expiry time.Duration) jwt.RegisteredClaims {
	now := time.Now()
	return jwt.RegisteredClaims{
		Issuer:    jwtIssuer,
		IssuedAt:  jwt.NewNumericDate(now),
		ExpiresAt: jwt.NewNumericDate(now.Add(expiry)),
	}
}

func resetSigningKey(secret, passwordHash string) []byte {
	buf := make([]byte, 0, len(secret)+1+len(passwordHash))
	buf = append(buf, secret...)
	buf = append(buf, ':')
	buf = append(buf, passwordHash...)
	return buf
}

// ---------------------------------------------------------------------------
// Session JWT (login token)
// ---------------------------------------------------------------------------

func GenerateJwt(userID, email, role string) (string, error) {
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

	if userID != "" {
		claims.Subject = userID
	} else {
		claims.Subject = email
	}

	return signToken(claims, []byte(getCfg().Jwt))
}

// ---------------------------------------------------------------------------
// Token refresh
// ---------------------------------------------------------------------------

// ParseTokenForRefresh securely validates token signature and enforces a strict max 60-day refresh grace period.
func ParseTokenForRefresh(tokenStr string) (string, error) {
	secret := []byte(getCfg().Jwt)
	claims := &SessionClaims{}

	token, err := jwt.ParseWithClaims(tokenStr, claims, hmacKeyFunc(secret),
		jwt.WithoutClaimsValidation(), // allow expired tokens within grace period
	)
	if err != nil || token == nil || !token.Valid {
		return "", errors.New("invalid token signature")
	}

	if claims.UserID == "" {
		return "", errMissingUserID
	}

	// Security Shield: Enforce maximum refresh window (token must not be older than 60 days past expiry)
	if claims.ExpiresAt != nil {
		if time.Since(claims.ExpiresAt.Time) > maxRefreshGracePeriod {
			return "", errRefreshExceeded
		}
	}

	return claims.UserID, nil
}

// ---------------------------------------------------------------------------
// Password reset tokens
// ---------------------------------------------------------------------------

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

func VerifyResetToken(tokenStr, secret, passwordHash string) (*ResetClaims, error) {
	key := resetSigningKey(secret, passwordHash)
	claims := &ResetClaims{}

	token, err := jwt.ParseWithClaims(tokenStr, claims, hmacKeyFunc(key))
	if err != nil || !token.Valid {
		return nil, errors.New("invalid or expired reset token")
	}

	return claims, nil
}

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
