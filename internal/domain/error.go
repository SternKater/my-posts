package domain

import (
	"errors"
)

var (
	ErrUserNotFound        = errors.New("user does not exist")
	ErrInvalidLogin        = errors.New("invalid login")
	ErrInvalidCredentials  = errors.New("login and password do not match any entities")
	ErrUserAlreadyExists   = errors.New("login is unavailable")
	ErrTokenExpired        = errors.New("unauthenticated")
	ErrInvalidAccessToken  = errors.New("unauthenticated")
	ErrInvalidRefreshToken = errors.New("unauthenticated")
	ErrStolenRefreshToken  = errors.New("unauthenticated")
	ErrInternal            = errors.New("internal server error")
	ErrPostNotFound        = errors.New("post not found")
	ErrPostForbidden       = errors.New("permission denied")
	ErrInvalidPost         = errors.New("invalid post")
	ErrInvalidPostID       = errors.New("invalid post id")
	ErrInvalidPagination   = errors.New("invalid pagination")
	ErrInvalidPassword     = errors.New("invalid password")
	ErrInvalidUserIdentify = errors.New("invalid client identifier")
	ErrStopListUnavailable = errors.New("token stop-list unavailable")

	ErrJWTSecretRequired = errors.New(
		"JWT_SECRET environment variable is required and cannot be empty",
	)
)
