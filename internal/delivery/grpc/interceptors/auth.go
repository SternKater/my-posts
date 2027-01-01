package interceptors

import (
	"context"
	"errors"
	"log"
	"strings"

	"my-post/internal/domain"
	"my-post/pkg/auth"

	"github.com/golang-jwt/jwt/v5"
	"github.com/redis/go-redis/v9"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type jwtExtractor interface {
	ExtractAuthToken(ctx context.Context) (string, error)
}

type activeUserRepository interface {
	IsUserActive(ctx context.Context, userID int64) (bool, error)
}

type AuthTokenFields struct {
	UserID int64 `json:"user_id"`
	jwt.RegisteredClaims
}

type UnaryTokenInterceptor struct {
	rdb            *redis.Client
	tokenExtractor jwtExtractor
	secret         []byte
	users          activeUserRepository
}

func NewUnaryTokenInterceptor(
	db *redis.Client,
	secret string,
	extractor jwtExtractor,
	users activeUserRepository,
) (*UnaryTokenInterceptor, error) {
	if strings.TrimSpace(secret) == "" {
		return nil, domain.ErrJWTSecretRequired
	}

	return &UnaryTokenInterceptor{
		rdb:            db,
		tokenExtractor: extractor,
		secret:         []byte(secret),
		users:          users,
	}, nil
}

func (u *UnaryTokenInterceptor) UnaryServerInterceptor(
	ctx context.Context,
	req any,
	info *grpc.UnaryServerInfo,
	handler grpc.UnaryHandler,
) (any, error) {
	switch info.FullMethod {
	case auth.AuthService_SignIn_FullMethodName,
		auth.AuthService_SignUp_FullMethodName,
		auth.AuthService_AuthRefresh_FullMethodName:
		return handler(ctx, req)
	}

	// no authorization field or invalid field format
	token, err := extractAuthToken(ctx)
	if err != nil {
		return nil, err
	}

	jwtToken, err := jwt.ParseWithClaims(
		token,
		&AuthTokenFields{},
		func(token *jwt.Token) (interface{}, error) {
			return u.secret, nil
		},
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithExpirationRequired(),
	)
	if err != nil {
		return nil, status.Error(
			codes.Unauthenticated,
			"Invalid or expired token",
		)
	}

	claims, ok := jwtToken.Claims.(*AuthTokenFields)
	if !ok || !jwtToken.Valid || claims.UserID <= 0 {
		return nil, status.Error(
			codes.Unauthenticated,
			"Invalid token",
		)
	}

	_, err = u.rdb.Get(ctx, "stoplist:token:"+token).Result()
	switch {
	case err == nil:
		return nil, status.Error(
			codes.Unauthenticated,
			"Token in stop-list",
		)
	case !errors.Is(err, redis.Nil):
		log.Printf("token stoplist: %v", err)
		return nil, status.Error(
			codes.Unavailable,
			"Token stop-list unavailable",
		)
	}

	active, err := u.users.IsUserActive(ctx, claims.UserID)
	if err != nil {
		log.Printf("check active user: %v", err)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, status.FromContextError(ctxErr).Err()
		}

		return nil, status.Error(
			codes.Internal,
			domain.ErrInternal.Error(),
		)
	}

	if !active {
		return nil, status.Error(
			codes.Unauthenticated,
			domain.ErrInvalidAccessToken.Error(),
		)
	}

	return handler(
		context.WithValue(ctx, domain.UserIDKey, claims.UserID),
		req,
	)
}

func extractAuthToken(ctx context.Context) (string, error) {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok || len(md.Get("authorization")) != 1 {
		return "", status.Error(
			codes.Unauthenticated,
			"A single authorization header is required",
		)
	}

	fields := strings.Fields(md.Get("authorization")[0])
	if len(fields) != 2 || !strings.EqualFold(fields[0], "Bearer") {
		return "", status.Error(
			codes.Unauthenticated,
			"Expected Bearer token",
		)
	}

	return fields[1], nil
}
