//go:build integration

package interceptors_test

import (
	"context"
	"crypto/rand"
	"net"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
)

func rateLimitTestRedis(t *testing.T) *redis.Client {
	t.Helper()
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Fatal("set TEST_REDIS_ADDR to a test Redis server (host:port)")
	}
	rdb := redis.NewClient(&redis.Options{
		Addr:         addr,
		MaxRetries:   -1,
		DialTimeout:  2 * time.Second,
		ReadTimeout:  2 * time.Second,
		WriteTimeout: 2 * time.Second,
	})
	t.Cleanup(func() {
		if err := rdb.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	if err := rdb.Ping(t.Context()).Err(); err != nil {
		t.Fatalf("Redis ping: %v", err)
	}
	return rdb
}

func rateLimitTestIP(t *testing.T, rdb *redis.Client) string {
	t.Helper()
	// A unique address in 2001:db8::/32 keeps concurrent test runs independent.
	addr := make(net.IP, net.IPv6len)
	copy(addr, []byte{0x20, 0x01, 0x0d, 0xb8})
	rand.Read(addr[4:])
	ip := addr.String()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := rdb.Del(ctx, "rate:ip:v2:"+ip).Err(); err != nil {
			t.Errorf("delete test key: %v", err)
		}
	})
	return ip
}

func TestUnaryRateLimiterInterceptor_RedisPerIP(t *testing.T) {
	rdb := rateLimitTestRedis(t)
	u := rateLimitNew(t, rdb, 2)
	tests := []struct {
		name      string
		used      int
		anotherIP bool
		want      codes.Code
	}{
		{name: "первый запрос", want: codes.OK},
		{name: "последний доступный запрос", used: 1, want: codes.OK},
		{name: "лимит исчерпан", used: 2, want: codes.ResourceExhausted},
		{name: "другой IP", used: 2, anotherIP: true, want: codes.OK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ip := rateLimitTestIP(t, rdb)
			for range tt.used {
				rateLimitAllow(t, u, ip, true)
			}
			if tt.anotherIP {
				ip = rateLimitTestIP(t, rdb)
			}
			addr := &net.TCPAddr{IP: net.ParseIP(ip), Port: 8000}
			ctx := peer.NewContext(t.Context(), &peer.Peer{Addr: addr})
			calls := 0
			handler := func(context.Context, any) (any, error) {
				calls++
				return "ok", nil
			}
			got, err := u.UnaryServerInterceptor(ctx, "request", &grpc.UnaryServerInfo{}, handler)
			if status.Code(err) != tt.want {
				t.Fatalf("got %v, want %v", err, tt.want)
			}
			if tt.want == codes.OK {
				if calls != 1 || got != "ok" {
					t.Errorf("calls = %d, response = %v, want 1, ok", calls, got)
				}
			} else if calls != 0 || got != nil {
				t.Errorf("blocked request: calls = %d, response = %v", calls, got)
			}
		})
	}
}

func TestUnaryRateLimiterInterceptor_RedisSlidingWindow(t *testing.T) {
	rdb := rateLimitTestRedis(t)
	ip := rateLimitTestIP(t, rdb)
	key := "rate:ip:v2:" + ip
	ctx := t.Context()
	u := rateLimitNew(t, rdb, 2)
	rateLimitAllow(t, u, ip, true)
	rateLimitAllow(t, u, ip, true)
	rateLimitAllow(t, u, ip, false)
	ttl, err := rdb.PTTL(ctx, key).Result()
	if err != nil || ttl <= 0 || ttl > 10*time.Second {
		t.Fatalf("PTTL = %v, %v, want (0, 10s]", ttl, err)
	}
	before, err := rdb.ZRange(ctx, key, 0, -1).Result()
	if err != nil || len(before) != 2 {
		t.Fatalf("ZRange = %v, %v, want two reservations", before, err)
	}
	// Age one actual reservation using the same clock and units as the Lua script.
	now, err := rdb.Time(ctx).Result()
	if err != nil {
		t.Fatal(err)
	}
	old := redis.Z{Score: float64(now.Add(-11 * time.Second).UnixMicro()), Member: before[0]}
	if err := rdb.ZAddXX(ctx, key, old).Err(); err != nil {
		t.Fatal(err)
	}
	rateLimitAllow(t, u, ip, true)
	rateLimitAllow(t, u, ip, false)
	after, err := rdb.ZRange(ctx, key, 0, -1).Result()
	if err != nil || len(after) != 2 || !slices.Contains(after, before[1]) || slices.Contains(after, before[0]) {
		t.Fatalf("reservations before = %v, after = %v, error = %v", before, after, err)
	}
}

func TestUnaryRateLimiterInterceptor_RedisConcurrent(t *testing.T) {
	const limit = 3
	rdb := rateLimitTestRedis(t)
	ip := rateLimitTestIP(t, rdb)
	first, second := rateLimitNew(t, rdb, limit), rateLimitNew(t, rdb, limit)
	ctx := t.Context()
	type result struct {
		allowed bool
		err     error
	}
	start := make(chan struct{})
	results := make(chan result, 12)
	for i := range cap(results) {
		u := first
		if i%2 != 0 {
			u = second
		}
		go func() {
			<-start
			allowed, err := u.Allow(ctx, ip)
			results <- result{allowed, err}
		}()
	}
	close(start)
	accepted := 0
	for range cap(results) {
		got := <-results
		if got.err != nil {
			t.Errorf("Allow: %v", got.err)
		}
		if got.allowed {
			accepted++
		}
	}
	if accepted != limit {
		t.Errorf("accepted = %d, want %d", accepted, limit)
	}
	if n, err := rdb.ZCard(ctx, "rate:ip:v2:"+ip).Result(); err != nil || n != limit {
		t.Errorf("ZCard = %d, %v, want %d, nil", n, err, limit)
	}
}
