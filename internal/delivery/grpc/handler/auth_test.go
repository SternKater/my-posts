package handler_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"my-post/internal/delivery/grpc/handler"
	"my-post/internal/domain"
	"my-post/pkg/auth"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type authHandlerCredentialsFunc func(context.Context, string, string, string) (*domain.Auth, error)

type authHandlerService struct {
	create authHandlerCredentialsFunc
	login  authHandlerCredentialsFunc
	remove func(context.Context, int64) error
}

var _ handler.AuthServiceInterface = (*authHandlerService)(nil)

func (s *authHandlerService) CreateUser(ctx context.Context, login, password, device string) (*domain.Auth, error) {
	if s.create == nil {
		panic("unexpected CreateUser")
	}
	return s.create(ctx, login, password, device)
}

func (s *authHandlerService) LoginUser(ctx context.Context, login, password, device string) (*domain.Auth, error) {
	if s.login == nil {
		panic("unexpected LoginUser")
	}
	return s.login(ctx, login, password, device)
}

func (s *authHandlerService) DeleteUser(ctx context.Context, id int64) error {
	if s.remove == nil {
		panic("unexpected DeleteUser")
	}
	return s.remove(ctx, id)
}

func (*authHandlerService) LogoutUser(context.Context, int64, string) error {
	panic("unexpected LogoutUser")
}

func (*authHandlerService) NewTokenUser(context.Context, string, string) (*domain.Auth, error) {
	panic("unexpected NewTokenUser")
}

func authHandlerCredentials(t *testing.T, wantCtx context.Context, serviceErr error) authHandlerCredentialsFunc {
	t.Helper()
	calls := 0
	t.Cleanup(func() {
		if calls != 1 {
			t.Errorf("got %d service calls, want 1", calls)
		}
	})
	return func(ctx context.Context, login, password, device string) (*domain.Auth, error) {
		calls++
		if ctx != wantCtx {
			t.Error("service received a different context")
		}
		if login != "alice" || password != "secret" || device != "mobile" {
			t.Errorf("got credentials (%q, %q, %q), want (alice, secret, mobile)", login, password, device)
		}
		if serviceErr != nil {
			return nil, serviceErr
		}
		return &domain.Auth{
			AccessToken:  "access",
			RefreshToken: "refresh",
		}, nil
	}
}

func authHandlerStatus(t *testing.T, err error, want codes.Code, message string) {
	t.Helper()
	if got := status.Code(err); got != want {
		t.Fatalf("got %v, want code %v", err, want)
	}
	if got := status.Convert(err).Message(); got != message {
		t.Errorf("got message %q, want %q", got, message)
	}
}

func authHandlerSignUpRequest() *auth.SignUpRequest {
	return &auth.SignUpRequest{
		UserName:           "alice",
		UserPassword:       "secret",
		UserIdentifyString: "mobile",
	}
}

func authHandlerSignInRequest() *auth.SignInRequest {
	return &auth.SignInRequest{
		UserName:           "alice",
		UserPassword:       "secret",
		UserIdentifyString: "mobile",
	}
}

func TestAuthHandlerSignUp_Tokens(t *testing.T) {
	ctx := t.Context()
	h := handler.NewAuthHandler(&authHandlerService{create: authHandlerCredentials(t, ctx, nil)})

	got, err := h.SignUp(ctx, authHandlerSignUpRequest())
	if err != nil {
		t.Fatal(err)
	}
	if got == nil {
		t.Fatal("nil SignUp response")
	}
	if got.AccessToken != "access" || got.RefreshToken != "refresh" {
		t.Errorf("got tokens (%q, %q), want (access, refresh)", got.AccessToken, got.RefreshToken)
	}
}

func TestAuthHandlerSignIn_Tokens(t *testing.T) {
	ctx := t.Context()
	h := handler.NewAuthHandler(&authHandlerService{login: authHandlerCredentials(t, ctx, nil)})

	got, err := h.SignIn(ctx, authHandlerSignInRequest())
	if err != nil {
		t.Fatal(err)
	}
	if got == nil {
		t.Fatal("nil SignIn response")
	}
	if got.AccessToken != "access" || got.RefreshToken != "refresh" {
		t.Errorf("got tokens (%q, %q), want (access, refresh)", got.AccessToken, got.RefreshToken)
	}
}

func TestAuthHandlerSignUp_Errors(t *testing.T) {
	tests := []struct {
		name       string
		serviceErr error
		wantErr    error
	}{
		{
			name:       "неверные данные",
			serviceErr: domain.ErrInvalidCredentials,
		},
		{
			name:       "обёрнутая ошибка данных",
			serviceErr: fmt.Errorf("create: %w", domain.ErrInvalidCredentials),
		},
		{
			name:       "логин занят",
			serviceErr: fmt.Errorf("create: %w", domain.ErrUserAlreadyExists),
			wantErr:    domain.ErrUserAlreadyExists,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			h := handler.NewAuthHandler(&authHandlerService{create: authHandlerCredentials(t, ctx, tt.serviceErr)})

			got, err := h.SignUp(ctx, authHandlerSignUpRequest())
			if got != nil {
				t.Errorf("got response %v, want nil", got)
			}
			if tt.wantErr == nil {
				authHandlerStatus(t, err, codes.Unauthenticated, domain.ErrInvalidCredentials.Error())
			} else if !errors.Is(err, tt.wantErr) {
				t.Errorf("got %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestAuthHandlerSignIn_Errors(t *testing.T) {
	tests := []struct {
		name       string
		serviceErr error
		wantErr    error
	}{
		{
			name:       "неверные данные",
			serviceErr: domain.ErrInvalidCredentials,
		},
		{
			name:       "обёрнутая ошибка данных",
			serviceErr: fmt.Errorf("login: %w", domain.ErrInvalidCredentials),
		},
		{
			name:       "сбой сервиса",
			serviceErr: fmt.Errorf("login: %w", domain.ErrInternal),
			wantErr:    domain.ErrInternal,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			h := handler.NewAuthHandler(&authHandlerService{login: authHandlerCredentials(t, ctx, tt.serviceErr)})

			got, err := h.SignIn(ctx, authHandlerSignInRequest())
			if got != nil {
				t.Errorf("got response %v, want nil", got)
			}
			if tt.wantErr == nil {
				authHandlerStatus(t, err, codes.Unauthenticated, "invalid login or password")
			} else if !errors.Is(err, tt.wantErr) {
				t.Errorf("got %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestAuthHandlerDeleteUser_InvalidContext(t *testing.T) {
	tests := []struct {
		name string
		id   any
	}{
		{name: "нет ID"},
		{name: "неверный тип", id: int(42)},
		{name: "ноль", id: int64(0)},
		{name: "отрицательный ID", id: int64(-1)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			if tt.id != nil {
				ctx = context.WithValue(ctx, domain.UserIDKey, tt.id)
			}
			h := handler.NewAuthHandler(&authHandlerService{})

			got, err := h.DeleteUser(ctx, &auth.DeleteUserRequest{})
			if got != nil {
				t.Errorf("got response %v, want nil", got)
			}
			authHandlerStatus(t, err, codes.Unauthenticated, "Missing or invalid user ID")
		})
	}
}

func TestAuthHandlerDeleteUser_ContextID(t *testing.T) {
	ctx := context.WithValue(t.Context(), domain.UserIDKey, int64(1))
	calls := 0
	h := handler.NewAuthHandler(&authHandlerService{
		remove: func(gotCtx context.Context, id int64) error {
			calls++
			if gotCtx != ctx {
				t.Error("DeleteUser received a different context")
			}
			if id != 1 {
				t.Errorf("got ID %d, want 1", id)
			}
			return nil
		},
	})

	got, err := h.DeleteUser(ctx, &auth.DeleteUserRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if got == nil {
		t.Error("nil DeleteUser response")
	}
	if calls != 1 {
		t.Errorf("got %d DeleteUser calls, want 1", calls)
	}
}

func TestAuthHandlerDeleteUser_Errors(t *testing.T) {
	tests := []struct {
		name       string
		serviceErr error
		wantCode   codes.Code
		wantMsg    string
	}{
		{
			name:       "неверный токен",
			serviceErr: fmt.Errorf("delete: %w", domain.ErrInvalidAccessToken),
			wantCode:   codes.Unauthenticated,
			wantMsg:    domain.ErrInvalidAccessToken.Error(),
		},
		{
			name:       "отмена контекста",
			serviceErr: context.Canceled,
			wantCode:   codes.Canceled,
			wantMsg:    context.Canceled.Error(),
		},
		{
			name:       "истёк срок",
			serviceErr: fmt.Errorf("delete: %w", context.DeadlineExceeded),
			wantCode:   codes.DeadlineExceeded,
			wantMsg:    "delete: context deadline exceeded",
		},
		{
			name:       "скрывает детали сбоя",
			serviceErr: errors.New("private database details"),
			wantCode:   codes.Internal,
			wantMsg:    domain.ErrInternal.Error(),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.WithValue(t.Context(), domain.UserIDKey, int64(42)))
			defer cancel()
			if tt.serviceErr == context.Canceled {
				cancel()
			}
			calls := 0
			h := handler.NewAuthHandler(&authHandlerService{
				remove: func(gotCtx context.Context, id int64) error {
					calls++
					if gotCtx != ctx {
						t.Error("DeleteUser received a different context")
					}
					if id != 42 {
						t.Errorf("got ID %d, want 42", id)
					}
					if tt.serviceErr == context.Canceled {
						return gotCtx.Err()
					}
					return tt.serviceErr
				},
			})

			got, err := h.DeleteUser(ctx, &auth.DeleteUserRequest{})
			if got != nil {
				t.Errorf("got response %v, want nil", got)
			}
			authHandlerStatus(t, err, tt.wantCode, tt.wantMsg)
			if calls != 1 {
				t.Errorf("got %d DeleteUser calls, want 1", calls)
			}
		})
	}
}

func TestAuthHandlerSignOut_Unimplemented(t *testing.T) {
	h := handler.NewAuthHandler(&authHandlerService{})
	got, err := h.SignOut(t.Context(), &auth.SignOutRequest{})
	if got != nil {
		t.Errorf("got response %v, want nil", got)
	}
	authHandlerStatus(t, err, codes.Unimplemented, "Mock sign out is not implemented")
}

func TestAuthHandlerAuthRefresh_Unimplemented(t *testing.T) {
	h := handler.NewAuthHandler(&authHandlerService{})
	got, err := h.AuthRefresh(t.Context(), &auth.AuthRefreshRequest{})
	if got != nil {
		t.Errorf("got response %v, want nil", got)
	}
	authHandlerStatus(t, err, codes.Unimplemented, "Mock refresh is not implemented")
}
