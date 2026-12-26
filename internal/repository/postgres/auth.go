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
		return nil, err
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
			return nil, ctxErr
		}

		return nil, fmt.Errorf("context: %w", err)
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
		return nil, err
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
		return nil, domain.ErrInternal
	}

	err = bcrypt.CompareHashAndPassword(
		[]byte(passwordHash),
		[]byte(password),
	)

	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}

	if errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
		return nil, domain.ErrInvalidCredentials
	}
	if err != nil {
		return nil, domain.ErrInternal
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
		return err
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
			return ctxErr
		}

		return domain.ErrInternal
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
		return err
	}

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{
		IsoLevel: pgx.ReadCommitted,
	})
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		return domain.ErrInternal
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
			return ctxErr
		}
		return domain.ErrInternal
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
			return ctxErr
		}
		return domain.ErrInternal
	}

	if err := tx.Commit(ctx); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		return domain.ErrInternal
	}

	return nil
}

func (r *AuthRepository) IsUserActive(
	ctx context.Context,
	userID int64,
) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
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
			return false, ctxErr
		}
		return false, domain.ErrInternal
	}

	return active, nil
}
