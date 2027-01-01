package interceptors_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"my-post/internal/delivery/grpc/interceptors"
	"my-post/pkg/auth"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	bruteForceScript = "../../../../scripts/lua/rate_limiter.lua"
	bruteForceKey    = "brute:login:v2:alice"
)

func bruteForceRedis(t *testing.T) (*miniredis.Miniredis, *redis.Client) {
	t.Helper()
	m := miniredis.RunT(t)
	m.SetTime(time.Unix(1700000000, 0))
	r := redis.NewClient(&redis.Options{
		Addr:         m.Addr(),
		MaxRetries:   -1,
		DialTimeout:  time.Second,
		ReadTimeout:  time.Second,
		WriteTimeout: time.Second,
	})
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	if err := r.Ping(t.Context()).Err(); err != nil {
		t.Fatal(err)
	}
	return m, r
}

func bruteForceFixture(t *testing.T, limit int) (*interceptors.UnaryBruteForceLimiterInterceptor, *miniredis.Miniredis, *redis.Client) {
	t.Helper()
	m, r := bruteForceRedis(t)
	u, err := interceptors.NewUnaryBruteForceLimiterInterceptor(r, limit, 10, bruteForceScript, time.Second, time.Second)
	if err != nil || u == nil {
		t.Fatalf("new limiter: %v, %v", u, err)
	}
	return u, m, r
}

func bruteForceAllow(t *testing.T, u *interceptors.UnaryBruteForceLimiterInterceptor, login string, want bool) {
	t.Helper()
	got, err := u.Allow(t.Context(), login)
	if err != nil || got != want {
		t.Fatalf("Allow(%q) = %v, %v; want %v, nil", login, got, err, want)
	}
}

func bruteForceMembers(t *testing.T, r *redis.Client, want int) []string {
	t.Helper()
	ids, err := r.ZRange(t.Context(), bruteForceKey, 0, -1).Result()
	if err != nil || len(ids) != want {
		t.Fatalf("attempts = %v, %v; want %d", ids, err, want)
	}
	return ids
}

func TestNewUnaryBruteForceLimiterInterceptor_Validation(t *testing.T) {
	tests := []struct {
		name      string
		limit     int
		window    int
		nilClient bool
	}{
		{name: "нет клиента", limit: 1, window: 10, nilClient: true},
		{name: "нулевой лимит", limit: 0, window: 10},
		{name: "отрицательный лимит", limit: -1, window: 10},
		{name: "нулевое окно", limit: 1, window: 0},
		{name: "отрицательное окно", limit: 1, window: -1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, r := bruteForceRedis(t)
			if tt.nilClient {
				r = nil
			}
			u, err := interceptors.NewUnaryBruteForceLimiterInterceptor(r, tt.limit, tt.window, bruteForceScript, time.Second, time.Second)
			if err == nil || u != nil {
				t.Fatalf("got %v, %v; want nil, error", u, err)
			}
		})
	}
}

func TestNewUnaryBruteForceLimiterInterceptor_ScriptErrors(t *testing.T) {
	m, r := bruteForceRedis(t)
	missing := filepath.Join(t.TempDir(), "missing.lua")
	u, err := interceptors.NewUnaryBruteForceLimiterInterceptor(r, 1, 10, missing, time.Second, time.Second)
	if !errors.Is(err, os.ErrNotExist) || u != nil {
		t.Fatalf("missing script: %v, %v", u, err)
	}

	m.SetError("ERR script load failed")
	u, err = interceptors.NewUnaryBruteForceLimiterInterceptor(r, 1, 10, bruteForceScript, time.Second, time.Second)
	if err == nil || err.Error() != "ERR script load failed" || u != nil {
		t.Fatalf("SCRIPT LOAD: %v, %v", u, err)
	}
}

func TestUnaryBruteForceLimiterInterceptor_AllowSlidingWindow(t *testing.T) {
	u, m, r := bruteForceFixture(t, 2)
	now := time.Unix(1700000000, 0)
	advance := func(d time.Duration) {
		now = now.Add(d)
		m.SetTime(now)
		m.FastForward(d)
	}
	bruteForceAllow(t, u, " ALIce\t", true)
	advance(5 * time.Second)
	bruteForceAllow(t, u, "alice", true)
	ids := bruteForceMembers(t, r, 2)
	if got := m.TTL(bruteForceKey); got != 10*time.Second {
		t.Fatalf("renewed TTL = %v, want 10s", got)
	}

	advance(4 * time.Second)
	bruteForceAllow(t, u, "Alice", false)
	bruteForceAllow(t, u, "bob", true)
	if got := m.TTL(bruteForceKey); got != 6*time.Second {
		t.Fatalf("TTL after denial = %v, want 6s", got)
	}

	advance(time.Second)
	bruteForceMembers(t, r, 2)
	bruteForceAllow(t, u, "alice", true)
	got := bruteForceMembers(t, r, 2)
	if got[0] != ids[1] || got[1] == ids[0] {
		t.Fatalf("cutoff: before %v, after %v; only first attempt should expire", ids, got)
	}
	bruteForceAllow(t, u, "alice", false)
}

func TestUnaryBruteForceLimiterInterceptor_AllowTTL(t *testing.T) {
	u, m, _ := bruteForceFixture(t, 1)
	bruteForceAllow(t, u, "alice", true)
	bruteForceAllow(t, u, "alice", false)
	m.FastForward(9 * time.Second)
	if got := m.TTL(bruteForceKey); got != time.Second {
		t.Fatalf("TTL = %v, want 1s", got)
	}
	m.FastForward(time.Second)
	if m.Exists(bruteForceKey) {
		t.Fatal("key still exists after 10s")
	}
	bruteForceAllow(t, u, "alice", true)
}

func TestUnaryBruteForceLimiterInterceptor_AllowConcurrent(t *testing.T) {
	u, _, r := bruteForceFixture(t, 3)
	type result struct {
		allowed bool
		err     error
	}
	start := make(chan struct{})
	results := make(chan result, 12)
	ctx := t.Context()
	for range cap(results) {
		go func() {
			<-start
			ok, err := u.Allow(ctx, "alice")
			results <- result{allowed: ok, err: err}
		}()
	}
	close(start)
	accepted := 0
	for range cap(results) {
		res := <-results
		if res.err != nil {
			t.Errorf("Allow: %v", res.err)
		}
		if res.allowed {
			accepted++
		}
	}
	if accepted != 3 {
		t.Errorf("accepted %d, want 3", accepted)
	}
	bruteForceMembers(t, r, 3)
}

func TestUnaryBruteForceLimiterInterceptor_SharedLimit(t *testing.T) {
	tests := []struct {
		name string
		code codes.Code
	}{
		{name: "неверные данные", code: codes.Unauthenticated},
		{name: "нет доступа", code: codes.PermissionDenied},
		{name: "неверный аргумент", code: codes.InvalidArgument},
		{name: "логин занят", code: codes.AlreadyExists},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u, _, r := bruteForceFixture(t, 1)
			ctx := t.Context()
			req := &auth.SignUpRequest{UserName: " ALIce "}
			info := &grpc.UnaryServerInfo{FullMethod: auth.AuthService_SignUp_FullMethodName}
			failure := status.Error(tt.code, "rejected")
			calls := 0
			resp, err := u.UnaryServerInterceptor(ctx, req, info, func(c context.Context, v any) (any, error) {
				calls++
				if c != ctx || v != req {
					t.Fatal("handler arguments changed")
				}
				return nil, failure
			})
			if !errors.Is(err, failure) || resp != nil || calls != 1 {
				t.Fatalf("SignUp: %v, %v, calls=%d", resp, err, calls)
			}
			id := bruteForceMembers(t, r, 1)[0]

			info.FullMethod = auth.AuthService_SignIn_FullMethodName
			resp, err = u.UnaryServerInterceptor(ctx, &auth.SignInRequest{UserName: " Alice "}, info, func(context.Context, any) (any, error) {
				t.Fatal("blocked request reached handler")
				return nil, nil
			})
			if status.Code(err) != codes.ResourceExhausted || resp != nil {
				t.Fatalf("SignIn: %v, %v; want ResourceExhausted", resp, err)
			}
			if bruteForceMembers(t, r, 1)[0] != id {
				t.Fatal("blocked attempt replaced failure")
			}
		})
	}
}

func TestUnaryBruteForceLimiterInterceptor_Bypass(t *testing.T) {
	tests := []struct {
		name   string
		method string
		req    any
	}{
		{name: "другой метод", method: "/other", req: &auth.SignInRequest{UserName: "alice"}},
		{name: "пробелы", method: auth.AuthService_SignIn_FullMethodName, req: &auth.SignInRequest{UserName: " \t"}},
		{name: "пустой логин", method: auth.AuthService_SignUp_FullMethodName, req: &auth.SignUpRequest{}},
		{name: "другой тип", method: auth.AuthService_SignUp_FullMethodName, req: &auth.SignInRequest{UserName: "alice"}},
		{name: "нет запроса", method: auth.AuthService_SignIn_FullMethodName, req: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u, m, _ := bruteForceFixture(t, 1)
			m.SetError("ERR unexpected reserve")
			ctx := t.Context()
			calls := 0
			info := &grpc.UnaryServerInfo{FullMethod: tt.method}
			resp, err := u.UnaryServerInterceptor(ctx, tt.req, info, func(c context.Context, v any) (any, error) {
				calls++
				if c != ctx || v != tt.req {
					t.Fatal("handler arguments changed")
				}
				return "ok", nil
			})
			if err != nil || resp != "ok" || calls != 1 {
				t.Fatalf("bypass: %v, %v, calls=%d", resp, err, calls)
			}
		})
	}
}

func TestUnaryBruteForceLimiterInterceptor_Refund(t *testing.T) {
	tests := []struct {
		name       string
		handlerErr error
	}{
		{name: "успех"},
		{name: "сбой после отмены RPC", handlerErr: errors.New("repository unavailable")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u, _, r := bruteForceFixture(t, 2)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			info := &grpc.UnaryServerInfo{FullMethod: auth.AuthService_SignIn_FullMethodName}
			req := &auth.SignInRequest{UserName: "alice"}
			var failedID string
			resp, err := u.UnaryServerInterceptor(ctx, req, info, func(c context.Context, v any) (any, error) {
				if c != ctx || v != req {
					t.Fatal("handler arguments changed")
				}
				first := bruteForceMembers(t, r, 1)[0]
				// The second RPC fails while the first reservation is still active.
				_, innerErr := u.UnaryServerInterceptor(ctx, req, info, func(context.Context, any) (any, error) {
					return nil, status.Error(codes.Unauthenticated, "rejected")
				})
				if status.Code(innerErr) != codes.Unauthenticated {
					t.Fatalf("second RPC: %v", innerErr)
				}
				for _, id := range bruteForceMembers(t, r, 2) {
					if id != first {
						failedID = id
					}
				}
				if tt.handlerErr != nil {
					cancel()
					return nil, tt.handlerErr
				}
				return "ok", nil
			})
			if tt.handlerErr == nil {
				if err != nil || resp != "ok" {
					t.Fatalf("success: %v, %v", resp, err)
				}
			} else if !errors.Is(err, tt.handlerErr) || resp != nil {
				t.Fatalf("handler failure: %v, %v", resp, err)
			}
			if got := bruteForceMembers(t, r, 1)[0]; got != failedID {
				t.Fatalf("remaining ID = %q, want %q", got, failedID)
			}
			bruteForceAllow(t, u, "alice", true)
			bruteForceAllow(t, u, "alice", false)
		})
	}
}

func TestUnaryBruteForceLimiterInterceptor_ReserveError(t *testing.T) {
	u, m, _ := bruteForceFixture(t, 1)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if ok, err := u.Allow(ctx, "alice"); ok || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled Allow: %v, %v", ok, err)
	}
	m.SetError("ERR reserve failed")
	if ok, err := u.Allow(t.Context(), "alice"); ok || err == nil || err.Error() != "ERR reserve failed" {
		t.Fatalf("failed Allow: %v, %v", ok, err)
	}
	info := &grpc.UnaryServerInfo{FullMethod: auth.AuthService_SignIn_FullMethodName}
	resp, err := u.UnaryServerInterceptor(t.Context(), &auth.SignInRequest{UserName: "alice"}, info, func(context.Context, any) (any, error) {
		t.Fatal("failed reserve reached handler")
		return nil, nil
	})
	if resp != nil || status.Code(err) != codes.Unavailable {
		t.Fatalf("reserve: %v, %v; want Unavailable", resp, err)
	}
}

type bruteForceRefundHook struct {
	calls int
	err   error
}

func (*bruteForceRefundHook) DialHook(next redis.DialHook) redis.DialHook { return next }

func (*bruteForceRefundHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}

func (h *bruteForceRefundHook) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		err := next(ctx, cmd)
		if cmd.Name() == "zrem" {
			h.calls++
			h.err = err
		}
		return err
	}
}

func TestUnaryBruteForceLimiterInterceptor_RefundError(t *testing.T) {
	tests := []struct {
		name       string
		handlerErr error
	}{
		{name: "сбой возврата после успеха"},
		{name: "сохранение ошибки обработчика", handlerErr: errors.New("storage failed")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u, m, r := bruteForceFixture(t, 1)
			hook := &bruteForceRefundHook{}
			r.AddHook(hook)
			info := &grpc.UnaryServerInfo{FullMethod: auth.AuthService_SignIn_FullMethodName}
			req := &auth.SignInRequest{UserName: "alice"}
			resp, err := u.UnaryServerInterceptor(t.Context(), req, info, func(context.Context, any) (any, error) {
				m.SetError("ERR refund failed")
				if tt.handlerErr != nil {
					return nil, tt.handlerErr
				}
				return "ok", nil
			})
			if hook.calls != 1 || hook.err == nil || hook.err.Error() != "ERR refund failed" {
				t.Fatalf("ZREM: calls=%d, err=%v", hook.calls, hook.err)
			}
			if resp != nil {
				t.Errorf("response = %v, want nil", resp)
			}
			if tt.handlerErr != nil {
				if !errors.Is(err, tt.handlerErr) {
					t.Errorf("got %v, want %v", err, tt.handlerErr)
				}
			} else if status.Code(err) != codes.Unavailable {
				t.Errorf("got %v, want Unavailable", err)
			}
			m.SetError("")
			bruteForceMembers(t, r, 1)
		})
	}
}
