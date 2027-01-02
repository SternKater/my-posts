package service

import (
	"context"

	"my-post/internal/domain"
)

type AccessTokenService struct {
	isSessionActive func(ctx context.Context, userID, refreshTokenID int64) (bool, error)
	redisRepo       AuthRedisRepositoryInterface
}

func NewAccessTokenService(
	isSessionActive func(ctx context.Context, userID, refreshTokenID int64) (bool, error),
	redisRepo AuthRedisRepositoryInterface,
) *AccessTokenService {
	return &AccessTokenService{
		isSessionActive: isSessionActive,
		redisRepo:       redisRepo,
	}
}

func (a *AccessTokenService) CheckAccessToken(
	ctx context.Context,
	accessToken domain.AuthAccessToken,
) error {
	inStopList, err := a.redisRepo.IsAccessTokenInStopList(ctx, accessToken.TokenValue)
	if err != nil {
		return err
	}
	if inStopList {
		return domain.ErrInvalidAccessToken
	}

	active, err := a.isSessionActive(ctx, accessToken.UserID, accessToken.RefreshTokenID)
	if err != nil {
		return err
	}
	if !active {
		return domain.ErrInvalidAccessToken
	}

	return nil
}
