//go:build integration

package postgres_test

import (
	"errors"
	"os"
	"testing"

	"my-post/internal/domain"
	"my-post/internal/repository/postgres"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestCreateUser_CaseInsensitiveUnique(t *testing.T) {
	dsn := os.Getenv("TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Fatal("set TEST_POSTGRES_DSN to a test database with migrations applied")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("config error: %v", err)
	}

	// Keep both inserts in one session and never fall back to public.users.
	cfg.MaxConns = 1
	cfg.ConnConfig.RuntimeParams["search_path"] = "pg_temp"
	ctx := t.Context()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("create pool: %v", err)
	}
	t.Cleanup(pool.Close)

	if _, err := pool.Exec(ctx, "CREATE TEMP TABLE users (LIKE public.users INCLUDING ALL)"); err != nil {
		t.Fatalf("create temporary users table: %v", err)
	}

	repo := postgres.NewAuthRepository(pool)

	_, err = repo.CreateUser(ctx, "Dmitry", "hash123", "iphone-1")
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	_, err = repo.CreateUser(ctx, "dMitRY", "hash456", "iphone-2")
	if !errors.Is(err, domain.ErrUserAlreadyExists) {
		t.Fatalf("expected ErrUserAlreadyExists, got %v", err)
	}
}
