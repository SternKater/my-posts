package tokens

import (
	"context"
	"errors"
	"fmt"
	"my-post/internal/domain"
	"strings"
	"time"

	"crypto/rand"
	"encoding/base64"

	"github.com/golang-jwt/jwt/v5"
	"google.golang.org/grpc/metadata"
)

var ErrJWTSecretRequired = errors.New(
	"JWT_SECRET environment variable is required and cannot be empty",
)

type TokenManager struct {
	jwtSecret      []byte
	accessTokenTTL time.Duration
}

func NewTokenManager(secret []byte, accessTokenTTL time.Duration) *TokenManager {
	return &TokenManager{
		jwtSecret:      secret,
		accessTokenTTL: accessTokenTTL,
	}
}

func (t *TokenManager) JWTByUserID(id int64) (string, error) {
	return t.JWTByUserIDAndRefreshTokenID(id, 0)
}

// Store only the refresh token ID in the JWT.
func (t *TokenManager) JWTByUserIDAndRefreshTokenID(userID, refreshTokenID int64) (string, error) {
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"user_id": userID,
		"rid":     refreshTokenID,
		"jti":     rand.Text(),
		"exp":     time.Now().Add(t.accessTokenTTL).Unix(),
	})
	jwtToken, err := token.SignedString(t.jwtSecret)
	if err != nil {
		return "", fmt.Errorf("sign access token: %w: %v", domain.ErrInternal, err)
	}

	return jwtToken, nil
}

func (t *TokenManager) ExtractAuthToken(ctx context.Context) (string, error) {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return "", domain.ErrInvalidAccessToken
	}

	authHeader := md.Get("authorization")
	if len(authHeader) == 0 {
		return "", domain.ErrInvalidAccessToken
	}

	if len(authHeader) != 1 {
		return "", domain.ErrInvalidAccessToken
	}

	parts := strings.SplitN(authHeader[0], " ", 2)

	if len(parts) != 2 || strings.ToLower(parts[0]) != "bearer" {
		return "", domain.ErrInvalidAccessToken
	}

	return parts[1], nil
}

func (t *TokenManager) GenerateRefreshToken() string {
	var value [32]byte
	rand.Read(value[:])

	return base64.RawURLEncoding.EncodeToString(
		value[:],
	)
}
