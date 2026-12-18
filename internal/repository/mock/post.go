package mock

import (
	"context"
	"time"

	"my-post/internal/domain"
)

type MockPostRepository struct{}

func NewMockPostRepository() *MockPostRepository {
	return &MockPostRepository{}
}

func (r *MockPostRepository) ListPosts(
	ctx context.Context,
	offset int64,
	limit int32,
) ([]domain.Post, error) {
	return []domain.Post{
		{
			ID:        "550e8400-e29b-41d4-a716-446655440001",
			Title:     "Первый пост",
			Body:      "Содержимое первого поста",
			AuthorID:  1,
			CreatedAt: time.Now(),
			UpdatedAt: time.Now(),
		},
		{
			ID:        "550e8400-e29b-41d4-a716-446655440002",
			Title:     "Второй пост",
			Body:      "Содержимое второго поста",
			AuthorID:  1,
			CreatedAt: time.Now(),
			UpdatedAt: time.Now(),
		},
	}, nil
}

func (r *MockPostRepository) GetPost(
	ctx context.Context,
	postID string,
) (*domain.Post, error) {
	return &domain.Post{
		ID:        "550e8400-e29b-41d4-a716-446655440001",
		Title:     "Первый пост",
		Body:      "Содержимое первого поста",
		AuthorID:  1,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}, nil
}

func (r *MockPostRepository) CreatePost(
	ctx context.Context,
	userID int64,
	title, body string,
) (*domain.Post, error) {
	return &domain.Post{
		ID:        "550e8400-e29b-41d4-a716-446655440003",
		Title:     "Созданный пост",
		Body:      "Содержимое созданного поста",
		AuthorID:  userID,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}, nil
}

func (r *MockPostRepository) UpdatePost(
	ctx context.Context,
	userID int64,
	postID string,
	title, body string,
) (*domain.Post, error) {
	return &domain.Post{
		ID:        "550e8400-e29b-41d4-a716-446655440001",
		Title:     "Обновленный пост",
		Body:      "Содержимое обновленного поста",
		AuthorID:  1,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}, nil
}

func (r *MockPostRepository) DeletePost(
	ctx context.Context,
	userID int64,
	postID string,
) error {
	return nil
}
