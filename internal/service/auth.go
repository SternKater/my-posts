package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"my-post/internal/domain"

	"golang.org/x/crypto/bcrypt"
)

type AuthRepositoryInterface interface {
	CreateUser(ctx context.Context, login, password, userIdentify string) (*domain.Auth, error)
	LoginUser(ctx context.Context, login, password, userIdentify string) (*domain.Auth, error)
	SaveRefreshToken(ctx context.Context, token domain.AuthRefreshToken) error
	LogoutUser(ctx context.Context, userId int64, userIdentify string) error
	NewTokenUser(ctx context.Context, refreshToken, userIdentify string) (*domain.Auth, error)
	DeleteUser(ctx context.Context, userID int64) error
}

type AuthTokenInterface interface {
	GenerateRefreshToken() string
	JWTByUserID(id int64) (string, error)
}

type AuthService struct {
	repo            AuthRepositoryInterface
	tkMgr           AuthTokenInterface
	refreshTokenTTL time.Duration
	bcryptCost      int
}

func NewAuthService(r AuthRepositoryInterface, t AuthTokenInterface, refreshTokenTTL time.Duration, bcryptCost int) *AuthService {
	return &AuthService{
		repo:            r,
		tkMgr:           t,
		refreshTokenTTL: refreshTokenTTL,
		bcryptCost:      bcryptCost,
	}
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
	accessToken, err := a.tkMgr.JWTByUserID(user.ID)
	if err != nil {
		return nil, err
	}

	refreshToken := a.tkMgr.GenerateRefreshToken()

	err = a.repo.SaveRefreshToken(
		ctx,
		domain.AuthRefreshToken{
			UserID:             user.ID,
			TokenValue:         refreshToken,
			UserIdentifyString: userIdentify,
			ExpiresAt:          time.Now().Add(a.refreshTokenTTL),
		},
	)
	if err != nil {
		return nil, err
	}

	user.AccessToken = accessToken
	user.RefreshToken = refreshToken

	return user, nil
}

func (a *AuthService) LogoutUser(
	ctx context.Context,
	userId int64,
	userIdentify string,
) error {
	return a.repo.LogoutUser(ctx, userId, userIdentify)
}

func (a *AuthService) NewTokenUser(
	ctx context.Context,
	refreshToken, userIdentify string,
) (*domain.Auth, error) {
	return a.repo.NewTokenUser(ctx, refreshToken, userIdentify)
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
