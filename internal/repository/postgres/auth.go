package postgres

import (
	"context"
	"errors"
	"fmt"
	"my-post/internal/domain"
	"strings"

	"github.com/jackc/pgx/v5"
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

func (r *AuthRepository) LogoutUser(
	ctx context.Context,
	userId int64,
	userIdentify string,
) error {
	return domain.ErrInvalidRefreshToken
}

func (r *AuthRepository) NewTokenUser(
	ctx context.Context,
	refreshToken, userIdentify string,
) (*domain.Auth, error) {
	return nil, domain.ErrInvalidRefreshToken
}

func (r *AuthRepository) SaveRefreshToken(
	ctx context.Context,
	token domain.AuthRefreshToken,
) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("context: %w: %v", domain.ErrInternal, err)
	}

	const query = `
		INSERT INTO refresh_tokens (
			user_id,
			token_value,
			expires_at,
			user_identify_string
		)
		SELECT id, $2, $3, $4
		FROM users
		WHERE id = $1
		  AND deleted_datetime IS NULL
		FOR SHARE
	`

	result, err := r.pool.Exec(
		ctx,
		query,
		token.UserID,
		token.TokenValue,
		token.ExpiresAt,
		token.UserIdentifyString,
	)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return fmt.Errorf("context: %w: %v", domain.ErrInternal, ctxErr)
		}

		return fmt.Errorf("save refresh token: %w: %v", domain.ErrInternal, err)
	}

	if result.RowsAffected() == 0 {
		return domain.ErrInvalidCredentials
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
