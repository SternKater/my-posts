package service_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"my-post/internal/domain"
	"my-post/internal/service"

	"golang.org/x/crypto/bcrypt"
)

type authSvcRepo struct {
	create func(context.Context, string, string, string) (*domain.Auth, error)
	login  func(context.Context, string, string, string) (*domain.Auth, error)
	save   func(context.Context, domain.AuthRefreshToken) error
}

type authSvcTokens struct {
	jwt     func(int64) (string, error)
	refresh func() string
}

var (
	_ service.AuthRepositoryInterface = (*authSvcRepo)(nil)
	_ service.AuthTokenInterface      = (*authSvcTokens)(nil)
)

func (r *authSvcRepo) CreateUser(ctx context.Context, login, password, device string) (*domain.Auth, error) {
	if r.create == nil {
		panic("unexpected CreateUser")
	}
	return r.create(ctx, login, password, device)
}

func (r *authSvcRepo) LoginUser(ctx context.Context, login, password, device string) (*domain.Auth, error) {
	if r.login == nil {
		panic("unexpected LoginUser")
	}
	return r.login(ctx, login, password, device)
}

func (r *authSvcRepo) SaveRefreshToken(ctx context.Context, token domain.AuthRefreshToken) error {
	if r.save == nil {
		panic("unexpected SaveRefreshToken")
	}
	return r.save(ctx, token)
}

func (*authSvcRepo) LogoutUser(context.Context, int64, string) error {
	panic("unexpected LogoutUser")
}

func (*authSvcRepo) NewTokenUser(context.Context, string, string) (*domain.Auth, error) {
	panic("unexpected NewTokenUser")
}

func (*authSvcRepo) DeleteUser(context.Context, int64) error {
	panic("unexpected DeleteUser")
}

func (m *authSvcTokens) JWTByUserID(id int64) (string, error) {
	if m.jwt == nil {
		panic("unexpected JWTByUserID")
	}
	return m.jwt(id)
}

func (m *authSvcTokens) GenerateRefreshToken() string {
	if m.refresh == nil {
		panic("unexpected GenerateRefreshToken")
	}
	return m.refresh()
}

func authSvcCheckError(t *testing.T, got *domain.Auth, err, wantErr error) {
	t.Helper()
	if !errors.Is(err, wantErr) {
		t.Errorf("got error %v, want %v", err, wantErr)
	}
	if got != nil {
		t.Errorf("got user %+v, want nil", got)
	}
}

func TestAuthService_Validation(t *testing.T) {
	tests := []struct {
		name  string
		login string
	}{
		{
			name:  "пустой логин",
			login: "",
		},
		{
			name:  "пробельные символы",
			login: " \t\n",
		},
		{
			name:  "21 символ",
			login: strings.Repeat("a", 21),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := service.NewAuthService(&authSvcRepo{}, &authSvcTokens{}, time.Hour, bcrypt.MinCost)

			got, err := svc.CreateUser(t.Context(), tt.login, "secret", "phone")
			authSvcCheckError(t, got, err, domain.ErrInvalidLogin)

			got, err = svc.LoginUser(t.Context(), tt.login, "secret", "phone")
			authSvcCheckError(t, got, err, domain.ErrInvalidLogin)
		})
	}
}

func TestAuthService_CreateUserPasswordTooLong(t *testing.T) {
	svc := service.NewAuthService(&authSvcRepo{}, &authSvcTokens{}, time.Hour, bcrypt.MinCost)

	got, err := svc.CreateUser(t.Context(), "alice", strings.Repeat("p", 73), "phone")
	authSvcCheckError(t, got, err, domain.ErrInvalidPassword)
}

func TestAuthService_CreateUserHashError(t *testing.T) {
	svc := service.NewAuthService(&authSvcRepo{}, &authSvcTokens{}, time.Hour, bcrypt.MaxCost+1)

	got, err := svc.CreateUser(t.Context(), "alice", "secret", "phone")
	authSvcCheckError(t, got, err, domain.ErrInternal)
}

func TestAuthService_TokenPair(t *testing.T) {
	const ttl = 37 * time.Minute
	errJWT := errors.New("signing failed")
	errSave := errors.New("saving failed")
	tests := []struct {
		name     string
		repoErr  error
		jwtErr   error
		saveErr  error
		wantErr  error
		wantJWT  int
		wantPair int
	}{
		{
			name:     "пара токенов",
			wantJWT:  1,
			wantPair: 1,
		},
		{
			name:    "ошибка репозитория",
			repoErr: domain.ErrUserNotFound,
			wantErr: domain.ErrUserNotFound,
		},
		{
			name:    "репозиторий вернул отмену",
			repoErr: context.Canceled,
			wantErr: context.Canceled,
		},
		{
			name:    "ошибка выпуска JWT",
			jwtErr:  errJWT,
			wantErr: errJWT,
			wantJWT: 1,
		},
		{
			name:     "ошибка сохранения refresh",
			saveErr:  errSave,
			wantErr:  errSave,
			wantJWT:  1,
			wantPair: 1,
		},
	}
	for _, create := range []bool{true, false} {
		operation := "LoginUser"
		if create {
			operation = "CreateUser"
		}
		for _, tt := range tests {
			t.Run(operation+"/"+tt.name, func(t *testing.T) {
				ctx := t.Context()
				login := strings.Repeat("a", 20)
				password := strings.Repeat("p", 72)
				user := &domain.Auth{ID: 42, Name: login}
				var repoCalls, jwtCalls, refreshCalls, saveCalls int
				var saved domain.AuthRefreshToken
				repo := &authSvcRepo{}
				tokens := &authSvcTokens{}
				svc := service.NewAuthService(repo, tokens, ttl, bcrypt.MinCost)
				authenticate := func(c context.Context, name, pass, device string) (*domain.Auth, error) {
					repoCalls++
					if c != ctx {
						t.Error("repository received a different context")
					}
					if name != login || device != "phone" {
						t.Errorf("got login/device %q/%q, want %q/phone", name, device, login)
					}
					if create {
						if err := bcrypt.CompareHashAndPassword([]byte(pass), []byte(password)); err != nil {
							t.Fatalf("invalid password hash: %v", err)
						}
						cost, err := bcrypt.Cost([]byte(pass))
						if err != nil {
							t.Fatal(err)
						}
						if cost != bcrypt.MinCost {
							t.Errorf("got cost %d, want %d", cost, bcrypt.MinCost)
						}
					} else if pass != password {
						t.Error("LoginUser changed the password")
					}
					if tt.repoErr != nil {
						return nil, tt.repoErr
					}
					return user, nil
				}
				call := svc.LoginUser
				if create {
					repo.create = authenticate
					call = svc.CreateUser
				} else {
					repo.login = authenticate
				}
				tokens.jwt = func(id int64) (string, error) {
					jwtCalls++
					if id != 42 {
						t.Errorf("got JWT ID %d, want 42", id)
					}
					return "access-42", tt.jwtErr
				}
				tokens.refresh = func() string {
					refreshCalls++
					return "refresh-42"
				}
				repo.save = func(c context.Context, token domain.AuthRefreshToken) error {
					saveCalls++
					if c != ctx {
						t.Error("SaveRefreshToken received a different context")
					}
					saved = token
					return tt.saveErr
				}

				before := time.Now()
				got, err := call(ctx, login, password, "phone")
				after := time.Now()

				if tt.wantErr != nil {
					authSvcCheckError(t, got, err, tt.wantErr)
					if user.AccessToken != "" || user.RefreshToken != "" {
						t.Error("tokens assigned despite failure")
					}
				} else {
					if err != nil {
						t.Fatal(err)
					}
					if got == nil {
						t.Fatal("got nil user")
					}
					want := domain.Auth{
						ID:           42,
						Name:         login,
						AccessToken:  "access-42",
						RefreshToken: "refresh-42",
					}
					if *got != want {
						t.Errorf("got %+v, want %+v", *got, want)
					}
				}
				if repoCalls != 1 {
					t.Errorf("got %d authentication calls, want 1", repoCalls)
				}
				if jwtCalls != tt.wantJWT {
					t.Errorf("got %d JWT calls, want %d", jwtCalls, tt.wantJWT)
				}
				if refreshCalls != tt.wantPair {
					t.Errorf("got %d refresh calls, want %d", refreshCalls, tt.wantPair)
				}
				if saveCalls != tt.wantPair {
					t.Errorf("got %d save calls, want %d", saveCalls, tt.wantPair)
				}
				if tt.wantPair == 1 {
					if saved.UserID != 42 || saved.UserIdentifyString != "phone" {
						t.Errorf("got saved ID/device %d/%q, want 42/phone", saved.UserID, saved.UserIdentifyString)
					}
					if saved.TokenValue != "refresh-42" || saved.UsedAt != nil {
						t.Errorf("got %+v, want unused refresh-42", saved)
					}
					if saved.ExpiresAt.Before(before.Add(ttl)) || saved.ExpiresAt.After(after.Add(ttl)) {
						t.Errorf("got expiry %v, want within [%v, %v]", saved.ExpiresAt, before.Add(ttl), after.Add(ttl))
					}
				}
			})
		}
	}
}
