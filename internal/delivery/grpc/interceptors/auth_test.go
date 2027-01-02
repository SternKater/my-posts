package interceptors_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"my-post/internal/delivery/grpc/interceptors"
	"my-post/internal/domain"
	"my-post/pkg/auth"

	"github.com/alicebob/miniredis/v2"
	"github.com/golang-jwt/jwt/v5"
	"github.com/redis/go-redis/v9"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

const authInterceptorSecret = "interceptor-test-key"

type authInterceptorUsers struct {
	active func(context.Context, int64) (bool, error)
}

func (u authInterceptorUsers) IsUserActive(ctx context.Context, id int64) (bool, error) {
	return u.active(ctx, id)
}

func authInterceptorToken(t *testing.T, alg jwt.SigningMethod, key string, id int64, exp time.Time) string {
	t.Helper()
	claims := jwt.MapClaims{"user_id": id}
	if !exp.IsZero() {
		claims["exp"] = exp.Unix()
	}
	token, err := jwt.NewWithClaims(alg, claims).SignedString([]byte(key))
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func authInterceptorSetup(t *testing.T, users authInterceptorUsers) (*interceptors.UnaryTokenInterceptor, *miniredis.Miniredis) {
	t.Helper()
	m := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{
		Addr:         m.Addr(),
		MaxRetries:   -1,
		DialTimeout:  time.Second,
		ReadTimeout:  time.Second,
		WriteTimeout: time.Second,
	})
	t.Cleanup(func() {
		if err := rdb.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := rdb.Ping(t.Context()).Err(); err != nil {
		t.Fatal(err)
	}
	u, err := interceptors.NewUnaryTokenInterceptor(rdb, authInterceptorSecret, nil, users)
	if err != nil || u == nil {
		t.Fatalf("NewUnaryTokenInterceptor: interceptor=%v, err=%v", u, err)
	}
	return u, m
}

func TestNewUnaryTokenInterceptor_Secret(t *testing.T) {
	tests := []struct {
		name   string
		secret string
	}{
		{name: "пустой"},
		{name: "пробелы", secret: " \t\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u, err := interceptors.NewUnaryTokenInterceptor(nil, tt.secret, nil, nil)
			if !errors.Is(err, domain.ErrJWTSecretRequired) {
				t.Errorf("got %v, want %v", err, domain.ErrJWTSecretRequired)
			}
			if u != nil {
				t.Error("ожидался nil interceptor")
			}
		})
	}
}

func TestUnaryTokenInterceptor_PublicMethods(t *testing.T) {
	tests := []struct {
		name   string
		method string
	}{
		{name: "вход", method: auth.AuthService_SignIn_FullMethodName},
		{name: "регистрация", method: auth.AuthService_SignUp_FullMethodName},
		{name: "обновление", method: auth.AuthService_AuthRefresh_FullMethodName},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u, err := interceptors.NewUnaryTokenInterceptor(nil, authInterceptorSecret, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			ctx := t.Context()
			info := &grpc.UnaryServerInfo{FullMethod: tt.method}
			calls := 0
			got, err := u.UnaryServerInterceptor(ctx, "req", info, func(c context.Context, req any) (any, error) {
				calls++
				if c != ctx || req != "req" {
					t.Error("изменены контекст или запрос")
				}
				return "reply", nil
			})
			if err != nil || got != "reply" {
				t.Errorf("got (%v, %v), want (reply, nil)", got, err)
			}
			if calls != 1 {
				t.Errorf("handler calls = %d, want 1", calls)
			}
		})
	}
}

func authInterceptorReject(t *testing.T, u *interceptors.UnaryTokenInterceptor, ctx context.Context, want codes.Code) {
	t.Helper()
	info := &grpc.UnaryServerInfo{FullMethod: "/post.PostService/ListPosts"}
	got, err := u.UnaryServerInterceptor(ctx, "req", info, func(context.Context, any) (any, error) {
		t.Error("неожиданный вызов handler")
		return "reply", nil
	})
	if status.Code(err) != want {
		t.Errorf("got %v, want %v", err, want)
	} else if want == codes.Internal {
		if msg := status.Convert(err).Message(); msg != domain.ErrInternal.Error() {
			t.Errorf("got message %q, want %q", msg, domain.ErrInternal.Error())
		}
	}
	if got != nil {
		t.Errorf("got response %v, want nil", got)
	}
}

func TestUnaryTokenInterceptor_Validation(t *testing.T) {
	future := time.Now().Add(time.Hour)
	sign := func(id int64, exp time.Time) string {
		return authInterceptorToken(t, jwt.SigningMethodHS256, authInterceptorSecret, id, exp)
	}
	valid := sign(42, future)
	header := func(value string) metadata.MD { return metadata.Pairs("authorization", value) }
	tests := []struct {
		name string
		md   metadata.MD
	}{
		{name: "нет metadata"},
		{name: "нет заголовка", md: metadata.MD{}},
		{name: "пустой заголовок", md: header("")},
		{name: "пробелы", md: header("  \t")},
		{name: "дубликат", md: metadata.MD{"authorization": {"Bearer " + valid, "Bearer " + valid}}},
		{name: "другая схема", md: header("Basic " + valid)},
		{name: "нет токена", md: header("Bearer  ")},
		{name: "лишнее поле", md: header("Bearer " + valid + " extra")},
		{name: "повреждённый JWT", md: header("Bearer broken")},
		{name: "истёк", md: header("Bearer " + sign(42, time.Now().Add(-time.Hour)))},
		{name: "нет exp", md: header("Bearer " + sign(42, time.Time{}))},
		{name: "нулевой ID", md: header("Bearer " + sign(0, future))},
		{name: "отрицательный ID", md: header("Bearer " + sign(-1, future))},
		{
			name: "чужая подпись",
			md:   header("Bearer " + authInterceptorToken(t, jwt.SigningMethodHS256, "other", 42, future)),
		},
		{
			name: "другой алгоритм",
			md:   header("Bearer " + authInterceptorToken(t, jwt.SigningMethodHS512, authInterceptorSecret, 42, future)),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			if tt.md != nil {
				ctx = metadata.NewIncomingContext(ctx, tt.md)
			}
			u, m := authInterceptorSetup(t, authInterceptorUsers{active: func(context.Context, int64) (bool, error) {
				t.Error("проверка пользователя до авторизации")
				return true, nil
			}})
			m.SetError("ERR unexpected Redis access")
			authInterceptorReject(t, u, ctx, codes.Unauthenticated)
		})
	}
}

func TestUnaryTokenInterceptor_StopList(t *testing.T) {
	tests := []struct {
		name string
		want codes.Code
	}{
		{name: "токен отозван", want: codes.Unauthenticated},
		{name: "ошибка Redis", want: codes.Unavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			token := authInterceptorToken(t, jwt.SigningMethodHS256, authInterceptorSecret, 42, time.Now().Add(time.Hour))
			ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("authorization", "Bearer "+token))
			u, m := authInterceptorSetup(t, authInterceptorUsers{active: func(context.Context, int64) (bool, error) {
				t.Error("после отказа стоп-листа вызван репозиторий")
				return true, nil
			}})
			if tt.want == codes.Unavailable {
				m.SetError("ERR stop-list failure")
			} else if err := m.Set("stoplist:token:"+token, "1"); err != nil {
				t.Fatal(err)
			}
			authInterceptorReject(t, u, ctx, tt.want)
		})
	}
}

// Управляем моментом отмены и истечения срока после проверки Redis без таймеров.
type authInterceptorRequestContext struct{ context.Context }

func (c authInterceptorRequestContext) Err() error {
	return context.Cause(c.Context)
}

func TestUnaryTokenInterceptor_UserRejection(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		ctxErr error
		want   codes.Code
	}{
		{
			name: "неактивен",
			want: codes.Unauthenticated,
		},
		{
			name: "сбой репозитория",
			err:  errors.New("db failure"),
			want: codes.Internal,
		},
		{
			name:   "отмена",
			err:    domain.ErrInternal,
			ctxErr: context.Canceled,
			want:   codes.Canceled,
		},
		{
			name:   "таймаут",
			err:    domain.ErrInternal,
			ctxErr: context.DeadlineExceeded,
			want:   codes.DeadlineExceeded,
		},
		{
			name: "отмена в репозитории при активном запросе",
			err:  fmt.Errorf("users: %w", context.Canceled),
			want: codes.Internal,
		},
		{
			name: "таймаут репозитория при активном запросе",
			err:  fmt.Errorf("users: %w", context.DeadlineExceeded),
			want: codes.Internal,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			token := authInterceptorToken(t, jwt.SigningMethodHS256, authInterceptorSecret, 42, time.Now().Add(time.Hour))
			base, cancel := context.WithCancelCause(t.Context())
			defer cancel(nil)
			ctx := metadata.NewIncomingContext(authInterceptorRequestContext{base}, metadata.Pairs("authorization", "Bearer "+token))
			calls := 0
			u, _ := authInterceptorSetup(t, authInterceptorUsers{active: func(c context.Context, id int64) (bool, error) {
				calls++
				if c != ctx || id != 42 {
					t.Errorf("IsUserActive: исходный контекст=%t, id=%d, want true, 42", c == ctx, id)
				}
				if tt.ctxErr != nil {
					cancel(tt.ctxErr)
				}
				return false, tt.err
			}})
			authInterceptorReject(t, u, ctx, tt.want)
			if calls != 1 {
				t.Errorf("IsUserActive calls = %d, want 1", calls)
			}
		})
	}
}

func TestUnaryTokenInterceptor_HandlerContext(t *testing.T) {
	type traceKey struct{}
	tests := []struct {
		name string
		id   int64
		err  error
	}{
		{name: "минимальный ID", id: 1},
		{name: "ошибка обработчика", id: 87, err: errors.New("handler failure")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			exp := time.Now().Add(time.Hour)
			token := authInterceptorToken(t, jwt.SigningMethodHS256, authInterceptorSecret, tt.id, exp)
			other := authInterceptorToken(t, jwt.SigningMethodHS256, authInterceptorSecret, tt.id, exp.Add(time.Hour))
			base, cancel := context.WithCancel(context.WithValue(t.Context(), traceKey{}, "trace"))
			defer cancel()
			ctx := metadata.NewIncomingContext(base, metadata.Pairs("authorization", " bEaReR\t"+token+" "))
			userCalls, handlerCalls := 0, 0
			u, m := authInterceptorSetup(t, authInterceptorUsers{active: func(c context.Context, id int64) (bool, error) {
				userCalls++
				if c != ctx || id != tt.id {
					t.Errorf("IsUserActive: исходный контекст=%t, id=%d, want true, %d", c == ctx, id, tt.id)
				}
				return true, nil
			}})
			if err := m.Set("stoplist:token:"+other, "1"); err != nil {
				t.Fatal(err)
			}
			info := &grpc.UnaryServerInfo{FullMethod: "/post.PostService/ListPosts"}
			got, err := u.UnaryServerInterceptor(ctx, "req", info, func(c context.Context, req any) (any, error) {
				handlerCalls++
				if userCalls != 1 || req != "req" {
					t.Errorf("handler: userCalls=%d, req=%v, want 1, req", userCalls, req)
				}
				if id := c.Value(domain.UserIDKey); id != tt.id {
					t.Errorf("got user ID %v (%T), want int64(%d)", id, id, tt.id)
				}
				if c.Value(traceKey{}) != "trace" || c.Err() != nil {
					t.Error("потерян исходный контекст")
				}
				cancel()
				if !errors.Is(c.Err(), context.Canceled) {
					t.Error("отмена не дошла до handler")
				}
				return "reply", tt.err
			})
			if !errors.Is(err, tt.err) {
				t.Errorf("got error %v, want %v", err, tt.err)
			}
			if got != "reply" {
				t.Errorf("got %v, want reply", got)
			}
			if userCalls != 1 || handlerCalls != 1 {
				t.Errorf("users=%d, handler=%d, want 1 each", userCalls, handlerCalls)
			}
		})
	}
}
