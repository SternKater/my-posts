package interceptors

import (
	"context"
	"errors"
	"log"
	"strings"

	"my-post/internal/domain"
	redisrepo "my-post/internal/repository/redis"
	"my-post/internal/service"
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

type accessTokenService interface {
	CheckAccessToken(ctx context.Context, accessToken domain.AuthAccessToken) error
}

type AuthTokenFields struct {
	UserID         int64 `json:"user_id"`
	RefreshTokenID int64 `json:"rid"`
	jwt.RegisteredClaims
}

type UnaryTokenInterceptor struct {
	secret  []byte
	service accessTokenService
}

// Deprecated: use NewUnaryTokenInterceptorWithService to inject the access token service.
func NewUnaryTokenInterceptor(
	db *redis.Client,
	secret string,
	_ jwtExtractor,
	users activeUserRepository,
) (*UnaryTokenInterceptor, error) {
	isSessionActive := func(ctx context.Context, userID, _ int64) (bool, error) {
		if users == nil {
			return false, nil
		}
		return users.IsUserActive(ctx, userID)
	}

	if repo, ok := users.(interface {
		IsSessionActive(ctx context.Context, userID, refreshTokenID int64) (bool, error)
	}); ok {
		isSessionActive = repo.IsSessionActive
	}

	redisRepository := redisrepo.NewAuthRepository(db)
	tokenService := service.NewAccessTokenService(isSessionActive, redisRepository)
	return NewUnaryTokenInterceptorWithService(secret, tokenService)
}

func NewUnaryTokenInterceptorWithService(
	secret string,
	s accessTokenService,
) (*UnaryTokenInterceptor, error) {
	if strings.TrimSpace(secret) == "" {
		return nil, domain.ErrJWTSecretRequired
	}

	return &UnaryTokenInterceptor{
		secret:  []byte(secret),
		service: s,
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
		jwt.WithStrictDecoding(),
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

	accessToken := domain.AuthAccessToken{
		TokenValue:     token,
		UserID:         claims.UserID,
		RefreshTokenID: claims.RefreshTokenID,
		ExpiresAt:      claims.ExpiresAt.Time,
	}
	if err := u.service.CheckAccessToken(ctx, accessToken); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, status.FromContextError(ctxErr).Err()
		}
		if errors.Is(err, domain.ErrInvalidAccessToken) {
			return nil, status.Error(codes.Unauthenticated, domain.ErrInvalidAccessToken.Error())
		}
		log.Printf("check access token: %v", err)
		if errors.Is(err, domain.ErrStopListUnavailable) {
			return nil, status.Error(codes.Unavailable, domain.ErrStopListUnavailable.Error())
		}
		return nil, status.Error(codes.Internal, domain.ErrInternal.Error())
	}

	ctx = context.WithValue(ctx, domain.UserIDKey, claims.UserID)
	if info.FullMethod == auth.AuthService_SignOut_FullMethodName {
		ctx = context.WithValue(ctx, domain.AccessTokenKey, accessToken)
	}
	return handler(ctx, req)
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
