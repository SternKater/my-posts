//go:build integration

package postgres_test

import (
	"context"
	"crypto/rand"
	"os"
	"strings"
	"testing"
	"time"

	"my-post/internal/repository/postgres"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
)

func postgresTestPool(t *testing.T, maxConns int32) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Fatal("set TEST_POSTGRES_DSN to a test database with migrations applied")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("config error: %v", err)
	}

	// Never fall back to public tables, even if a connection is replaced.
	schema := "pg_temp"
	if maxConns > 1 {
		// Concurrent transactions must see the same rows on different connections.
		schema = "my_posts_test_" + strings.ToLower(rand.Text())
	}
	cfg.MaxConns = maxConns
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	ctx := t.Context()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("create pool: %v", err)
	}
	t.Cleanup(pool.Close)

	create := "CREATE TEMP TABLE "
	if maxConns > 1 {
		if _, err := pool.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
			t.Fatalf("create test schema: %v", err)
		}
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if _, err := pool.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
				t.Errorf("drop test schema: %v", err)
			}
		})
		create = "CREATE TABLE "
	}

	// LIKE INCLUDING ALL copies indexes and identities, but not foreign keys.
	for _, table := range []string{
		"users (LIKE public.users INCLUDING ALL)",
		"refresh_tokens (LIKE public.refresh_tokens INCLUDING ALL, FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE)",
		"posts (LIKE public.posts INCLUDING ALL, FOREIGN KEY (author_id) REFERENCES users(id))",
	} {
		if _, err := pool.Exec(ctx, create+table); err != nil {
			t.Fatalf("create test table %s: %v", table, err)
		}
	}
	return pool
}

func postgresTestUser(t *testing.T, pool *pgxpool.Pool, login string) int64 {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte("secret"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	user, err := postgres.NewAuthRepository(pool).CreateUser(t.Context(), login, string(hash), "iphone-1")
	if err != nil || user == nil || user.ID <= 0 || user.Name != login {
		t.Fatalf("CreateUser(%q) = %+v, %v", login, user, err)
	}
	return user.ID
}
