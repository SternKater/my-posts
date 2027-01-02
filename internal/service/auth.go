package service

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"my-post/internal/domain"

	"golang.org/x/crypto/bcrypt"
)

type AuthRepositoryInterface interface {
	CreateUser(ctx context.Context, login, password, userIdentify string) (*domain.Auth, error)
	LoginUser(ctx context.Context, login, password, userIdentify string) (*domain.Auth, error)
	SaveRefreshToken(ctx context.Context, token domain.AuthRefreshToken) error
	DeleteUser(ctx context.Context, userID int64) error
}

type AuthTokenInterface interface {
	GenerateRefreshToken() string
	JWTByUserID(id int64) (string, error)
}

type AuthRefreshTokenRepositoryInterface interface {
	AuthRepositoryInterface

	CreateRefreshToken(ctx context.Context, token domain.AuthRefreshToken) (int64, error)
	GetRefreshToken(ctx context.Context, refreshToken string) (*domain.AuthRefreshToken, time.Time, error)
	RotateRefreshToken(
		ctx context.Context,
		oldRefreshToken *domain.AuthRefreshToken,
		newRefreshToken string,
		expiresAt time.Time,
	) (int64, error)
	GetActiveRefreshToken(ctx context.Context, oldRefreshToken *domain.AuthRefreshToken) (int64, string, error)
	DeleteRefreshToken(ctx context.Context, oldRefreshToken *domain.AuthRefreshToken) error
	DeleteUserRefreshTokens(ctx context.Context, oldRefreshToken *domain.AuthRefreshToken) error
	LogoutUser(ctx context.Context, userID, refreshTokenID int64, userIdentify string) error
}

type AuthTokenManagerInterface interface {
	AuthTokenInterface
	JWTByUserIDAndRefreshTokenID(userID, refreshTokenID int64) (string, error)
}

type AuthRedisRepositoryInterface interface {
	AddAccessTokenToStopList(ctx context.Context, accessToken string, expiresAt time.Time) error
	IsAccessTokenInStopList(ctx context.Context, accessToken string) (bool, error)
}

type AuthService struct {
	repo                    AuthRepositoryInterface
	tkMgr                   AuthTokenInterface
	refreshTokenRepo        AuthRefreshTokenRepositoryInterface
	redisRepo               AuthRedisRepositoryInterface
	accessTokenMgr          AuthTokenManagerInterface
	refreshTokenTTL         time.Duration
	refreshTokenGracePeriod time.Duration
	bcryptCost              int
}

// Deprecated: use NewAuthServiceWithRedis for AuthRefresh, SignOut and session-bound JWTs.
func NewAuthService(r AuthRepositoryInterface, t AuthTokenInterface, refreshTokenTTL time.Duration, bcryptCost int) *AuthService {
	return &AuthService{
		repo:            r,
		tkMgr:           t,
		refreshTokenTTL: refreshTokenTTL,
		bcryptCost:      bcryptCost,
	}
}

func NewAuthServiceWithRedis(
	r AuthRefreshTokenRepositoryInterface,
	t AuthTokenManagerInterface,
	redisRepo AuthRedisRepositoryInterface,
	refreshTokenTTL, refreshTokenGracePeriod time.Duration,
	bcryptCost int,
) *AuthService {
	authService := NewAuthService(r, t, refreshTokenTTL, bcryptCost)
	authService.refreshTokenRepo = r
	authService.accessTokenMgr = t
	authService.redisRepo = redisRepo
	authService.refreshTokenGracePeriod = refreshTokenGracePeriod

	return authService
}

func (a *AuthService) CreateUser(
	ctx context.Context,
	login, password, userIdentify string,
) (*domain.Auth, error) {

	err := validateLogin(login)
	if err != nil {
		return nil, err
	}

	if err := validatePassword(password); err != nil {
		return nil, err
	}

	if err := validateUserIdentify(userIdentify); err != nil {
		return nil, err
	}

	passwordHash, err := bcrypt.GenerateFromPassword(
		[]byte(password),
		a.bcryptCost,
	)
	if err != nil {
		return nil, fmt.Errorf("create user: hash password: %w: %v", domain.ErrInternal, err)
	}

	user, err := a.repo.CreateUser(ctx, login, string(passwordHash), userIdentify)
	if err != nil {
		return nil, err
	}

	return a.createTokens(ctx, user, userIdentify)
}

func (a *AuthService) LoginUser(
	ctx context.Context,
	login, password, userIdentify string,
) (*domain.Auth, error) {

	err := validateLogin(login)
	if err != nil {
		return nil, err
	}

	if err := validatePassword(password); err != nil {
		return nil, domain.ErrInvalidCredentials
	}

	if err := validateUserIdentify(userIdentify); err != nil {
		return nil, err
	}

	user, err := a.repo.LoginUser(ctx, login, password, userIdentify)
	if err != nil {
		return nil, err
	}

	return a.createTokens(ctx, user, userIdentify)
}

func (a *AuthService) createTokens(
	ctx context.Context,
	user *domain.Auth,
	userIdentify string,
) (*domain.Auth, error) {
	if a.refreshTokenRepo != nil {
		refreshToken := a.newRefreshToken(user.ID, userIdentify)
		refreshTokenID, err := a.refreshTokenRepo.CreateRefreshToken(ctx, refreshToken)
		if err != nil {
			return nil, err
		}

		return a.createAccessToken(user, refreshTokenID, refreshToken.TokenValue)
	}

	accessToken, err := a.tkMgr.JWTByUserID(user.ID)
	if err != nil {
		return nil, err
	}

	refreshToken := a.newRefreshToken(user.ID, userIdentify)
	if err := a.repo.SaveRefreshToken(ctx, refreshToken); err != nil {
		return nil, err
	}

	user.AccessToken = accessToken
	user.RefreshToken = refreshToken.TokenValue

	return user, nil
}

func (a *AuthService) newRefreshToken(userID int64, userIdentify string) domain.AuthRefreshToken {
	return domain.AuthRefreshToken{
		UserID:             userID,
		TokenValue:         a.tkMgr.GenerateRefreshToken(),
		UserIdentifyString: userIdentify,
		ExpiresAt:          time.Now().Add(a.refreshTokenTTL),
	}
}

func (a *AuthService) createAccessToken(
	user *domain.Auth,
	refreshTokenID int64,
	refreshToken string,
) (*domain.Auth, error) {
	accessToken, err := a.accessTokenMgr.JWTByUserIDAndRefreshTokenID(user.ID, refreshTokenID)
	if err != nil {
		return nil, err
	}

	user.AccessToken = accessToken
	user.RefreshToken = refreshToken

	return user, nil
}

func (a *AuthService) LogoutUser(
	ctx context.Context,
	userID int64,
	userIdentify string,
) error {
	if err := validateUserIdentify(userIdentify); err != nil {
		return err
	}

	accessToken, ok := ctx.Value(domain.AccessTokenKey).(domain.AuthAccessToken)
	if !ok || userID <= 0 || accessToken.UserID != userID || accessToken.RefreshTokenID <= 0 ||
		accessToken.TokenValue == "" || accessToken.ExpiresAt.IsZero() {
		return domain.ErrInvalidAccessToken
	}
	if a.refreshTokenRepo == nil || a.redisRepo == nil {
		return fmt.Errorf("logout user: %w", domain.ErrInternal)
	}

	err := a.refreshTokenRepo.LogoutUser(ctx, userID, accessToken.RefreshTokenID, userIdentify)
	if err != nil {
		return err
	}

	// Finish revocation even if the client disconnects after the database update.
	redisCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()

	return a.redisRepo.AddAccessTokenToStopList(redisCtx, accessToken.TokenValue, accessToken.ExpiresAt)
}

func (a *AuthService) NewTokenUser(
	ctx context.Context,
	refreshToken, userIdentify string,
) (*domain.Auth, error) {
	if err := validateUserIdentify(userIdentify); err != nil {
		return nil, err
	}
	if err := validateRefreshToken(refreshToken); err != nil {
		return nil, err
	}
	if a.refreshTokenRepo == nil {
		return nil, fmt.Errorf("new token user: %w", domain.ErrInternal)
	}

	oldRefreshToken, now, err := a.refreshTokenRepo.GetRefreshToken(ctx, refreshToken)
	if err != nil {
		return nil, err
	}

	if oldRefreshToken.UsedAt == nil && oldRefreshToken.UserIdentifyString == userIdentify &&
		now.Before(oldRefreshToken.ExpiresAt) {
		newRefreshToken := a.newRefreshToken(oldRefreshToken.UserID, userIdentify)
		refreshTokenID, err := a.refreshTokenRepo.RotateRefreshToken(
			ctx,
			oldRefreshToken,
			newRefreshToken.TokenValue,
			newRefreshToken.ExpiresAt,
		)
		if err != nil {
			return nil, err
		}
		if refreshTokenID != 0 {
			user := &domain.Auth{ID: oldRefreshToken.UserID}
			return a.createAccessToken(user, refreshTokenID, newRefreshToken.TokenValue)
		}

		// A parallel request may have used this token while we waited for the lock.
		oldRefreshToken, now, err = a.refreshTokenRepo.GetRefreshToken(ctx, refreshToken)
		if err != nil {
			return nil, err
		}
	}

	return a.checkRefreshToken(ctx, oldRefreshToken, userIdentify, now)
}

func (a *AuthService) checkRefreshToken(
	ctx context.Context,
	oldRefreshToken *domain.AuthRefreshToken,
	userIdentify string,
	now time.Time,
) (*domain.Auth, error) {
	if !now.Before(oldRefreshToken.ExpiresAt) || oldRefreshToken.UserIdentifyString != userIdentify {
		if err := a.refreshTokenRepo.DeleteRefreshToken(ctx, oldRefreshToken); err != nil {
			return nil, err
		}
		return nil, domain.ErrInvalidRefreshToken
	}
	if oldRefreshToken.UsedAt == nil {
		return nil, domain.ErrInvalidRefreshToken
	}

	// Keep the original used_at so retries cannot extend the grace period.
	if now.Sub(*oldRefreshToken.UsedAt) <= a.refreshTokenGracePeriod {
		refreshTokenID, refreshToken, err := a.refreshTokenRepo.GetActiveRefreshToken(ctx, oldRefreshToken)
		if err != nil {
			return nil, err
		}

		user := &domain.Auth{ID: oldRefreshToken.UserID}
		return a.createAccessToken(user, refreshTokenID, refreshToken)
	}

	deleteCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()

	if err := a.refreshTokenRepo.DeleteUserRefreshTokens(deleteCtx, oldRefreshToken); err != nil {
		return nil, err
	}

	return nil, domain.ErrStolenRefreshToken
}

func validateUserIdentify(userIdentify string) error {
	if strings.TrimSpace(userIdentify) == "" || strings.ContainsRune(userIdentify, 0) ||
		!utf8.ValidString(userIdentify) || utf8.RuneCountInString(userIdentify) > 255 {
		return domain.ErrInvalidUserIdentify
	}

	return nil
}

func validateRefreshToken(refreshToken string) error {
	if strings.TrimSpace(refreshToken) == "" || len(refreshToken) > 255 || strings.ContainsRune(refreshToken, 0) {
		return domain.ErrInvalidRefreshToken
	}

	return nil
}

func validateLogin(login string) error {
	if strings.TrimSpace(login) == "" || len(login) > 20 {
		return domain.ErrInvalidLogin
	}

	return nil
}

func validatePassword(password string) error {
	if strings.TrimSpace(password) == "" || len(password) > 72 {
		return domain.ErrInvalidPassword
	}

	return nil
}

func (a *AuthService) DeleteUser(
	ctx context.Context,
	userID int64,
) error {
	if userID <= 0 {
		return domain.ErrInvalidAccessToken
	}

	return a.repo.DeleteUser(ctx, userID)
}
