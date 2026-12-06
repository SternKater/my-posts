package handler

import (
	"context"
	"strconv"

	"my-post/internal/domain"
	posts "my-post/pkg/post"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type PostServiceInterface interface {
	ListPosts(ctx context.Context, userID int64, page, size int32) ([]domain.Post, error)
	GetPost(ctx context.Context, userID, postID int64) (*domain.Post, error)
	CreatePost(ctx context.Context, userID int64, title, content string) (*domain.Post, error)
	UpdatePost(ctx context.Context, userID, postID int64, title, content string) (*domain.Post, error)
	DeletePost(ctx context.Context, userID, postID int64) error
}

type PostHandler struct {
	service PostServiceInterface
	posts.UnimplementedPostServiceServer
}

func NewPostHandler(s PostServiceInterface) *PostHandler {
	return &PostHandler{service: s}
}

func (h *PostHandler) ListPosts(
	ctx context.Context,
	req *posts.ListPostsRequest,
) (*posts.ListPostsResponse, error) {
	userID, err := checkUserID(ctx)
	if err != nil {
		return nil, err
	}

	result, err := h.service.ListPosts(
		ctx,
		userID,
		req.GetPage(),
		req.GetSize(),
	)
	if err != nil {
		return nil, err
	}

	items := make([]*posts.Post, 0, len(result))
	for i := range result {
		items = append(items, postToProto(&result[i]))
	}

	return &posts.ListPostsResponse{Posts: items}, nil
}

func (h *PostHandler) GetPost(
	ctx context.Context,
	req *posts.GetPostRequest,
) (*posts.GetPostResponse, error) {
	userID, err := checkUserID(ctx)
	if err != nil {
		return nil, err
	}

	result, err := h.service.GetPost(ctx, userID, req.GetPostId())
	if err != nil {
		return nil, err
	}

	return &posts.GetPostResponse{Post: postToProto(result)}, nil
}

func (h *PostHandler) CreatePost(
	ctx context.Context,
	req *posts.CreatePostRequest,
) (*posts.CreatePostResponse, error) {
	userID, err := checkUserID(ctx)
	if err != nil {
		return nil, err
	}

	result, err := h.service.CreatePost(
		ctx,
		userID,
		req.GetTitle(),
		req.GetContent(),
	)
	if err != nil {
		return nil, err
	}

	return &posts.CreatePostResponse{Post: postToProto(result)}, nil
}

func (h *PostHandler) UpdatePost(
	ctx context.Context,
	req *posts.UpdatePostRequest,
) (*posts.UpdatePostResponse, error) {
	userID, err := checkUserID(ctx)
	if err != nil {
		return nil, err
	}

	result, err := h.service.UpdatePost(
		ctx,
		userID,
		req.GetPostId(),
		req.GetTitle(),
		req.GetContent(),
	)
	if err != nil {
		return nil, err
	}

	return &posts.UpdatePostResponse{Post: postToProto(result)}, nil
}

func (h *PostHandler) DeletePost(
	ctx context.Context,
	req *posts.DeletePostRequest,
) (*posts.DeletePostResponse, error) {
	userID, err := checkUserID(ctx)
	if err != nil {
		return nil, err
	}

	if err := h.service.DeletePost(ctx, userID, req.GetPostId()); err != nil {
		return nil, err
	}

	return &posts.DeletePostResponse{}, nil
}

func checkUserID(ctx context.Context) (int64, error) {
	userID, ok := ctx.Value(domain.UserIDKey).(int64)
	if !ok || userID <= 0 {
		return 0, status.Error(codes.Unauthenticated, "Missing or invalid user ID")
	}
	return userID, nil
}

func postToProto(p *domain.Post) *posts.Post {
	return &posts.Post{
		Id:      p.ID,
		Title:   p.Title,
		Content: p.Content,
		UserId:  strconv.FormatInt(p.UserID, 10),
	}
}
