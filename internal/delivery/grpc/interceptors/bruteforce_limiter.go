package interceptors

import (
	"context"
	"log"
	"my-post/pkg/auth"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type UnaryBruteForceLimiterInterceptor struct {
	window         *slidingWindow
	cleanupTimeout time.Duration
}

// Allow records an attempt. The interceptor additionally releases the reservation
// after successful authentication or an infrastructure error.
func (u *UnaryBruteForceLimiterInterceptor) Allow(
	ctx context.Context,
	login string,
) (bool, error) {
	login = strings.ToLower(strings.TrimSpace(login))

	_, allowed, err := u.window.reserve(
		ctx,
		"brute:login:v2:"+login,
	)

	return allowed, err
}

func NewUnaryBruteForceLimiterInterceptor(r *redis.Client, l int, w int, s string, scriptLoadTimeout time.Duration, cleanupTimeout time.Duration) (*UnaryBruteForceLimiterInterceptor, error) {
	window, err := newSlidingWindow(r, l, w, s, scriptLoadTimeout)
	if err != nil {
		return nil, err
	}
	return &UnaryBruteForceLimiterInterceptor{
		window:         window,
		cleanupTimeout: cleanupTimeout,
	}, nil
}

func (u *UnaryBruteForceLimiterInterceptor) UnaryServerInterceptor(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
	var login string
	switch info.FullMethod {
	case auth.AuthService_SignIn_FullMethodName:
		if r, ok := req.(*auth.SignInRequest); ok {
			login = r.GetUserName()
		}
	case auth.AuthService_SignUp_FullMethodName:
		if r, ok := req.(*auth.SignUpRequest); ok {
			login = r.GetUserName()
		}
	default:
		return handler(ctx, req)
	}
	login = strings.ToLower(strings.TrimSpace(login))

	if login == "" {
		return handler(ctx, req)
	}
	key := "brute:login:v2:" + login
	id, allowed, err := u.window.reserve(ctx, key)
	if err != nil {
		log.Printf("brute-force limiter: %v", err)
		return nil, status.Error(codes.Unavailable, "Brute-force limiter unavailable")
	}
	if !allowed {
		return nil, status.Error(codes.ResourceExhausted, "Too many authentication attempts")
	}

	resp, err := handler(ctx, req)
	if !authenticationFailed(err) {
		// Refund only this attempt, preserving failures from concurrent requests.
		// A cancelled RPC must not prevent the refund of an infrastructure error.
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), u.cleanupTimeout)
		defer cancel()
		if releaseErr := u.window.rdb.ZRem(cleanupCtx, key, id).Err(); releaseErr != nil {
			log.Printf("release authentication attempt: %v", releaseErr)
			if err == nil {
				return nil, status.Error(codes.Unavailable, "Brute-force limiter unavailable")
			}
		}
	}
	return resp, err
}

func authenticationFailed(err error) bool {
	switch status.Code(err) {
	case codes.Unauthenticated, codes.PermissionDenied, codes.InvalidArgument, codes.AlreadyExists:
		return true
	default:
		return false
	}
}
