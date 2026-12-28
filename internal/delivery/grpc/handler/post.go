package handler

import (
	"context"
	"errors"
	"log"

	"my-post/internal/domain"
	posts "my-post/pkg/post"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type PostServiceInterface interface {
	ListPosts(ctx context.Context, userID int64, page, size int32) ([]domain.Post, error)
	GetPost(ctx context.Context, userID int64, postID string) (*domain.Post, error)
	CreatePost(ctx context.Context, userID int64, title, body string) (*domain.Post, error)
	UpdatePost(ctx context.Context, userID int64, postID string, title, body string) (*domain.Post, error)
	DeletePost(ctx context.Context, userID int64, postID string) error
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
		switch {
		case errors.Is(err, domain.ErrInvalidPagination):
			return nil, status.Error(codes.InvalidArgument, domain.ErrInvalidPagination.Error())
		default:
			log.Printf("ListPosts: %v", err)
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, status.FromContextError(ctxErr).Err()
			}
			return nil, status.Error(codes.Internal, domain.ErrInternal.Error())
		}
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
		switch {
		case errors.Is(err, domain.ErrPostNotFound):
			return nil, status.Error(codes.NotFound, domain.ErrPostNotFound.Error())
		default:
			log.Printf("GetPost: %v", err)
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, status.FromContextError(ctxErr).Err()
			}
			return nil, status.Error(codes.Internal, domain.ErrInternal.Error())
		}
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
		req.GetBody(),
	)
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrInvalidPost):
			return nil, status.Error(codes.InvalidArgument, domain.ErrInvalidPost.Error())
		case errors.Is(err, domain.ErrUserNotFound):
			return nil, status.Error(codes.NotFound, domain.ErrUserNotFound.Error())
		default:
			log.Printf("CreatePost: %v", err)
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, status.FromContextError(ctxErr).Err()
			}
			return nil, status.Error(codes.Internal, domain.ErrInternal.Error())
		}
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
		req.GetBody(),
	)
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrInvalidPostID):
			return nil, status.Error(codes.InvalidArgument, domain.ErrInvalidPostID.Error())
		case errors.Is(err, domain.ErrInvalidPost):
			return nil, status.Error(codes.InvalidArgument, domain.ErrInvalidPost.Error())
		case errors.Is(err, domain.ErrPostNotFound):
			return nil, status.Error(codes.NotFound, domain.ErrPostNotFound.Error())
		case errors.Is(err, domain.ErrPostForbidden):
			return nil, status.Error(codes.PermissionDenied, domain.ErrPostForbidden.Error())
		default:
			log.Printf("UpdatePost: %v", err)
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, status.FromContextError(ctxErr).Err()
			}
			return nil, status.Error(codes.Internal, domain.ErrInternal.Error())
		}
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
		switch {
		case errors.Is(err, domain.ErrInvalidPostID):
			return nil, status.Error(codes.InvalidArgument, domain.ErrInvalidPostID.Error())
		case errors.Is(err, domain.ErrPostNotFound):
			return nil, status.Error(codes.NotFound, domain.ErrPostNotFound.Error())
		case errors.Is(err, domain.ErrPostForbidden):
			return nil, status.Error(codes.PermissionDenied, domain.ErrPostForbidden.Error())
		default:
			log.Printf("DeletePost: %v", err)
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, status.FromContextError(ctxErr).Err()
			}
			return nil, status.Error(codes.Internal, domain.ErrInternal.Error())
		}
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
		Id:        p.ID,
		AuthorId:  p.AuthorID,
		Title:     p.Title,
		Body:      p.Body,
		CreatedAt: timestamppb.New(p.CreatedAt),
		UpdatedAt: timestamppb.New(p.UpdatedAt),
	}
}
