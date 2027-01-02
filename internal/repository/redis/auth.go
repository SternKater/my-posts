package redis

import (
	"context"
	"fmt"
	"time"

	"my-post/internal/domain"

	"github.com/redis/go-redis/v9"
)

const accessTokenStopListPrefix = "stoplist:token:"

type AuthRepository struct {
	rdb *redis.Client
}

func NewAuthRepository(rdb *redis.Client) *AuthRepository {
	return &AuthRepository{rdb: rdb}
}

func (r *AuthRepository) AddAccessTokenToStopList(
	ctx context.Context,
	accessToken string,
	expiresAt time.Time,
) error {
	if !time.Now().Before(expiresAt) {
		return nil
	}
	if r.rdb == nil {
		return domain.ErrStopListUnavailable
	}

	args := redis.SetArgs{ExpireAt: expiresAt}
	if err := r.rdb.SetArgs(ctx, accessTokenStopListPrefix+accessToken, "1", args).Err(); err != nil {
		return fmt.Errorf("add access token to stop-list: %w: %T", domain.ErrStopListUnavailable, err)
	}
	return nil
}

func (r *AuthRepository) IsAccessTokenInStopList(
	ctx context.Context,
	accessToken string,
) (bool, error) {
	if r.rdb == nil {
		return false, domain.ErrStopListUnavailable
	}
	count, err := r.rdb.Exists(ctx, accessTokenStopListPrefix+accessToken).Result()
	if err != nil {
		return false, fmt.Errorf("check access token in stop-list: %w: %T", domain.ErrStopListUnavailable, err)
	}
	return count != 0, nil
}
