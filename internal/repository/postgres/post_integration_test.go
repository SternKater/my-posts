//go:build integration

package postgres_test

import (
	"errors"
	"slices"
	"testing"

	"my-post/internal/domain"
	"my-post/internal/repository/postgres"
)

func TestPostRepository_CRUD(t *testing.T) {
	pool := postgresTestPool(t, 1)
	repo := postgres.NewPostRepository(pool)
	ctx := t.Context()
	author := postgresTestUser(t, pool, "Dmitry")
	other := postgresTestUser(t, pool, "Anna")

	post, err := repo.CreatePost(ctx, author, "First", "Body")
	if err != nil || post == nil || post.ID == "" || post.AuthorID != author ||
		post.Title != "First" || post.Body != "Body" || post.CreatedAt.IsZero() || post.UpdatedAt.IsZero() {
		t.Fatalf("CreatePost = %+v, %v", post, err)
	}
	if got, err := repo.GetPost(ctx, post.ID); err != nil || got == nil || *got != *post {
		t.Fatalf("GetPost = %+v, %v, want %+v", got, err, post)
	}

	if got, err := repo.UpdatePost(ctx, other, post.ID, "Other", "Other"); got != nil || !errors.Is(err, domain.ErrPostForbidden) {
		t.Errorf("update by another user = %+v, %v, want nil, ErrPostForbidden", got, err)
	}
	if err := repo.DeletePost(ctx, other, post.ID); !errors.Is(err, domain.ErrPostForbidden) {
		t.Errorf("delete by another user = %v, want ErrPostForbidden", err)
	}
	if got, err := repo.GetPost(ctx, post.ID); err != nil || got == nil || *got != *post {
		t.Fatalf("post changed after forbidden writes: %+v, %v", got, err)
	}

	updated, err := repo.UpdatePost(ctx, author, post.ID, "Edited", "New body")
	if err != nil || updated == nil || updated.ID != post.ID || updated.AuthorID != author ||
		updated.Title != "Edited" || updated.Body != "New body" || !updated.CreatedAt.Equal(post.CreatedAt) ||
		updated.UpdatedAt.Before(post.UpdatedAt) {
		t.Fatalf("UpdatePost = %+v, %v", updated, err)
	}
	if got, err := repo.GetPost(ctx, post.ID); err != nil || got == nil || *got != *updated {
		t.Fatalf("GetPost after update = %+v, %v, want %+v", got, err, updated)
	}
	if err := repo.DeletePost(ctx, author, post.ID); err != nil {
		t.Fatalf("DeletePost: %v", err)
	}
	if got, err := repo.GetPost(ctx, post.ID); got != nil || !errors.Is(err, domain.ErrPostNotFound) {
		t.Errorf("get deleted post = %+v, %v, want nil, ErrPostNotFound", got, err)
	}
	if got, err := repo.UpdatePost(ctx, author, post.ID, "Missing", "Body"); got != nil || !errors.Is(err, domain.ErrPostNotFound) {
		t.Errorf("update deleted post = %+v, %v, want nil, ErrPostNotFound", got, err)
	}
	if err := repo.DeletePost(ctx, author, post.ID); !errors.Is(err, domain.ErrPostNotFound) {
		t.Errorf("delete missing post = %v, want ErrPostNotFound", err)
	}
}

func TestCreatePost_UserNotFound(t *testing.T) {
	pool := postgresTestPool(t, 1)
	repo := postgres.NewPostRepository(pool)
	got, err := repo.CreatePost(t.Context(), 42, "First", "Body")
	if got != nil || !errors.Is(err, domain.ErrUserNotFound) {
		t.Fatalf("CreatePost = %+v, %v, want nil, ErrUserNotFound", got, err)
	}
}

func TestListPosts_Pagination(t *testing.T) {
	pool := postgresTestPool(t, 1)
	repo := postgres.NewPostRepository(pool)
	author := postgresTestUser(t, pool, "Dmitry")

	// Insert out of order. Equal timestamps straddle the first two pages.
	const insert = `
		INSERT INTO posts (id, author_id, title, body, created_at) VALUES
		('00000000-0000-0000-0000-000000000005', $1, 'oldest', 'body', '2026-01-01'),
		('00000000-0000-0000-0000-000000000002', $1, 'two',    'body', '2026-01-02'),
		('00000000-0000-0000-0000-000000000004', $1, 'four',   'body', '2026-01-02'),
		('00000000-0000-0000-0000-000000000003', $1, 'three',  'body', '2026-01-02'),
		('00000000-0000-0000-0000-000000000001', $1, 'newest', 'body', '2026-01-03')
	`
	if _, err := pool.Exec(t.Context(), insert, author); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name   string
		offset int64
		limit  int32
		want   []string
	}{
		{name: "первая страница", offset: 0, limit: 2, want: []string{"newest", "four"}},
		{name: "вторая страница", offset: 2, limit: 2, want: []string{"three", "two"}},
		{name: "неполная страница", offset: 4, limit: 2, want: []string{"oldest"}},
		{name: "после последней страницы", offset: 6, limit: 2},
		{name: "смещение больше int32", offset: 3000000000, limit: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			posts, err := repo.ListPosts(t.Context(), tt.offset, tt.limit)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, post := range posts {
				if post.ID == "" || post.AuthorID != author || post.Body != "body" || post.CreatedAt.IsZero() || post.UpdatedAt.IsZero() {
					t.Errorf("unexpected post: %+v", post)
				}
				got = append(got, post.Title)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("titles = %v, want %v", got, tt.want)
			}
		})
	}
}
