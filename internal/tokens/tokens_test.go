package tokens_test

import (
	"context"
	"encoding/base64"
	"errors"
	"math"
	"testing"
	"time"

	"my-post/internal/domain"
	"my-post/internal/tokens"

	"github.com/golang-jwt/jwt/v5"
	"google.golang.org/grpc/metadata"
)

func TestJWTByUserID_SignedClaims(t *testing.T) {
	const secret = "test-only-signing-key-0123456789"
	tests := []struct {
		name string
		id   int64
		ttl  time.Duration
	}{
		{
			name: "обычный ID",
			id:   42,
			ttl:  17 * time.Minute,
		},
		{
			name: "максимальный ID без потери точности",
			id:   math.MaxInt64,
			ttl:  time.Hour,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			manager := tokens.NewTokenManager([]byte(secret), tt.ttl)

			before := time.Now()
			raw, err := manager.JWTByUserID(tt.id)
			after := time.Now()
			if err != nil {
				t.Fatalf("JWTByUserID: %v", err)
			}

			var claims struct {
				UserID *int64 `json:"user_id"`
				jwt.RegisteredClaims
			}
			token, err := jwt.ParseWithClaims(raw, &claims, func(*jwt.Token) (any, error) {
				return []byte(secret), nil
			}, jwt.WithValidMethods([]string{"HS256"}))
			if err != nil {
				t.Fatalf("ParseWithClaims: %v", err)
			}
			if token == nil || !token.Valid {
				t.Fatal("expected a valid signed JWT")
			}
			if claims.UserID == nil {
				t.Error("missing user_id")
			} else if *claims.UserID != tt.id {
				t.Errorf("got user_id %d, want %d", *claims.UserID, tt.id)
			}
			if claims.ExpiresAt == nil {
				t.Fatal("missing exp")
			}
			minExp, maxExp := before.Add(tt.ttl).Unix(), after.Add(tt.ttl).Unix()
			if got := claims.ExpiresAt.Unix(); got < minExp || got > maxExp {
				t.Errorf("got exp %d, want [%d, %d]", got, minExp, maxExp)
			}
		})
	}
}

func TestExtractAuthToken_Authorization(t *testing.T) {
	manager := tokens.NewTokenManager(nil, 0)
	tests := []struct {
		name    string
		md      metadata.MD
		want    string
		wantErr error
	}{
		{
			name: "Bearer",
			md:   metadata.Pairs("authorization", "Bearer AbC.123-x"),
			want: "AbC.123-x",
		},
		{
			name: "смешанный регистр схемы",
			md:   metadata.Pairs("authorization", "bEaReR XyZ"),
			want: "XyZ",
		},
		{
			name:    "нет metadata",
			wantErr: domain.ErrInvalidAccessToken,
		},
		{
			name:    "пустая metadata",
			md:      metadata.MD{},
			wantErr: domain.ErrInvalidAccessToken,
		},
		{
			name:    "нет authorization",
			md:      metadata.Pairs("other", "Bearer abc"),
			wantErr: domain.ErrInvalidAccessToken,
		},
		{
			name:    "два значения",
			md:      metadata.Pairs("authorization", "Bearer abc", "authorization", "Bearer xyz"),
			wantErr: domain.ErrInvalidAccessToken,
		},
		{
			name:    "пустой заголовок",
			md:      metadata.Pairs("authorization", ""),
			wantErr: domain.ErrInvalidAccessToken,
		},
		{
			name:    "только пробелы",
			md:      metadata.Pairs("authorization", "   "),
			wantErr: domain.ErrInvalidAccessToken,
		},
		{
			name:    "нет разделителя",
			md:      metadata.Pairs("authorization", "Bearer"),
			wantErr: domain.ErrInvalidAccessToken,
		},
		{
			name:    "другая схема",
			md:      metadata.Pairs("authorization", "Basic abc"),
			wantErr: domain.ErrInvalidAccessToken,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			if tt.md != nil {
				ctx = metadata.NewIncomingContext(ctx, tt.md)
			}

			got, err := manager.ExtractAuthToken(ctx)
			if tt.wantErr == nil {
				if err != nil {
					t.Errorf("ExtractAuthToken: %v", err)
				}
			} else if !errors.Is(err, tt.wantErr) {
				t.Errorf("got error %v, want %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("got token %q, want %q", got, tt.want)
			}
		})
	}
}

func TestGenerateRefreshToken_RawURLFormat(t *testing.T) {
	manager := tokens.NewTokenManager(nil, 0)
	got := manager.GenerateRefreshToken()

	if len(got) != 43 {
		t.Errorf("got encoded length %d, want 43", len(got))
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(got)
	if err != nil {
		t.Fatalf("expected unpadded URL-safe base64: %v", err)
	}
	if len(decoded) != 32 {
		t.Errorf("got %d decoded bytes, want 32", len(decoded))
	}
}

func TestGenerateRefreshToken_DistinctValues(t *testing.T) {
	manager := tokens.NewTokenManager(nil, 0)
	first := manager.GenerateRefreshToken()
	if second := manager.GenerateRefreshToken(); second == first {
		t.Error("consecutive refresh tokens are identical")
	}
}
