package domain

import (
	"errors"
)

var (
	ErrUserNotFound        = errors.New("user not found in database")
	ErrInvalidCredentials  = errors.New("invalid login or password")
	ErrUserAlreadyExists   = errors.New("user with this login already exists")
	ErrTokenExpired        = errors.New("session token has expired")
	ErrInvalidAccessToken  = errors.New("Auth token is corrupted or invalid")
	ErrInvalidRefreshToken = errors.New("Refresh token is expired or invalid")
	ErrStolenRefreshToken  = errors.New("Get your hands off my token!")
	ErrInternal            = errors.New("internal server error")
	ErrPostNotFound        = errors.New("post not found")
	ErrPostForbidden       = errors.New("only the author can change this post")
	ErrInvalidPost         = errors.New("title and content are required")
	ErrInvalidPostID       = errors.New("post id must be positive")
	ErrInvalidPagination   = errors.New(
		"page must be non-negative; size must be between 0 and 100",
	)
	ErrJWTSecretRequired = errors.New(
		"JWT_SECRET environment variable is required and cannot be empty",
	)
)
