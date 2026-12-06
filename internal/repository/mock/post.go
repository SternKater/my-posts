package mock

import (
	"context"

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
			ID:      1,
			Title:   "Первый пост",
			Content: "Содержимое первого поста",
			UserID:  1,
		},
		{
			ID:      2,
			Title:   "Второй пост",
			Content: "Содержимое второго поста",
			UserID:  1,
		},
	}, nil
}

func (r *MockPostRepository) GetPost(
	ctx context.Context,
	postID int64,
) (*domain.Post, error) {
	return &domain.Post{
		ID:      1,
		Title:   "Первый пост",
		Content: "Содержимое первого поста",
		UserID:  1,
	}, nil
}

func (r *MockPostRepository) CreatePost(
	ctx context.Context,
	userID int64,
	title, content string,
) (*domain.Post, error) {
	return &domain.Post{
		ID:      3,
		Title:   "Созданный пост",
		Content: "Содержимое созданного поста",
		UserID:  userID,
	}, nil
}

func (r *MockPostRepository) UpdatePost(
	ctx context.Context,
	userID, postID int64,
	title, content string,
) (*domain.Post, error) {
	return &domain.Post{
		ID:      1,
		Title:   "Обновленный пост",
		Content: "Содержимое обновленного поста",
		UserID:  1,
	}, nil
}

func (r *MockPostRepository) DeletePost(
	ctx context.Context,
	userID, postID int64,
) error {
	return nil
}
