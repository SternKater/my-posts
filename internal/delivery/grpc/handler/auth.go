package handler

import (
	"context"
	"errors"
	"log"

	"my-post/internal/domain"
	"my-post/pkg/auth"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type AuthServiceInterface interface {
	CreateUser(
		ctx context.Context,
		login, password, userIdentify string,
	) (*domain.Auth, error)

	LoginUser(
		ctx context.Context,
		login, password, userIdentify string,
	) (*domain.Auth, error)

	LogoutUser(
		ctx context.Context,
		userId int64,
		userIdentify string,
	) error

	NewTokenUser(
		ctx context.Context,
		refreshToken, userIdentify string,
	) (*domain.Auth, error)

	DeleteUser(ctx context.Context, userID int64) error
}

type AuthHandler struct {
	service AuthServiceInterface
	auth.UnimplementedAuthServiceServer
}

func NewAuthHandler(
	s AuthServiceInterface,
) *AuthHandler {
	return &AuthHandler{service: s}
}

func (a *AuthHandler) SignUp(
	ctx context.Context,
	req *auth.SignUpRequest,
) (*auth.SignUpResponse, error) {

	result, err := a.service.CreateUser(
		ctx,
		req.GetUserName(),
		req.GetUserPassword(),
		req.GetUserIdentifyString(),
	)

	if err != nil {
		switch {
		case errors.Is(err, domain.ErrInvalidLogin):
			return nil, status.Error(codes.InvalidArgument, domain.ErrInvalidLogin.Error())
		case errors.Is(err, domain.ErrUserAlreadyExists):
			return nil, status.Error(codes.AlreadyExists, domain.ErrUserAlreadyExists.Error())
		case errors.Is(err, domain.ErrInvalidCredentials):
			return nil, status.Error(codes.Unauthenticated, domain.ErrInvalidCredentials.Error())
		default:
			log.Printf("SignUp: %v", err)
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, status.FromContextError(ctxErr).Err()
			}
			return nil, status.Error(codes.Internal, domain.ErrInternal.Error())
		}
	}

	return &auth.SignUpResponse{
		AccessToken:  result.AccessToken,
		RefreshToken: result.RefreshToken,
	}, nil
}

func (a *AuthHandler) SignIn(
	ctx context.Context,
	req *auth.SignInRequest,
) (*auth.SignInResponse, error) {

	result, err := a.service.LoginUser(
		ctx,
		req.GetUserName(),
		req.GetUserPassword(),
		req.GetUserIdentifyString(),
	)
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrInvalidLogin):
			return nil, status.Error(codes.InvalidArgument, domain.ErrInvalidLogin.Error())
		case errors.Is(err, domain.ErrInvalidCredentials):
			return nil, status.Error(codes.Unauthenticated, "invalid login or password")
		default:
			log.Printf("SignIn: %v", err)
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, status.FromContextError(ctxErr).Err()
			}
			return nil, status.Error(codes.Internal, domain.ErrInternal.Error())
		}
	}

	return &auth.SignInResponse{
		AccessToken:  result.AccessToken,
		RefreshToken: result.RefreshToken,
	}, nil
}

func (a *AuthHandler) SignOut(
	context.Context,
	*auth.SignOutRequest,
) (*auth.SignOutResponse, error) {
	return nil, status.Error(
		codes.Unimplemented,
		"Mock sign out is not implemented",
	)
}

func (a *AuthHandler) AuthRefresh(
	context.Context,
	*auth.AuthRefreshRequest,
) (*auth.AuthRefreshResponse, error) {
	return nil, status.Error(
		codes.Unimplemented,
		"Mock refresh is not implemented",
	)
}

func (a *AuthHandler) DeleteUser(
	ctx context.Context,
	req *auth.DeleteUserRequest,
) (*auth.DeleteUserResponse, error) {
	userID, err := checkUserID(ctx)
	if err != nil {
		return nil, err
	}

	err = a.service.DeleteUser(ctx, userID)
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrInvalidAccessToken):
			return nil, status.Error(codes.Unauthenticated, domain.ErrInvalidAccessToken.Error())
		default:
			log.Printf("DeleteUser: %v", err)
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, status.FromContextError(ctxErr).Err()
			}
			return nil, status.Error(codes.Internal, domain.ErrInternal.Error())
		}
	}

	return &auth.DeleteUserResponse{}, nil
}
