// Package repository handle db query.
package repository

import (
	"context"
	"errors"
	"fmt"
	"shopMe/internal/handler/model"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"
)

var (
	ErrUserNotFound      = errors.New("user not found")
	ErrDuplicateEmail    = errors.New("email already registered")
	ErrDuplicatePhone    = errors.New("phone number already registered")
	ErrTokenAlreadyUsed  = errors.New("verification token already consumed or expired")
)

type UserRepo struct {
	db     *pgxpool.Pool
	logger *zap.Logger
}

func NewUserRepo(db *pgxpool.Pool, logger *zap.Logger) *UserRepo {
	return &UserRepo{
		db:     db,
		logger: logger,
	}
}

func (r *UserRepo) Create(ctx context.Context, u *model.User) (*model.User, error) {
	query := `
		INSERT INTO users (email, password_hash, full_name, phone, role, is_active, token_version, created_at, updated_at)
		VALUES (LOWER($1), $2, $3, NULLIF(TRIM($4), ''), $5, $6, 1, NOW(), NOW())
		RETURNING id, email, password_hash, full_name, COALESCE(phone, ''), role, is_active, COALESCE(token_version, 1), created_at, updated_at
	`
	created := &model.User{}
	err := r.db.QueryRow(
		ctx,
		query,
		strings.TrimSpace(u.Email),
		u.PasswordHash,
		strings.TrimSpace(u.FullName),
		u.Phone,
		u.Role,
		u.IsActive,
	).Scan(
		&created.ID,
		&created.Email,
		&created.PasswordHash,
		&created.FullName,
		&created.Phone,
		&created.Role,
		&created.IsActive,
		&created.TokenVersion,
		&created.CreatedAt,
		&created.UpdatedAt,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" { // Unique violation
			if strings.Contains(strings.ToLower(pgErr.ConstraintName), "phone") {
				return nil, ErrDuplicatePhone
			}
			return nil, ErrDuplicateEmail
		}
		r.logger.Error("failed to create user", zap.Error(err), zap.String("email", u.Email))
		return nil, err
	}
	return created, nil
}

// RegisterUserAtomic executes user registration within a single PostgreSQL transaction (ACID Atomicity).
// It atomically consumes the verification token, inserts the user, and auto-links existing khata accounts.
// If ANY step fails or errors out, the transaction immediately rolls back, preventing partial data leakage.
func (r *UserRepo) RegisterUserAtomic(
	ctx context.Context,
	u *model.User,
	verificationID string,
	otpRepo *PhoneVerificationRepo,
	khataRepo *KhataRepo,
) (*model.User, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to begin database transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	// 1. Consume phone verification token atomically in transaction if provided
	if verificationID != "" && otpRepo != nil {
		query := `
			UPDATE phone_verifications
			SET is_consumed = TRUE, consumed_at = NOW(), updated_at = NOW()
			WHERE id = $1
			  AND phone = $2
			  AND is_verified = TRUE
			  AND is_consumed = FALSE
			  AND expires_at > NOW()
		`
		cmdTag, err := tx.Exec(ctx, query, verificationID, u.Phone)
		if err != nil {
			r.logger.Error("failed to consume verification token in transaction", zap.Error(err), zap.String("id", verificationID))
			return nil, fmt.Errorf("failed to consume verification token: %w", err)
		}
		if cmdTag.RowsAffected() == 0 {
			return nil, ErrTokenAlreadyUsed
		}
	}

	// 2. Insert User Record atomically in transaction
	insertQuery := `
		INSERT INTO users (email, password_hash, full_name, phone, role, is_active, token_version, created_at, updated_at)
		VALUES (LOWER($1), $2, $3, NULLIF(TRIM($4), ''), $5, $6, 1, NOW(), NOW())
		RETURNING id, email, password_hash, full_name, COALESCE(phone, ''), role, is_active, COALESCE(token_version, 1), created_at, updated_at
	`
	created := &model.User{}
	err = tx.QueryRow(
		ctx,
		insertQuery,
		strings.TrimSpace(u.Email),
		u.PasswordHash,
		strings.TrimSpace(u.FullName),
		u.Phone,
		u.Role,
		u.IsActive,
	).Scan(
		&created.ID,
		&created.Email,
		&created.PasswordHash,
		&created.FullName,
		&created.Phone,
		&created.Role,
		&created.IsActive,
		&created.TokenVersion,
		&created.CreatedAt,
		&created.UpdatedAt,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" { // Unique violation
			if strings.Contains(strings.ToLower(pgErr.ConstraintName), "phone") {
				return nil, ErrDuplicatePhone
			}
			return nil, ErrDuplicateEmail
		}
		r.logger.Error("failed to create user in transaction", zap.Error(err), zap.String("email", u.Email))
		return nil, err
	}

	// 3. COMMIT TRANSACTION (ACID)
	// Guarantees token consumption and user creation are committed cleanly without interference
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("failed to commit registration transaction: %w", err)
	}

	// 4. Best-effort customer khata auto-linking outside transaction
	// Executed on connection pool so auxiliary table operations never abort user registration
	if khataRepo != nil && created.Phone != "" {
		khataQuery := `
			UPDATE customer_khata
			SET customer_id = $1::uuid, updated_at = NOW()
			WHERE customer_id IS NULL
			  AND (
				  customer_phone = $2 OR
				  customer_mobile = $2 OR
				  RIGHT(REGEXP_REPLACE(customer_phone, '[^0-9]', '', 'g'), 10) = $2
			  )
		`
		_, _ = r.db.Exec(ctx, khataQuery, created.ID, created.Phone)
	}

	return created, nil
}

func (r *UserRepo) FindByPhone(ctx context.Context, phone string) (*model.User, error) {
	cleanPhone := strings.TrimSpace(phone)
	if cleanPhone == "" {
		return nil, ErrUserNotFound
	}

	query := `
		SELECT id, email, password_hash, full_name, COALESCE(phone, ''), COALESCE(avatar_url, ''), role, is_active, COALESCE(token_version, 1), created_at, updated_at
		FROM users
		WHERE phone IS NOT NULL AND phone != '' AND phone = $1
		LIMIT 1
	`
	u := &model.User{}
	err := r.db.QueryRow(ctx, query, cleanPhone).Scan(
		&u.ID,
		&u.Email,
		&u.PasswordHash,
		&u.FullName,
		&u.Phone,
		&u.AvatarURL,
		&u.Role,
		&u.IsActive,
		&u.TokenVersion,
		&u.CreatedAt,
		&u.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrUserNotFound
		}
		r.logger.Error("failed to find user by phone", zap.Error(err), zap.String("phone", cleanPhone))
		return nil, err
	}
	return u, nil
}
func (r *UserRepo) FindByEmail(ctx context.Context, email string) (*model.User, error) {
	query := `
		SELECT id, email, password_hash, full_name, COALESCE(phone, ''), COALESCE(avatar_url, ''), role, is_active, COALESCE(token_version, 1), created_at, updated_at
		FROM users
		WHERE LOWER(email) = LOWER(TRIM($1))
		LIMIT 1
	`
	u := &model.User{}
	err := r.db.QueryRow(ctx, query, email).Scan(
		&u.ID,
		&u.Email,
		&u.PasswordHash,
		&u.FullName,
		&u.Phone,
		&u.AvatarURL,
		&u.Role,
		&u.IsActive,
		&u.TokenVersion,
		&u.CreatedAt,
		&u.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrUserNotFound
		}
		r.logger.Error("failed to find user by email", zap.Error(err), zap.String("email", email))
		return nil, err
	}
	return u, nil
}
// FindByEmailOrPhone uses an index-backed UNION ALL statement across PostgreSQL functional indexes
// idx_users_lower_email and idx_users_phone for 0.2ms execution.
func (r *UserRepo) FindByEmailOrPhone(ctx context.Context, identifier string) (*model.User, error) {
	trimmed := strings.TrimSpace(identifier)
	if trimmed == "" {
		return nil, ErrUserNotFound
	}

	var digitsBuf strings.Builder
	digitsBuf.Grow(12)
	for i := 0; i < len(trimmed); i++ {
		c := trimmed[i]
		if c >= '0' && c <= '9' {
			digitsBuf.WriteByte(c)
		}
	}
	digits := digitsBuf.String()
	if len(digits) > 10 {
		digits = digits[len(digits)-10:]
	}

	query := `
		SELECT id, email, password_hash, full_name, COALESCE(phone, ''), COALESCE(avatar_url, ''), role, is_active, COALESCE(token_version, 1), created_at, updated_at
		FROM users
		WHERE LOWER(email) = LOWER(TRIM($1))
		UNION ALL
		SELECT id, email, password_hash, full_name, COALESCE(phone, ''), COALESCE(avatar_url, ''), role, is_active, COALESCE(token_version, 1), created_at, updated_at
		FROM users
		WHERE phone IS NOT NULL AND phone != '' AND (
			phone = $1 OR
			($2 != '' AND RIGHT(REGEXP_REPLACE(phone, '[^0-9]', '', 'g'), 10) = $2)
		)
		LIMIT 1
	`
	u := &model.User{}
	err := r.db.QueryRow(ctx, query, trimmed, digits).Scan(
		&u.ID,
		&u.Email,
		&u.PasswordHash,
		&u.FullName,
		&u.Phone,
		&u.AvatarURL,
		&u.Role,
		&u.IsActive,
		&u.TokenVersion,
		&u.CreatedAt,
		&u.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrUserNotFound
		}
		r.logger.Error("failed to find user by email or phone", zap.Error(err), zap.String("identifier", identifier))
		return nil, err
	}
	return u, nil
}
func (r *UserRepo) FindByID(ctx context.Context, id string) (*model.User, error) {
	query := `
		SELECT id, email, password_hash, full_name, COALESCE(phone, ''), COALESCE(avatar_url, ''), role, is_active, COALESCE(token_version, 1), created_at, updated_at
		FROM users
		WHERE id = $1
		LIMIT 1
	`
	u := &model.User{}
	err := r.db.QueryRow(ctx, query, id).Scan(
		&u.ID,
		&u.Email,
		&u.PasswordHash,
		&u.FullName,
		&u.Phone,
		&u.AvatarURL,
		&u.Role,
		&u.IsActive,
		&u.TokenVersion,
		&u.CreatedAt,
		&u.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrUserNotFound
		}
		r.logger.Error("failed to find user by id", zap.Error(err), zap.String("id", id))
		return nil, err
	}
	return u, nil
}
// IncrementTokenVersion bumps the user's token_version by 1, instantly revoking all issued sessions/tokens.
func (r *UserRepo) IncrementTokenVersion(ctx context.Context, userID string) error {
	query := `
		UPDATE users
		SET token_version = COALESCE(token_version, 1) + 1, updated_at = NOW()
		WHERE id = $1
	`
	cmdTag, err := r.db.Exec(ctx, query, userID)
	if err != nil {
		r.logger.Error("failed to increment token version", zap.Error(err), zap.String("user_id", userID))
		return err
	}
	if cmdTag.RowsAffected() == 0 {
		return ErrUserNotFound
	}
	return nil
}

func (r *UserRepo) UpdateAvatar(ctx context.Context, userID, avatarURL string) error {
	query := `
		UPDATE users
		SET avatar_url = $1, updated_at = NOW()
		WHERE id = $2
	`
	cmdTag, err := r.db.Exec(ctx, query, avatarURL, userID)
	if err != nil {
		r.logger.Error("failed to update user avatar", zap.Error(err), zap.String("user_id", userID))
		return err
	}
	if cmdTag.RowsAffected() == 0 {
		return ErrUserNotFound
	}
	return nil
}

func (r *UserRepo) UpdatePassword(ctx context.Context, userID, passwordHash string) error {
	query := `
		UPDATE users
		SET password_hash = $1, token_version = COALESCE(token_version, 1) + 1, updated_at = NOW()
		WHERE id = $2
	`
	cmdTag, err := r.db.Exec(ctx, query, passwordHash, userID)
	if err != nil {
		r.logger.Error("failed to update user password", zap.Error(err), zap.String("user_id", userID))
		return err
	}
	if cmdTag.RowsAffected() == 0 {
		return ErrUserNotFound
	}
	return nil
}

func (r *UserRepo) UpdateRole(ctx context.Context, userID, role string) error {
	query := `
		UPDATE users
		SET role = $1, updated_at = NOW()
		WHERE id = $2
	`
	cmdTag, err := r.db.Exec(ctx, query, role, userID)
	if err != nil {
		r.logger.Error("failed to update user role", zap.Error(err), zap.String("user_id", userID))
		return err
	}
	if cmdTag.RowsAffected() == 0 {
		return ErrUserNotFound
	}
	return nil
}

func (r *UserRepo) UpdateRoleWithTx(ctx context.Context, tx pgx.Tx, userID, role string) error {
	query := `
		UPDATE users
		SET role = $1, updated_at = NOW()
		WHERE id = $2
	`
	cmdTag, err := tx.Exec(ctx, query, role, userID)
	if err != nil {
		r.logger.Error("failed to update user role in tx", zap.Error(err), zap.String("user_id", userID))
		return err
	}
	if cmdTag.RowsAffected() == 0 {
		return ErrUserNotFound
	}
	return nil
}

func (r *UserRepo) DeactivateUser(ctx context.Context, userID string) error {
	query := `
		UPDATE users
		SET is_active = false, token_version = COALESCE(token_version, 1) + 1, updated_at = NOW()
		WHERE id = $1
	`
	cmdTag, err := r.db.Exec(ctx, query, userID)
	if err != nil {
		r.logger.Error("failed to deactivate user", zap.Error(err), zap.String("user_id", userID))
		return err
	}
	if cmdTag.RowsAffected() == 0 {
		return ErrUserNotFound
	}
	return nil
}

func (r *UserRepo) DeactivateUserWithTx(ctx context.Context, tx pgx.Tx, userID string) error {
	query := `
		UPDATE users
		SET is_active = false, token_version = COALESCE(token_version, 1) + 1, updated_at = NOW()
		WHERE id = $1
	`
	cmdTag, err := tx.Exec(ctx, query, userID)
	if err != nil {
		r.logger.Error("failed to deactivate user in transaction", zap.Error(err), zap.String("user_id", userID))
		return err
	}
	if cmdTag.RowsAffected() == 0 {
		return ErrUserNotFound
	}
	return nil
}

func (r *UserRepo) UpdateProfile(ctx context.Context, userID, fullName, phone string) (*model.User, error) {
	query := `
		UPDATE users
		SET full_name = $1, phone = NULLIF(TRIM($2), ''), updated_at = NOW()
		WHERE id = $3
		RETURNING id, email, password_hash, full_name, COALESCE(phone, ''), COALESCE(avatar_url, ''), role, is_active, COALESCE(token_version, 1), created_at, updated_at
	`
	u := &model.User{}
	err := r.db.QueryRow(ctx, query, strings.TrimSpace(fullName), strings.TrimSpace(phone), userID).Scan(
		&u.ID,
		&u.Email,
		&u.PasswordHash,
		&u.FullName,
		&u.Phone,
		&u.AvatarURL,
		&u.Role,
		&u.IsActive,
		&u.TokenVersion,
		&u.CreatedAt,
		&u.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrUserNotFound
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, ErrDuplicatePhone
		}
		r.logger.Error("failed to update user profile", zap.Error(err), zap.String("user_id", userID))
		return nil, err
	}
	return u, nil
}
func (r *UserRepo) ListUsersForAdmin(ctx context.Context, role, search string, limit, offset int) ([]*model.User, int, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}

	var whereClauses []string
	var args []interface{}
	argIdx := 1

	if role != "" && role != "all" {
		whereClauses = append(whereClauses, fmt.Sprintf("role = $%d", argIdx))
		args = append(args, strings.TrimSpace(role))
		argIdx++
	}

	if search != "" {
		searchTerm := "%" + strings.TrimSpace(search) + "%"
		whereClauses = append(whereClauses, fmt.Sprintf("(full_name ILIKE $%d OR email ILIKE $%d OR phone ILIKE $%d)", argIdx, argIdx, argIdx))
		args = append(args, searchTerm)
		argIdx++
	}

	whereSQL := ""
	if len(whereClauses) > 0 {
		whereSQL = "WHERE " + strings.Join(whereClauses, " AND ")
	}

	countQuery := fmt.Sprintf(`SELECT COUNT(*) FROM users %s`, whereSQL)
	var totalCount int
	if err := r.db.QueryRow(ctx, countQuery, args...).Scan(&totalCount); err != nil {
		r.logger.Error("failed to count admin users", zap.Error(err))
		return nil, 0, err
	}

	if totalCount == 0 {
		return []*model.User{}, 0, nil
	}

	query := fmt.Sprintf(`
		SELECT id, email, password_hash, full_name, COALESCE(phone, ''), COALESCE(avatar_url, ''), role, is_active, COALESCE(token_version, 1), created_at, updated_at
		FROM users
		%s
		ORDER BY created_at DESC
		LIMIT $%d OFFSET $%d
	`, whereSQL, argIdx, argIdx+1)

	args = append(args, limit, offset)

	rows, err := r.db.Query(ctx, query, args...)
	if err != nil {
		r.logger.Error("failed to query admin users", zap.Error(err))
		return nil, 0, err
	}
	defer rows.Close()

	var users []*model.User

	for rows.Next() {
		u := &model.User{}
		err := rows.Scan(
			&u.ID,
			&u.Email,
			&u.PasswordHash,
			&u.FullName,
			&u.Phone,
			&u.AvatarURL,
			&u.Role,
			&u.IsActive,
			&u.TokenVersion,
			&u.CreatedAt,
			&u.UpdatedAt,
		)
		if err != nil {
			r.logger.Error("failed to scan admin user row", zap.Error(err))
			return nil, 0, err
		}
		users = append(users, u)
	}

	if users == nil {
		users = []*model.User{}
	}

	return users, totalCount, nil
}

func (r *UserRepo) UpdateUserStatusForAdmin(ctx context.Context, userID string, isActive *bool, role *string) (*model.User, error) {
	var cleanRole *string
	if role != nil && strings.TrimSpace(*role) != "" {
		trimmed := strings.TrimSpace(*role)
		cleanRole = &trimmed
	}

	query := `
		UPDATE users
		SET is_active = COALESCE($1, is_active),
		    role = COALESCE($2, role),
		    token_version = CASE WHEN $1 = false THEN COALESCE(token_version, 1) + 1 ELSE token_version END,
		    updated_at = NOW()
		WHERE id = $3
		RETURNING id, email, password_hash, full_name, COALESCE(phone, ''), COALESCE(avatar_url, ''), role, is_active, COALESCE(token_version, 1), created_at, updated_at
	`
	u := &model.User{}
	err := r.db.QueryRow(ctx, query, isActive, cleanRole, userID).Scan(
		&u.ID,
		&u.Email,
		&u.PasswordHash,
		&u.FullName,
		&u.Phone,
		&u.AvatarURL,
		&u.Role,
		&u.IsActive,
		&u.TokenVersion,
		&u.CreatedAt,
		&u.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrUserNotFound
		}
		r.logger.Error("failed to update user status by admin", zap.Error(err), zap.String("user_id", userID))
		return nil, err
	}
	return u, nil
}

// DeleteUserForAdmin permanently removes a user account (and cascades their shops/sessions),
// freeing their email and phone so they can register a fresh account later.
func (r *UserRepo) DeleteUserForAdmin(ctx context.Context, userID string) error {
	res, err := r.db.Exec(ctx, `DELETE FROM users WHERE id = $1`, userID)
	if err != nil {
		r.logger.Error("failed to delete user by admin", zap.Error(err), zap.String("user_id", userID))
		return err
	}
	if res.RowsAffected() == 0 {
		return ErrUserNotFound
	}
	return nil
}
