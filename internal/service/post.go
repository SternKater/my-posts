package service

import (
	"context"
	"strings"

	"my-post/internal/domain"
)

type PostRepositoryInterface interface {
	ListPosts(
		ctx context.Context,
		offset int64,
		limit int32,
	) ([]domain.Post, error)

	GetPost(
		ctx context.Context,
		postID int64,
	) (*domain.Post, error)

	CreatePost(
		ctx context.Context,
		userID int64,
		title, content string,
	) (*domain.Post, error)

	UpdatePost(
		ctx context.Context,
		userID, postID int64,
		title, content string,
	) (*domain.Post, error)

	DeletePost(
		ctx context.Context,
		userID, postID int64,
	) error
}

type PostService struct {
	repo            PostRepositoryInterface
	defaultPageSize int32
	maxPageSize     int32
}

func NewPostService(r PostRepositoryInterface, defaultPageSize int32, maxPageSize int32) *PostService {
	return &PostService{
		repo:            r,
		defaultPageSize: defaultPageSize,
		maxPageSize:     maxPageSize,
	}
}

func (s *PostService) ListPosts(
	ctx context.Context,
	userID int64,
	page, size int32,
) ([]domain.Post, error) {
	if userID <= 0 {
		return nil, domain.ErrInvalidAccessToken
	}

	if page < 0 || size < 0 || size > s.maxPageSize {
		return nil, domain.ErrInvalidPagination
	}

	if size == 0 {
		size = s.defaultPageSize
	}

	offset := (int64(page) - 1) * int64(size)

	return s.repo.ListPosts(ctx, offset, size)
}

func (s *PostService) GetPost(
	ctx context.Context,
	userID, postID int64,
) (*domain.Post, error) {
	if userID <= 0 {
		return nil, domain.ErrInvalidAccessToken
	}

	if postID <= 0 {
		return nil, domain.ErrInvalidPostID
	}

	return s.repo.GetPost(ctx, postID)
}

func (s *PostService) CreatePost(
	ctx context.Context,
	userID int64,
	title, content string,
) (*domain.Post, error) {
	if userID <= 0 {
		return nil, domain.ErrInvalidAccessToken
	}

	title = strings.TrimSpace(title)

	if title == "" || strings.TrimSpace(content) == "" {
		return nil, domain.ErrInvalidPost
	}

	return s.repo.CreatePost(ctx, userID, title, content)
}

func (s *PostService) UpdatePost(
	ctx context.Context,
	userID, postID int64,
	title, content string,
) (*domain.Post, error) {
	if userID <= 0 {
		return nil, domain.ErrInvalidAccessToken
	}

	if postID <= 0 {
		return nil, domain.ErrInvalidPostID
	}

	title = strings.TrimSpace(title)

	if title == "" || strings.TrimSpace(content) == "" {
		return nil, domain.ErrInvalidPost
	}

	return s.repo.UpdatePost(
		ctx,
		userID,
		postID,
		title,
		content,
	)
}

func (s *PostService) DeletePost(
	ctx context.Context,
	userID, postID int64,
) error {
	if userID <= 0 {
		return domain.ErrInvalidAccessToken
	}

	if postID <= 0 {
		return domain.ErrInvalidPostID
	}

	return s.repo.DeletePost(ctx, userID, postID)
}
