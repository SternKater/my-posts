package handler_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"my-post/internal/delivery/grpc/handler"
	"my-post/internal/domain"
	posts "my-post/pkg/post"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type postHandlerService struct {
	t      *testing.T
	ctx    context.Context
	userID int64
	calls  int
	list   func(int32, int32) ([]domain.Post, error)
	get    func(string) (*domain.Post, error)
	create func(string, string) (*domain.Post, error)
	update func(string, string, string) (*domain.Post, error)
	delete func(string) error
}

var _ handler.PostServiceInterface = (*postHandlerService)(nil)

func postHandlerSetup(t *testing.T, id int64) (*handler.PostHandler, *postHandlerService) {
	t.Helper()
	s := &postHandlerService{
		t:      t,
		ctx:    context.WithValue(context.Background(), domain.UserIDKey, id),
		userID: id,
	}
	t.Cleanup(func() {
		if s.calls != 1 {
			t.Errorf("got %d service calls, want 1", s.calls)
		}
	})
	return handler.NewPostHandler(s), s
}

func (s *postHandlerService) check(ctx context.Context, id int64, method string, expected bool) {
	s.t.Helper()
	s.calls++
	if !expected {
		s.t.Fatalf("unexpected %s call", method)
	}
	if ctx != s.ctx {
		s.t.Errorf("%s: request context not forwarded", method)
	}
	if id != s.userID {
		s.t.Errorf("got userID %d, want %d", id, s.userID)
	}
}

func (s *postHandlerService) ListPosts(ctx context.Context, uid int64, page, size int32) ([]domain.Post, error) {
	s.check(ctx, uid, "ListPosts", s.list != nil)
	return s.list(page, size)
}

func (s *postHandlerService) GetPost(ctx context.Context, uid int64, id string) (*domain.Post, error) {
	s.check(ctx, uid, "GetPost", s.get != nil)
	return s.get(id)
}

func (s *postHandlerService) CreatePost(ctx context.Context, uid int64, title, body string) (*domain.Post, error) {
	s.check(ctx, uid, "CreatePost", s.create != nil)
	return s.create(title, body)
}

func (s *postHandlerService) UpdatePost(ctx context.Context, uid int64, id, title, body string) (*domain.Post, error) {
	s.check(ctx, uid, "UpdatePost", s.update != nil)
	return s.update(id, title, body)
}

func (s *postHandlerService) DeletePost(ctx context.Context, uid int64, id string) error {
	s.check(ctx, uid, "DeletePost", s.delete != nil)
	return s.delete(id)
}

func postHandlerPost() domain.Post {
	return domain.Post{
		ID:        "p1",
		AuthorID:  42,
		Title:     "Заголовок",
		Body:      "Текст",
		CreatedAt: time.Unix(1700000000, 123456789),
		UpdatedAt: time.Unix(1700000123, 987654321),
	}
}

func postHandlerCheckPost(t *testing.T, got *posts.Post, p domain.Post) {
	t.Helper()
	want := &posts.Post{
		Id:        p.ID,
		AuthorId:  p.AuthorID,
		Title:     p.Title,
		Body:      p.Body,
		CreatedAt: &timestamppb.Timestamp{Seconds: p.CreatedAt.Unix(), Nanos: int32(p.CreatedAt.Nanosecond())},
		UpdatedAt: &timestamppb.Timestamp{Seconds: p.UpdatedAt.Unix(), Nanos: int32(p.UpdatedAt.Nanosecond())},
	}
	if !proto.Equal(got, want) {
		t.Errorf("got post %v, want %v", got, want)
	}
}

func TestPostHandlerListPosts_Success(t *testing.T) {
	second := domain.Post{
		ID:        "p2",
		AuthorID:  73,
		Title:     "Второй",
		Body:      "Другой текст",
		CreatedAt: time.Unix(1800000000, 1),
		UpdatedAt: time.Unix(1800000001, 2),
	}
	tests := []struct {
		name string
		want []domain.Post
	}{
		{
			name: "порядок и поля двух постов",
			want: []domain.Post{postHandlerPost(), second},
		},
		{
			name: "пустая страница",
			want: nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, s := postHandlerSetup(t, 1)
			s.list = func(page, size int32) ([]domain.Post, error) {
				if page != 2 || size != 10 {
					t.Errorf("got page/size %d/%d, want 2/10", page, size)
				}
				return append([]domain.Post(nil), tt.want...), nil
			}

			got, err := h.ListPosts(s.ctx, &posts.ListPostsRequest{Page: 2, Size: 10})
			if err != nil {
				t.Fatal(err)
			}
			if got == nil {
				t.Fatal("nil ListPosts response")
			}
			if len(got.Posts) != len(tt.want) {
				t.Fatalf("got %d posts, want %d", len(got.Posts), len(tt.want))
			}
			for i, p := range tt.want {
				postHandlerCheckPost(t, got.Posts[i], p)
			}
		})
	}
}

func TestPostHandlerGetPost_Success(t *testing.T) {
	h, s := postHandlerSetup(t, 1<<33)
	s.get = func(id string) (*domain.Post, error) {
		if id != "p1" {
			t.Errorf("got id %q, want p1", id)
		}
		p := postHandlerPost()
		return &p, nil
	}

	got, err := h.GetPost(s.ctx, &posts.GetPostRequest{PostId: "p1"})
	if err != nil {
		t.Fatal(err)
	}
	postHandlerCheckPost(t, got.GetPost(), postHandlerPost())
}

func TestPostHandlerCreatePost_Success(t *testing.T) {
	h, s := postHandlerSetup(t, 42)
	s.create = func(title, body string) (*domain.Post, error) {
		if title != " Заголовок " || body != " Текст " {
			t.Errorf("unexpected title/body %q/%q", title, body)
		}
		p := postHandlerPost()
		return &p, nil
	}

	got, err := h.CreatePost(s.ctx, &posts.CreatePostRequest{
		Title: " Заголовок ",
		Body:  " Текст ",
	})
	if err != nil {
		t.Fatal(err)
	}
	postHandlerCheckPost(t, got.GetPost(), postHandlerPost())
}

func TestPostHandlerUpdatePost_Success(t *testing.T) {
	h, s := postHandlerSetup(t, 42)
	s.update = func(id, title, body string) (*domain.Post, error) {
		if id != "p1" || title != "Заголовок" || body != "Текст" {
			t.Errorf("unexpected update %q/%q/%q", id, title, body)
		}
		p := postHandlerPost()
		return &p, nil
	}

	got, err := h.UpdatePost(s.ctx, &posts.UpdatePostRequest{
		PostId: "p1",
		Title:  "Заголовок",
		Body:   "Текст",
	})
	if err != nil {
		t.Fatal(err)
	}
	postHandlerCheckPost(t, got.GetPost(), postHandlerPost())
}

func TestPostHandlerDeletePost_Success(t *testing.T) {
	h, s := postHandlerSetup(t, 17)
	s.delete = func(id string) error {
		if id != "p2" {
			t.Errorf("got id %q, want p2", id)
		}
		return nil
	}

	got, err := h.DeletePost(s.ctx, &posts.DeletePostRequest{PostId: "p2"})
	if err != nil {
		t.Fatal(err)
	}
	if got == nil {
		t.Fatal("nil DeletePost response")
	}
}

func postHandlerCheckUnauthenticated[T any](t *testing.T, method string, got *T, err error) {
	t.Helper()
	if status.Code(err) != codes.Unauthenticated {
		t.Errorf("%s: got %v, want Unauthenticated", method, err)
	}
	if got != nil {
		t.Errorf("%s: got response %v, want nil", method, got)
	}
}

func TestPostHandler_UserIDValidation(t *testing.T) {
	tests := []struct {
		name string
		id   any
	}{
		{
			name: "нет ключа",
		},
		{
			name: "неверный тип",
			id:   int(1),
		},
		{
			name: "ноль",
			id:   int64(0),
		},
		{
			name: "отрицательный",
			id:   int64(-1),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			if tt.id != nil {
				ctx = context.WithValue(ctx, domain.UserIDKey, tt.id)
			}
			h := handler.NewPostHandler(&postHandlerService{t: t})

			list, err := h.ListPosts(ctx, &posts.ListPostsRequest{Page: 1, Size: 10})
			postHandlerCheckUnauthenticated(t, "ListPosts", list, err)

			get, err := h.GetPost(ctx, &posts.GetPostRequest{PostId: "p1"})
			postHandlerCheckUnauthenticated(t, "GetPost", get, err)

			create, err := h.CreatePost(ctx, &posts.CreatePostRequest{Title: "A", Body: "B"})
			postHandlerCheckUnauthenticated(t, "CreatePost", create, err)

			update, err := h.UpdatePost(ctx, &posts.UpdatePostRequest{PostId: "p1", Title: "A", Body: "B"})
			postHandlerCheckUnauthenticated(t, "UpdatePost", update, err)

			del, err := h.DeletePost(ctx, &posts.DeletePostRequest{PostId: "p1"})
			postHandlerCheckUnauthenticated(t, "DeletePost", del, err)
		})
	}
}

func postHandlerCheckServiceError[T any](t *testing.T, got *T, err error, wantCode codes.Code, wantMsg string) {
	t.Helper()
	if got != nil {
		t.Errorf("got response %v, want nil", got)
	}
	if status.Code(err) != wantCode {
		t.Fatalf("got %v, want code %v", err, wantCode)
	}
	if msg := status.Convert(err).Message(); msg != wantMsg {
		t.Errorf("got message %q, want %q", msg, wantMsg)
	}
}

func TestPostHandlerListPosts_ServiceError(t *testing.T) {
	h, s := postHandlerSetup(t, 7)
	s.list = func(page, size int32) ([]domain.Post, error) {
		if page != -1 || size != 10 {
			t.Errorf("got page/size %d/%d, want -1/10", page, size)
		}
		return nil, fmt.Errorf("list: %w", domain.ErrInvalidPagination)
	}

	got, err := h.ListPosts(s.ctx, &posts.ListPostsRequest{Page: -1, Size: 10})
	postHandlerCheckServiceError(t, got, err, codes.InvalidArgument, domain.ErrInvalidPagination.Error())
}

func TestPostHandlerGetPost_ServiceError(t *testing.T) {
	h, s := postHandlerSetup(t, 7)
	s.get = func(id string) (*domain.Post, error) {
		if id != "missing" {
			t.Errorf("got id %q, want missing", id)
		}
		return nil, fmt.Errorf("get: %w", domain.ErrPostNotFound)
	}

	got, err := h.GetPost(s.ctx, &posts.GetPostRequest{PostId: "missing"})
	postHandlerCheckServiceError(t, got, err, codes.NotFound, domain.ErrPostNotFound.Error())
}

func TestPostHandlerCreatePost_ServiceError(t *testing.T) {
	h, s := postHandlerSetup(t, 7)
	s.create = func(title, body string) (*domain.Post, error) {
		if title != " " || body != "B" {
			t.Errorf("unexpected title/body %q/%q", title, body)
		}
		return nil, domain.ErrInvalidPost
	}

	got, err := h.CreatePost(s.ctx, &posts.CreatePostRequest{Title: " ", Body: "B"})
	postHandlerCheckServiceError(t, got, err, codes.InvalidArgument, domain.ErrInvalidPost.Error())
}

func TestPostHandlerUpdatePost_ServiceError(t *testing.T) {
	h, s := postHandlerSetup(t, 7)
	s.update = func(id, title, body string) (*domain.Post, error) {
		if id != "p1" || title != "A" || body != "B" {
			t.Errorf("unexpected update %q/%q/%q", id, title, body)
		}
		return nil, domain.ErrPostForbidden
	}

	got, err := h.UpdatePost(s.ctx, &posts.UpdatePostRequest{PostId: "p1", Title: "A", Body: "B"})
	postHandlerCheckServiceError(t, got, err, codes.PermissionDenied, domain.ErrPostForbidden.Error())
}

func TestPostHandlerDeletePost_ServiceError(t *testing.T) {
	tests := []struct {
		name       string
		serviceErr error
		wantCode   codes.Code
		wantMsg    string
	}{
		{
			name:       "нет прав",
			serviceErr: fmt.Errorf("delete: %w", domain.ErrPostForbidden),
			wantCode:   codes.PermissionDenied,
			wantMsg:    domain.ErrPostForbidden.Error(),
		},
		{
			name:       "скрывает статус зависимости",
			serviceErr: status.Error(codes.PermissionDenied, "forbidden"),
			wantCode:   codes.Internal,
			wantMsg:    domain.ErrInternal.Error(),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, s := postHandlerSetup(t, 7)
			s.delete = func(id string) error {
				if id != "p1" {
					t.Errorf("got id %q, want p1", id)
				}
				return tt.serviceErr
			}

			got, err := h.DeletePost(s.ctx, &posts.DeletePostRequest{PostId: "p1"})
			postHandlerCheckServiceError(t, got, err, tt.wantCode, tt.wantMsg)
		})
	}
}
