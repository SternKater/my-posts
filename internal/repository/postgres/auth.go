package postgres

import (
	"context"
	"errors"
	"fmt"
	"my-post/internal/domain"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
)

type AuthRepository struct {
	pool *pgxpool.Pool
}

func NewAuthRepository(pool *pgxpool.Pool) *AuthRepository {
	return &AuthRepository{pool: pool}
}

func (r *AuthRepository) CreateUser(
	ctx context.Context,
	login, passwordHash, userIdentify string,
) (*domain.Auth, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("context: %w: %v", domain.ErrInternal, err)
	}

	const query = `
		INSERT INTO users (login, password_hash)
		VALUES ($1, $2)
		ON CONFLICT (lower(login)) DO NOTHING
		RETURNING id, login
	`

	var userID int64
	var userName string

	err := r.pool.QueryRow(ctx, query, login, passwordHash).
		Scan(&userID, &userName)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrUserAlreadyExists
	}

	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("context: %w: %v", domain.ErrInternal, ctxErr)
		}

		return nil, fmt.Errorf("create user: %w: %v", domain.ErrInternal, err)
	}

	return &domain.Auth{
		ID:   userID,
		Name: userName,
	}, nil
}

func (r *AuthRepository) LoginUser(
	ctx context.Context,
	login, password, userIdentify string,
) (*domain.Auth, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("context: %w: %v", domain.ErrInternal, err)
	}
	if strings.TrimSpace(login) == "" ||
		strings.TrimSpace(password) == "" ||
		len(password) > 72 {
		return nil, domain.ErrInvalidCredentials
	}

	const query = `
		SELECT id, login, password_hash
		FROM users
		WHERE lower(login) = lower($1)
		  AND deleted_datetime IS NULL
	`

	var userID int64
	var userName, passwordHash string

	err := r.pool.QueryRow(ctx, query, login).
		Scan(&userID, &userName, &passwordHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrInvalidCredentials
	}
	if err != nil {
		return nil, fmt.Errorf("login user: query user: %w: %v", domain.ErrInternal, err)
	}

	err = bcrypt.CompareHashAndPassword(
		[]byte(passwordHash),
		[]byte(password),
	)

	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, fmt.Errorf("context: %w: %v", domain.ErrInternal, ctxErr)
	}

	if errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
		return nil, domain.ErrInvalidCredentials
	}
	if err != nil {
		return nil, fmt.Errorf("login user: compare password hash: %w: %v", domain.ErrInternal, err)
	}

	return &domain.Auth{
		ID:   userID,
		Name: userName,
	}, nil
}

// Check ownership again after acquiring the lock. A late logout must not erase
// a fresh login or a different device's tokens.
func (r *AuthRepository) LogoutUser(
	ctx context.Context,
	userID, refreshTokenID int64,
	userIdentify string,
) error {
	const query = `
		DELETE FROM refresh_tokens WHERE user_id = $1 AND user_identify_string = $3
		AND EXISTS (
			SELECT 1 FROM refresh_tokens
			WHERE user_id = $1 AND id = $2 AND user_identify_string = $3
		)
		RETURNING id
	`
	id, err := r.writeRefreshToken(ctx, "logout user", userID, query, refreshTokenID, userIdentify)
	if err != nil {
		return err
	}
	if id == 0 {
		return domain.ErrInvalidAccessToken
	}
	return nil
}

func (r *AuthRepository) SaveRefreshToken(
	ctx context.Context,
	token domain.AuthRefreshToken,
) error {
	_, err := r.CreateRefreshToken(ctx, token)
	return err
}

// A new login replaces the previous login on this device only.
func (r *AuthRepository) CreateRefreshToken(
	ctx context.Context,
	token domain.AuthRefreshToken,
) (int64, error) {
	const query = `
		WITH previous AS (
			DELETE FROM refresh_tokens
			WHERE user_id = $1 AND user_identify_string = $2
		)
		INSERT INTO refresh_tokens (user_id, user_identify_string, token_value, expires_at)
		SELECT id, $2, $3, $4 FROM users
		WHERE id = $1 AND deleted_datetime IS NULL
		RETURNING id
	`
	id, err := r.writeRefreshToken(
		ctx,
		"create refresh token",
		token.UserID,
		query,
		token.UserIdentifyString,
		token.TokenValue,
		token.ExpiresAt,
	)
	if err != nil {
		return 0, err
	}
	if id == 0 {
		return 0, domain.ErrInvalidCredentials
	}
	return id, nil
}

func (r *AuthRepository) GetRefreshToken(
	ctx context.Context,
	refreshToken string,
) (*domain.AuthRefreshToken, time.Time, error) {
	const query = `
		SELECT rt.user_id, rt.user_identify_string, rt.expires_at, rt.used_at, clock_timestamp()
		FROM refresh_tokens rt JOIN users u ON u.id = rt.user_id
		WHERE rt.token_value = $1 AND u.deleted_datetime IS NULL
	`
	token := &domain.AuthRefreshToken{TokenValue: refreshToken}
	var now time.Time
	err := r.pool.QueryRow(ctx, query, refreshToken).Scan(
		&token.UserID, &token.UserIdentifyString, &token.ExpiresAt, &token.UsedAt, &now,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, now, domain.ErrInvalidRefreshToken
	}
	if err != nil {
		return nil, now, refreshTokenError("get refresh token", err)
	}
	return token, now, nil
}

// Only the request that actually consumed the old row may insert its successor.
func (r *AuthRepository) RotateRefreshToken(
	ctx context.Context,
	oldRefreshToken *domain.AuthRefreshToken,
	newRefreshToken string,
	expiresAt time.Time,
) (int64, error) {
	const query = `
		WITH locked AS (
			SELECT id FROM refresh_tokens
			WHERE user_id = $1 AND token_value = $2 AND user_identify_string = $3
			FOR UPDATE
		), used AS (
			UPDATE refresh_tokens rt SET used_at = clock_timestamp()
			FROM locked
			WHERE rt.id = locked.id AND rt.used_at IS NULL
			  AND rt.expires_at > clock_timestamp()
			RETURNING rt.user_id, rt.user_identify_string
		), duplicates AS (
			DELETE FROM refresh_tokens rt USING used
			WHERE rt.user_id = used.user_id AND rt.user_identify_string = used.user_identify_string
			  AND rt.token_value <> $2 AND rt.used_at IS NULL
		)
		INSERT INTO refresh_tokens (user_id, user_identify_string, token_value, expires_at)
		SELECT user_id, user_identify_string, $4, $5 FROM used
		RETURNING id
	`
	return r.writeRefreshToken(
		ctx,
		"rotate refresh token",
		oldRefreshToken.UserID,
		query,
		oldRefreshToken.TokenValue,
		oldRefreshToken.UserIdentifyString,
		newRefreshToken,
		expiresAt,
	)
}

// Recheck the old token in the same snapshot. A concurrent sign-in removes the
// old rows, so a retry cannot retrieve a different login's active refresh.
func (r *AuthRepository) GetActiveRefreshToken(
	ctx context.Context,
	oldRefreshToken *domain.AuthRefreshToken,
) (int64, string, error) {
	const query = `
		SELECT active.id, active.token_value
		FROM refresh_tokens previous
		JOIN refresh_tokens active ON active.user_id = previous.user_id
			AND active.user_identify_string = previous.user_identify_string
		JOIN users u ON u.id = active.user_id
		WHERE previous.user_id = $1 AND previous.token_value = $2
		  AND previous.user_identify_string = $3 AND previous.used_at IS NOT NULL
		  AND previous.expires_at > clock_timestamp() AND u.deleted_datetime IS NULL
		  AND active.used_at IS NULL AND active.expires_at > clock_timestamp()
		ORDER BY active.id DESC LIMIT 1
	`
	var id int64
	var refreshToken string
	err := r.pool.QueryRow(
		ctx,
		query,
		oldRefreshToken.UserID,
		oldRefreshToken.TokenValue,
		oldRefreshToken.UserIdentifyString,
	).Scan(&id, &refreshToken)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, "", domain.ErrInvalidRefreshToken
	}
	if err != nil {
		return 0, "", refreshTokenError("get active refresh token", err)
	}
	return id, refreshToken, nil
}

func (r *AuthRepository) DeleteRefreshToken(
	ctx context.Context,
	oldRefreshToken *domain.AuthRefreshToken,
) error {
	_, err := r.writeRefreshToken(ctx, "delete refresh token", oldRefreshToken.UserID,
		`DELETE FROM refresh_tokens WHERE user_id = $1 AND token_value = $2 RETURNING id`,
		oldRefreshToken.TokenValue)
	return err
}

func (r *AuthRepository) DeleteUserRefreshTokens(
	ctx context.Context,
	oldRefreshToken *domain.AuthRefreshToken,
) error {
	const query = `
		DELETE FROM refresh_tokens WHERE user_id = $1
		AND EXISTS (
			SELECT 1 FROM refresh_tokens
			WHERE user_id = $1 AND token_value = $2
			  AND user_identify_string = $3 AND used_at IS NOT NULL
		)
		RETURNING id
	`
	id, err := r.writeRefreshToken(
		ctx,
		"delete user refresh tokens",
		oldRefreshToken.UserID,
		query,
		oldRefreshToken.TokenValue,
		oldRefreshToken.UserIdentifyString,
	)
	if err != nil {
		return err
	}
	if id == 0 {
		return domain.ErrInvalidRefreshToken
	}
	return nil
}

func (r *AuthRepository) DeleteUser(
	ctx context.Context,
	userID int64,
) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("context: %w: %v", domain.ErrInternal, err)
	}

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{
		IsoLevel: pgx.ReadCommitted,
	})
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return fmt.Errorf("context: %w: %v", domain.ErrInternal, ctxErr)
		}
		return fmt.Errorf("delete user: begin transaction: %w: %v", domain.ErrInternal, err)
	}
	defer tx.Rollback(ctx)

	const query = `
		UPDATE users
		SET deleted_datetime = NOW()
		WHERE id = $1
		  AND deleted_datetime IS NULL
	`

	result, err := tx.Exec(ctx, query, userID)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return fmt.Errorf("context: %w: %v", domain.ErrInternal, ctxErr)
		}
		return fmt.Errorf("delete user: mark deleted: %w: %v", domain.ErrInternal, err)
	}

	if result.RowsAffected() == 0 {
		return domain.ErrInvalidAccessToken
	}

	const deleteTokensQuery = `
		DELETE FROM refresh_tokens
		WHERE user_id = $1
	`

	_, err = tx.Exec(ctx, deleteTokensQuery, userID)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return fmt.Errorf("context: %w: %v", domain.ErrInternal, ctxErr)
		}
		return fmt.Errorf("delete user: delete refresh tokens: %w: %v", domain.ErrInternal, err)
	}

	if err := tx.Commit(ctx); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return fmt.Errorf("context: %w: %v", domain.ErrInternal, ctxErr)
		}
		return fmt.Errorf("delete user: commit transaction: %w: %v", domain.ErrInternal, err)
	}

	return nil
}

func (r *AuthRepository) IsUserActive(
	ctx context.Context,
	userID int64,
) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, fmt.Errorf("context: %w: %v", domain.ErrInternal, err)
	}

	const query = `
		SELECT EXISTS (
			SELECT 1
			FROM users
			WHERE id = $1
			  AND deleted_datetime IS NULL
		)
	`

	var active bool

	err := r.pool.QueryRow(ctx, query, userID).
		Scan(&active)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return false, fmt.Errorf("context: %w: %v", domain.ErrInternal, ctxErr)
		}
		return false, fmt.Errorf("check user active: %w: %v", domain.ErrInternal, err)
	}

	return active, nil
}

// A rotation retains the old row. Logout and replay remove all rows in scope,
// invalidating the corresponding access tokens even before their JWT expiry.
func (r *AuthRepository) IsSessionActive(
	ctx context.Context,
	userID, refreshTokenID int64,
) (bool, error) {
	if userID <= 0 || refreshTokenID <= 0 {
		return false, nil
	}
	const query = `
		SELECT EXISTS (
			SELECT 1 FROM users u JOIN refresh_tokens rt ON rt.user_id = u.id
			WHERE u.id = $1 AND u.deleted_datetime IS NULL
			  AND rt.id = $2 AND rt.expires_at > clock_timestamp()
		)
	`
	var active bool
	if err := r.pool.QueryRow(ctx, query, userID, refreshTokenID).Scan(&active); err != nil {
		return false, refreshTokenError("check session", err)
	}
	return active, nil
}

// PostgreSQL DETAIL may include token_value. Keep only the operation and SQLSTATE.
func refreshTokenError(op string, err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return fmt.Errorf("%s: %w: SQLSTATE %s", op, domain.ErrInternal, pgErr.Code)
	}
	return fmt.Errorf("%s: %w: %T", op, domain.ErrInternal, err)
}

// SendBatch holds the user lock through the write in one implicit transaction.
// At READ COMMITTED the write sees changes made while waiting for the lock.
// The first query parameter is always userID. Zero means no rows changed.
func (r *AuthRepository) writeRefreshToken(
	ctx context.Context,
	op string,
	userID int64,
	query string,
	args ...any,
) (int64, error) {
	var batch pgx.Batch
	batch.Queue(`SELECT id FROM users WHERE id = $1 FOR UPDATE`, userID)
	var id int64
	batch.Queue(query, append([]any{userID}, args...)...).QueryRow(func(row pgx.Row) error {
		return row.Scan(&id)
	})
	err := r.pool.SendBatch(ctx, &batch).Close()
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, refreshTokenError(op, err)
	}
	return id, nil
}
