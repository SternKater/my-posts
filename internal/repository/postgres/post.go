package postgres

import (
	"context"
	"errors"
	"fmt"

	"my-post/internal/domain"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostRepository struct {
	pool *pgxpool.Pool
}

func NewPostRepository(pool *pgxpool.Pool) *PostRepository {
	return &PostRepository{pool: pool}
}

func (r *PostRepository) ListPosts(
	ctx context.Context,
	offset int64,
	limit int32,
) ([]domain.Post, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("context: %w: %v", domain.ErrInternal, err)
	}

	const query = `
		SELECT id::text, author_id, title, body, created_at, updated_at
		FROM posts
		ORDER BY posts.created_at DESC, posts.id DESC
		LIMIT $1 OFFSET $2
	`

	rows, err := r.pool.Query(ctx, query, limit, offset)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("context: %w: %v", domain.ErrInternal, ctxErr)
		}
		return nil, fmt.Errorf("list posts: query: %w: %v", domain.ErrInternal, err)
	}

	defer rows.Close()

	posts := make([]domain.Post, 0)

	for rows.Next() {
		var post domain.Post

		err := rows.Scan(
			&post.ID,
			&post.AuthorID,
			&post.Title,
			&post.Body,
			&post.CreatedAt,
			&post.UpdatedAt,
		)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, fmt.Errorf("context: %w: %v", domain.ErrInternal, ctxErr)
			}
			return nil, fmt.Errorf("list posts: scan row: %w: %v", domain.ErrInternal, err)
		}

		posts = append(posts, post)
	}

	if err := rows.Err(); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("context: %w: %v", domain.ErrInternal, ctxErr)
		}
		return nil, fmt.Errorf("list posts: iterate rows: %w: %v", domain.ErrInternal, err)
	}

	return posts, nil
}

func (r *PostRepository) GetPost(
	ctx context.Context,
	postID string,
) (*domain.Post, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("context: %w: %v", domain.ErrInternal, err)
	}

	const query = `
		SELECT id::text, author_id, title, body, created_at, updated_at
		FROM posts
		WHERE id = $1::text::uuid
	`

	var post domain.Post

	err := r.pool.QueryRow(ctx, query, postID).
		Scan(
			&post.ID,
			&post.AuthorID,
			&post.Title,
			&post.Body,
			&post.CreatedAt,
			&post.UpdatedAt,
		)

	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrPostNotFound
	}

	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("context: %w: %v", domain.ErrInternal, ctxErr)
		}
		return nil, fmt.Errorf("get post: %w: %v", domain.ErrInternal, err)
	}

	return &post, nil
}

func (r *PostRepository) CreatePost(
	ctx context.Context,
	userID int64,
	title, body string,
) (*domain.Post, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("context: %w: %v", domain.ErrInternal, err)
	}

	const query = `
		INSERT INTO posts (author_id, title, body)
		VALUES ($1, $2, $3)
		RETURNING id::text, author_id, title, body, created_at, updated_at
	`

	var post domain.Post

	err := r.pool.QueryRow(ctx, query, userID, title, body).
		Scan(
			&post.ID,
			&post.AuthorID,
			&post.Title,
			&post.Body,
			&post.CreatedAt,
			&post.UpdatedAt,
		)

	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("context: %w: %v", domain.ErrInternal, ctxErr)
		}

		var pgErr *pgconn.PgError

		if errors.As(err, &pgErr) && pgErr.Code == "23503" {
			return nil, domain.ErrUserNotFound
		}

		return nil, fmt.Errorf("create post: %w: %v", domain.ErrInternal, err)
	}

	return &post, nil
}

func (r *PostRepository) UpdatePost(
	ctx context.Context,
	userID int64,
	postID string,
	title, body string,
) (*domain.Post, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("context: %w: %v", domain.ErrInternal, err)
	}

	const query = `
		UPDATE posts
		SET title = $3,
		    body = $4,
		    updated_at = NOW()
		WHERE id = $1::text::uuid
		  AND author_id = $2
		RETURNING id::text, author_id, title, body, created_at, updated_at
	`

	var post domain.Post

	err := r.pool.QueryRow(ctx, query, postID, userID, title, body).
		Scan(
			&post.ID,
			&post.AuthorID,
			&post.Title,
			&post.Body,
			&post.CreatedAt,
			&post.UpdatedAt,
		)

	if errors.Is(err, pgx.ErrNoRows) {
		return nil, r.classifyWriteMiss(ctx, userID, postID)
	}

	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("context: %w: %v", domain.ErrInternal, ctxErr)
		}
		return nil, fmt.Errorf("update post: %w: %v", domain.ErrInternal, err)
	}

	return &post, nil
}

func (r *PostRepository) DeletePost(
	ctx context.Context,
	userID int64,
	postID string,
) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("context: %w: %v", domain.ErrInternal, err)
	}

	const query = `
		DELETE FROM posts
		WHERE id = $1::text::uuid
		  AND author_id = $2
	`

	result, err := r.pool.Exec(ctx, query, postID, userID)

	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return fmt.Errorf("context: %w: %v", domain.ErrInternal, ctxErr)
		}
		return fmt.Errorf("delete post: %w: %v", domain.ErrInternal, err)
	}

	if result.RowsAffected() == 0 {
		return r.classifyWriteMiss(ctx, userID, postID)
	}

	return nil
}

func (r *PostRepository) classifyWriteMiss(
	ctx context.Context,
	userID int64,
	postID string,
) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("context: %w: %v", domain.ErrInternal, err)
	}

	const query = `
		SELECT author_id
		FROM posts
		WHERE id = $1::text::uuid
	`

	var authorID int64

	err := r.pool.QueryRow(ctx, query, postID).
		Scan(&authorID)

	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrPostNotFound
	}

	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return fmt.Errorf("context: %w: %v", domain.ErrInternal, ctxErr)
		}
		return fmt.Errorf("classify post write miss: %w: %v", domain.ErrInternal, err)
	}

	if authorID != userID {
		return domain.ErrPostForbidden
	}

	return domain.ErrPostNotFound
}
