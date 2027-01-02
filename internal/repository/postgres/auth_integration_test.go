//go:build integration

package postgres_test

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"my-post/internal/domain"
	"my-post/internal/repository/postgres"
)

func TestCreateUser_CaseInsensitiveUnique(t *testing.T) {
	pool := postgresTestPool(t, 1)
	ctx := t.Context()
	repo := postgres.NewAuthRepository(pool)

	_, err := repo.CreateUser(ctx, "Dmitry", "hash123", "iphone-1")
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	_, err = repo.CreateUser(ctx, "dMitRY", "hash456", "iphone-2")
	if !errors.Is(err, domain.ErrUserAlreadyExists) {
		t.Fatalf("expected ErrUserAlreadyExists, got %v", err)
	}
}

func TestLoginUser_Credentials(t *testing.T) {
	pool := postgresTestPool(t, 1)
	repo := postgres.NewAuthRepository(pool)
	id := postgresTestUser(t, pool, "Dmitry")

	tests := []struct {
		name, login, password string
		wantErr               error
	}{
		{name: "другой регистр", login: "dMiTry", password: "secret"},
		{name: "неверный пароль", login: "Dmitry", password: "wrong", wantErr: domain.ErrInvalidCredentials},
		{name: "нет пользователя", login: "Unknown", password: "secret", wantErr: domain.ErrInvalidCredentials},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := repo.LoginUser(t.Context(), tt.login, tt.password, "iphone-1")
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("LoginUser error = %v, want %v", err, tt.wantErr)
			}
			if tt.wantErr != nil {
				if got != nil {
					t.Errorf("user = %+v, want nil", got)
				}
				return
			}
			if got == nil || got.ID != id || got.Name != "Dmitry" {
				t.Errorf("user = %+v, want Dmitry with id %d", got, id)
			}
		})
	}
}

func authTestToken(t *testing.T, repo *postgres.AuthRepository, userID int64, device, value string) int64 {
	t.Helper()
	id, err := repo.CreateRefreshToken(t.Context(), domain.AuthRefreshToken{
		UserID:             userID,
		UserIdentifyString: device,
		TokenValue:         value,
		ExpiresAt:          time.Now().Add(time.Hour),
	})
	if err != nil || id <= 0 {
		t.Fatalf("CreateRefreshToken = %d, %v", id, err)
	}
	return id
}

func authCheckSession(t *testing.T, repo *postgres.AuthRepository, userID, tokenID int64, want bool) {
	t.Helper()
	got, err := repo.IsSessionActive(t.Context(), userID, tokenID)
	if err != nil || got != want {
		t.Errorf("IsSessionActive(%d, %d) = %v, %v, want %v", userID, tokenID, got, err, want)
	}
}

func TestLogoutUser_DeviceSessions(t *testing.T) {
	pool := postgresTestPool(t, 1)
	repo := postgres.NewAuthRepository(pool)
	ctx := t.Context()
	user := postgresTestUser(t, pool, "Dmitry")
	old := authTestToken(t, repo, user, "iphone-1", "old")
	other := authTestToken(t, repo, user, "ipad-1", "tablet")
	current := authTestToken(t, repo, user, "iphone-1", "new")

	authCheckSession(t, repo, user, old, false)
	if err := repo.LogoutUser(ctx, user, old, "iphone-1"); !errors.Is(err, domain.ErrInvalidAccessToken) {
		t.Fatalf("stale logout = %v, want ErrInvalidAccessToken", err)
	}
	if err := repo.LogoutUser(ctx, user, current, "ipad-1"); !errors.Is(err, domain.ErrInvalidAccessToken) {
		t.Fatalf("wrong device = %v, want ErrInvalidAccessToken", err)
	}
	authCheckSession(t, repo, user, current, true)
	authCheckSession(t, repo, user, other, true)

	if err := repo.LogoutUser(ctx, user, current, "iphone-1"); err != nil {
		t.Fatalf("LogoutUser: %v", err)
	}
	if _, _, err := repo.GetRefreshToken(ctx, "new"); !errors.Is(err, domain.ErrInvalidRefreshToken) {
		t.Errorf("GetRefreshToken after logout = %v, want ErrInvalidRefreshToken", err)
	}
	authCheckSession(t, repo, user, current, false)
	authCheckSession(t, repo, user, other, true)
}

func TestDeleteUser_RevokesSessions(t *testing.T) {
	pool := postgresTestPool(t, 1)
	repo := postgres.NewAuthRepository(pool)
	ctx := t.Context()
	user := postgresTestUser(t, pool, "Dmitry")
	authTestToken(t, repo, user, "iphone-1", "phone")
	authTestToken(t, repo, user, "ipad-1", "tablet")
	if err := repo.DeleteUser(ctx, user); err != nil {
		t.Fatal(err)
	}
	if active, err := repo.IsUserActive(ctx, user); err != nil || active {
		t.Errorf("IsUserActive = %v, %v, want false, nil", active, err)
	}
	if _, err := repo.LoginUser(ctx, "Dmitry", "secret", "iphone-1"); !errors.Is(err, domain.ErrInvalidCredentials) {
		t.Errorf("LoginUser = %v, want ErrInvalidCredentials", err)
	}
	var remaining int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM refresh_tokens WHERE user_id = $1", user).Scan(&remaining); err != nil || remaining != 0 {
		t.Errorf("remaining tokens = %d, %v, want 0, nil", remaining, err)
	}
}

func TestRotateRefreshToken_Concurrent(t *testing.T) {
	const requests = 4
	pool := postgresTestPool(t, requests)
	repo := postgres.NewAuthRepository(pool)
	ctx := t.Context()
	user := postgresTestUser(t, pool, "Dmitry")
	authTestToken(t, repo, user, "iphone-1", "old")
	old, _, err := repo.GetRefreshToken(ctx, "old")
	if err != nil || old == nil || old.UsedAt != nil {
		t.Fatalf("GetRefreshToken = %+v, %v, want unused token", old, err)
	}

	type result struct {
		id    int64
		value string
		err   error
	}
	start := make(chan struct{})
	results := make(chan result, requests)
	for i := range requests {
		go func() {
			<-start
			value := fmt.Sprintf("new-%d", i)
			id, err := repo.RotateRefreshToken(ctx, old, value, old.ExpiresAt)
			results <- result{id: id, value: value, err: err}
		}()
	}
	close(start)
	var winner result
	wins := 0
	for range requests {
		got := <-results
		if got.err != nil {
			t.Errorf("RotateRefreshToken: %v", got.err)
		}
		if got.id > 0 {
			wins++
			winner = got
		}
	}
	if wins != 1 {
		t.Fatalf("successful rotations = %d, want 1", wins)
	}
	var total, active int
	const query = "SELECT count(*), count(*) FILTER (WHERE used_at IS NULL) FROM refresh_tokens WHERE user_id = $1"
	if err := pool.QueryRow(ctx, query, user).Scan(&total, &active); err != nil || total != 2 || active != 1 {
		t.Fatalf("total = %d, active = %d, error = %v, want 2, 1, nil", total, active, err)
	}
	used, _, err := repo.GetRefreshToken(ctx, "old")
	if err != nil || used == nil || used.UsedAt == nil {
		t.Fatalf("old token = %+v, %v, want used token", used, err)
	}
	id, value, err := repo.GetActiveRefreshToken(ctx, used)
	if err != nil || id != winner.id || value != winner.value {
		t.Fatalf("GetActiveRefreshToken = %d, %q, %v, want %d, %q", id, value, err, winner.id, winner.value)
	}
	if id, err := repo.RotateRefreshToken(ctx, old, "retry", old.ExpiresAt); err != nil || id != 0 {
		t.Fatalf("retry = %d, %v, want 0, nil", id, err)
	}
	again, _, err := repo.GetRefreshToken(ctx, "old")
	if err != nil || again == nil || again.UsedAt == nil || !again.UsedAt.Equal(*used.UsedAt) {
		t.Errorf("retry changed used_at: %+v, %v", again, err)
	}
}

func TestDeleteUserRefreshTokens_OnlyTokenOwner(t *testing.T) {
	pool := postgresTestPool(t, 1)
	repo := postgres.NewAuthRepository(pool)
	ctx := t.Context()
	user := postgresTestUser(t, pool, "Dmitry")
	other := postgresTestUser(t, pool, "Anna")
	oldID := authTestToken(t, repo, user, "iphone-1", "old")
	ipadID := authTestToken(t, repo, user, "ipad-1", "tablet")
	otherID := authTestToken(t, repo, other, "iphone-1", "other")
	old, _, err := repo.GetRefreshToken(ctx, "old")
	if err != nil || old == nil {
		t.Fatalf("GetRefreshToken = %+v, %v", old, err)
	}
	if err := repo.DeleteUserRefreshTokens(ctx, old); !errors.Is(err, domain.ErrInvalidRefreshToken) {
		t.Fatalf("revoke by unused token = %v, want ErrInvalidRefreshToken", err)
	}
	newID, err := repo.RotateRefreshToken(ctx, old, "new", old.ExpiresAt)
	if err != nil || newID <= 0 {
		t.Fatalf("RotateRefreshToken = %d, %v", newID, err)
	}
	if err := repo.DeleteUserRefreshTokens(ctx, old); err != nil {
		t.Fatalf("DeleteUserRefreshTokens: %v", err)
	}
	for _, id := range []int64{oldID, newID, ipadID} {
		authCheckSession(t, repo, user, id, false)
	}
	authCheckSession(t, repo, other, otherID, true)
}

func TestRotateRefreshToken_Rollback(t *testing.T) {
	pool := postgresTestPool(t, 1)
	repo := postgres.NewAuthRepository(pool)
	ctx := t.Context()
	user := postgresTestUser(t, pool, "Dmitry")
	authTestToken(t, repo, user, "iphone-1", "old")
	tablet := authTestToken(t, repo, user, "ipad-1", "taken")
	old, _, err := repo.GetRefreshToken(ctx, "old")
	if err != nil || old == nil {
		t.Fatalf("GetRefreshToken = %+v, %v", old, err)
	}

	// A unique constraint failure must roll back the update of used_at.
	id, err := repo.RotateRefreshToken(ctx, old, "taken", old.ExpiresAt)
	if id != 0 || !errors.Is(err, domain.ErrInternal) {
		t.Fatalf("duplicate token = %d, %v, want 0, ErrInternal", id, err)
	}
	got, _, err := repo.GetRefreshToken(ctx, "old")
	if err != nil || got == nil || got.UsedAt != nil {
		t.Fatalf("old token after rollback = %+v, %v, want unused token", got, err)
	}
	if id, err := repo.RotateRefreshToken(ctx, old, "new", old.ExpiresAt); err != nil || id <= 0 {
		t.Fatalf("retry after rollback = %d, %v", id, err)
	}
	authCheckSession(t, repo, user, tablet, true)
}

func TestRotateRefreshToken_Expired(t *testing.T) {
	pool := postgresTestPool(t, 1)
	repo := postgres.NewAuthRepository(pool)
	ctx := t.Context()
	user := postgresTestUser(t, pool, "Dmitry")
	expired := domain.AuthRefreshToken{
		UserID:             user,
		UserIdentifyString: "iphone-1",
		TokenValue:         "expired",
		ExpiresAt:          time.Now().Add(-time.Hour),
	}
	if err := repo.SaveRefreshToken(ctx, expired); err != nil {
		t.Fatalf("SaveRefreshToken: %v", err)
	}
	other := authTestToken(t, repo, user, "ipad-1", "tablet")
	token, now, err := repo.GetRefreshToken(ctx, expired.TokenValue)
	if err != nil || token == nil || !token.ExpiresAt.Before(now) {
		t.Fatalf("GetRefreshToken = %+v, %v, want expired token", token, err)
	}
	if id, err := repo.RotateRefreshToken(ctx, token, "new", now.Add(time.Hour)); err != nil || id != 0 {
		t.Fatalf("rotate expired token = %d, %v, want 0, nil", id, err)
	}
	if err := repo.DeleteRefreshToken(ctx, token); err != nil {
		t.Fatalf("DeleteRefreshToken: %v", err)
	}
	for _, value := range []string{"expired", "new"} {
		if got, _, err := repo.GetRefreshToken(ctx, value); got != nil || !errors.Is(err, domain.ErrInvalidRefreshToken) {
			t.Errorf("GetRefreshToken(%q) = %+v, %v, want nil, ErrInvalidRefreshToken", value, got, err)
		}
	}
	authCheckSession(t, repo, user, other, true)
}
