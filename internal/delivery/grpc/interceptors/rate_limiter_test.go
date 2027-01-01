package interceptors_test

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"my-post/internal/delivery/grpc/interceptors"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
)

const (
	rateLimitLua = "../../../../scripts/lua/rate_limiter.lua"
	rateLimitIP  = "192.0.2.1"
	rateLimitKey = "rate:ip:v2:" + rateLimitIP
)

func rateLimitRedis(t *testing.T) (*miniredis.Miniredis, *redis.Client) {
	t.Helper()
	m := miniredis.RunT(t)
	m.SetTime(time.Unix(1700000000, 0))
	rdb := redis.NewClient(&redis.Options{
		Addr:         m.Addr(),
		MaxRetries:   -1,
		DialTimeout:  time.Second,
		ReadTimeout:  time.Second,
		WriteTimeout: time.Second,
	})
	t.Cleanup(func() {
		if err := rdb.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	if err := rdb.Ping(t.Context()).Err(); err != nil {
		t.Fatal(err)
	}
	return m, rdb
}

func rateLimitNew(t *testing.T, rdb *redis.Client, limit int) *interceptors.UnaryRateLimiterInterceptor {
	t.Helper()
	u, err := interceptors.NewUnaryRateLimiterInterceptor(rdb, limit, 10, rateLimitLua, time.Second)
	if err != nil || u == nil {
		t.Fatalf("NewUnaryRateLimiterInterceptor: %v, %v", u, err)
	}
	return u
}

func rateLimitAllow(t *testing.T, u *interceptors.UnaryRateLimiterInterceptor, ip string, want bool) {
	t.Helper()
	got, err := u.Allow(t.Context(), ip)
	if err != nil || got != want {
		t.Fatalf("Allow(%s) = %v, %v; want %v, nil", ip, got, err, want)
	}
}

func TestNewUnaryRateLimiterInterceptor_Validation(t *testing.T) {
	tests := []struct {
		name   string
		noDB   bool
		limit  int
		window int
	}{
		{name: "нет клиента", noDB: true, limit: 1, window: 1},
		{name: "нулевой лимит", limit: 0, window: 1},
		{name: "отрицательный лимит", limit: -1, window: 1},
		{name: "нулевое окно", limit: 1, window: 0},
		{name: "отрицательное окно", limit: 1, window: -1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, rdb := rateLimitRedis(t)
			if tt.noDB {
				rdb = nil
			}
			u, err := interceptors.NewUnaryRateLimiterInterceptor(rdb, tt.limit, tt.window, rateLimitLua, time.Second)
			if err == nil || u != nil {
				t.Fatalf("got %v, %v; want nil, validation error", u, err)
			}
		})
	}
}

func TestNewUnaryRateLimiterInterceptor_MissingLua(t *testing.T) {
	_, rdb := rateLimitRedis(t)
	path := filepath.Join(t.TempDir(), "missing.lua")
	u, err := interceptors.NewUnaryRateLimiterInterceptor(rdb, 1, 10, path, time.Second)
	if !errors.Is(err, os.ErrNotExist) || u != nil {
		t.Fatalf("got %v, %v; want nil, file not found", u, err)
	}
}

func TestNewUnaryRateLimiterInterceptor_ScriptLoadFailure(t *testing.T) {
	m, rdb := rateLimitRedis(t)
	m.SetError("ERR load failure")
	u, err := interceptors.NewUnaryRateLimiterInterceptor(rdb, 1, 10, rateLimitLua, time.Second)
	if err == nil || !strings.Contains(err.Error(), "load failure") || u != nil {
		t.Fatalf("got %v, %v; want nil, load failure", u, err)
	}
}

func TestUnaryRateLimiterInterceptor_AllowScriptFlush(t *testing.T) {
	_, rdb := rateLimitRedis(t)
	u := rateLimitNew(t, rdb, 2)
	ctx := t.Context()
	content, err := os.ReadFile(rateLimitLua)
	if err != nil {
		t.Fatal(err)
	}
	exists, err := rdb.ScriptExists(ctx, redis.NewScript(string(content)).Hash()).Result()
	if err != nil || len(exists) != 1 || !exists[0] {
		t.Fatalf("ScriptExists = %v, %v; want [true], nil", exists, err)
	}
	rateLimitAllow(t, u, rateLimitIP, true)
	if err := rdb.ScriptFlush(ctx).Err(); err != nil {
		t.Fatal(err)
	}
	allowed, err := u.Allow(ctx, rateLimitIP)
	if allowed || err == nil || !strings.Contains(err.Error(), "NOSCRIPT") {
		t.Fatalf("Allow = %v, %v; want false, NOSCRIPT", allowed, err)
	}
}

func TestUnaryRateLimiterInterceptor_AllowWindowBoundary(t *testing.T) {
	m, rdb := rateLimitRedis(t)
	u := rateLimitNew(t, rdb, 2)
	now := time.Unix(1700000000, 0)
	advance := func(d time.Duration) {
		now = now.Add(d)
		m.SetTime(now)
		m.FastForward(d)
	}
	members := func() []string {
		t.Helper()
		ids, err := rdb.ZRange(t.Context(), rateLimitKey, 0, -1).Result()
		if err != nil || len(ids) != 2 {
			t.Fatalf("ZRange = %v, %v; want two reservations", ids, err)
		}
		return ids
	}

	rateLimitAllow(t, u, rateLimitIP, true)
	advance(5 * time.Second)
	rateLimitAllow(t, u, rateLimitIP, true)
	before := members()
	if ttl := m.TTL(rateLimitKey); ttl != 10*time.Second {
		t.Fatalf("TTL after second request = %v, want 10s", ttl)
	}

	advance(4 * time.Second)
	rateLimitAllow(t, u, rateLimitIP, false)
	if ttl := m.TTL(rateLimitKey); ttl != 6*time.Second {
		t.Fatalf("TTL after rejection = %v, want 6s", ttl)
	}
	advance(time.Second)
	if ids := members(); ids[0] != before[0] || ids[1] != before[1] {
		t.Fatalf("before cutoff request = %v, want %v", ids, before)
	}
	rateLimitAllow(t, u, rateLimitIP, true)
	after := members()
	if after[0] != before[1] || after[1] == before[0] {
		t.Fatalf("at cutoff got %v, want [%s new]", after, before[1])
	}
	rateLimitAllow(t, u, rateLimitIP, false)
}

func TestUnaryRateLimiterInterceptor_AllowTTL(t *testing.T) {
	m, rdb := rateLimitRedis(t)
	u := rateLimitNew(t, rdb, 1)
	rateLimitAllow(t, u, rateLimitIP, true)
	if ttl := m.TTL(rateLimitKey); ttl != 10*time.Second {
		t.Fatalf("TTL = %v, want 10s", ttl)
	}
	m.SetTime(time.Unix(1700000010, 0))
	m.FastForward(10 * time.Second)
	if m.Exists(rateLimitKey) {
		t.Fatal("key still exists after TTL")
	}
	rateLimitAllow(t, u, rateLimitIP, true)
}

func TestUnaryRateLimiterInterceptor_AllowPerIP(t *testing.T) {
	_, rdb := rateLimitRedis(t)
	u := rateLimitNew(t, rdb, 2)
	if err := rdb.Set(t.Context(), "rate:ip:"+rateLimitIP, "legacy", 0).Err(); err != nil {
		t.Fatal(err)
	}
	rateLimitAllow(t, u, rateLimitIP, true)
	rateLimitAllow(t, u, rateLimitIP, true)
	rateLimitAllow(t, u, rateLimitIP, false)
	rateLimitAllow(t, u, "192.0.2.2", true)
	rateLimitAllow(t, u, rateLimitIP, false)
}

func TestUnaryRateLimiterInterceptor_AllowCanceled(t *testing.T) {
	m, rdb := rateLimitRedis(t)
	u := rateLimitNew(t, rdb, 1)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	allowed, err := u.Allow(ctx, rateLimitIP)
	if allowed || !errors.Is(err, context.Canceled) {
		t.Fatalf("Allow = %v, %v; want false, context.Canceled", allowed, err)
	}
	if m.Exists(rateLimitKey) {
		t.Fatal("canceled request consumed quota")
	}
}

func TestUnaryRateLimiterInterceptor_UnaryServerInterceptor(t *testing.T) {
	addr := &net.TCPAddr{IP: net.ParseIP(rateLimitIP), Port: 8080}
	tests := []struct {
		name      string
		peer      *peer.Peer
		reserveIP string
		failRedis bool
		want      codes.Code
		wantCalls int
	}{
		{name: "нет peer", want: codes.Internal},
		{name: "нет адреса", peer: &peer.Peer{}, want: codes.Internal},
		{name: "разрешён", peer: &peer.Peer{Addr: addr}, want: codes.OK, wantCalls: 1},
		{
			name:      "лимит по IP без порта",
			peer:      &peer.Peer{Addr: addr},
			reserveIP: rateLimitIP,
			want:      codes.ResourceExhausted,
		},
		{
			name:      "адрес без порта",
			peer:      &peer.Peer{Addr: &net.IPAddr{IP: addr.IP}},
			reserveIP: rateLimitIP,
			want:      codes.ResourceExhausted,
		},
		{
			name:      "ошибка выполнения Lua",
			peer:      &peer.Peer{Addr: addr},
			failRedis: true,
			want:      codes.Unavailable,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, rdb := rateLimitRedis(t)
			u := rateLimitNew(t, rdb, 1)
			ctx := t.Context()
			if tt.peer != nil {
				ctx = peer.NewContext(ctx, tt.peer)
			}
			if tt.reserveIP != "" {
				rateLimitAllow(t, u, tt.reserveIP, true)
			}
			if tt.failRedis {
				m.SetError("ERR eval failure")
			}

			calls := 0
			handler := func(gotCtx context.Context, req any) (any, error) {
				calls++
				if gotCtx != ctx || req != "request" {
					t.Error("handler received different context or request")
				}
				return "response", nil
			}
			got, err := u.UnaryServerInterceptor(ctx, "request", &grpc.UnaryServerInfo{}, handler)
			if code := status.Code(err); code != tt.want {
				t.Errorf("got %v, want %v", err, tt.want)
			}
			if calls != tt.wantCalls {
				t.Errorf("handler calls = %d, want %d", calls, tt.wantCalls)
			}
			if tt.want == codes.OK {
				if err != nil || got != "response" {
					t.Errorf("got %v, %v; want response, nil", got, err)
				}
				rateLimitAllow(t, u, rateLimitIP, false)
			} else if got != nil {
				t.Errorf("got response %v, want nil", got)
			}
		})
	}
}
