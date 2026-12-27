package service_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"my-post/internal/domain"
	"my-post/internal/service"
)

type postSvcRepo struct {
	t      *testing.T
	calls  int
	list   func(context.Context, int64, int32) ([]domain.Post, error)
	get    func(context.Context, string) (*domain.Post, error)
	create func(context.Context, int64, string, string) (*domain.Post, error)
	update func(context.Context, int64, string, string, string) (*domain.Post, error)
	delete func(context.Context, int64, string) error
}

var _ service.PostRepositoryInterface = (*postSvcRepo)(nil)

func postSvcSetup(t *testing.T, wantCalls int) (*service.PostService, *postSvcRepo) {
	t.Helper()
	r := &postSvcRepo{t: t}
	t.Cleanup(func() {
		if r.calls != wantCalls {
			t.Errorf("repository calls = %d, want %d", r.calls, wantCalls)
		}
	})
	return service.NewPostService(r, 10, 50), r
}

func (r *postSvcRepo) ListPosts(ctx context.Context, offset int64, limit int32) ([]domain.Post, error) {
	r.calls++
	if r.list == nil {
		r.t.Fatal("unexpected ListPosts")
	}
	return r.list(ctx, offset, limit)
}

func (r *postSvcRepo) GetPost(ctx context.Context, id string) (*domain.Post, error) {
	r.calls++
	if r.get == nil {
		r.t.Fatal("unexpected GetPost")
	}
	return r.get(ctx, id)
}

func (r *postSvcRepo) CreatePost(ctx context.Context, uid int64, title, body string) (*domain.Post, error) {
	r.calls++
	if r.create == nil {
		r.t.Fatal("unexpected CreatePost")
	}
	return r.create(ctx, uid, title, body)
}

func (r *postSvcRepo) UpdatePost(ctx context.Context, uid int64, id, title, body string) (*domain.Post, error) {
	r.calls++
	if r.update == nil {
		r.t.Fatal("unexpected UpdatePost")
	}
	return r.update(ctx, uid, id, title, body)
}

func (r *postSvcRepo) DeletePost(ctx context.Context, uid int64, id string) error {
	r.calls++
	if r.delete == nil {
		r.t.Fatal("unexpected DeletePost")
	}
	return r.delete(ctx, uid, id)
}

func postSvcCheckError(t *testing.T, err, want error) {
	t.Helper()
	if want == nil {
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	} else if !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
}

func postSvcCheckPost(t *testing.T, got *domain.Post, err error, want *domain.Post, wantErr error) {
	t.Helper()
	postSvcCheckError(t, err, wantErr)
	if want == nil {
		if got != nil {
			t.Errorf("post = %+v, want nil", got)
		}
		return
	}
	if got == nil || *got != *want {
		t.Errorf("post = %+v, want %+v", got, want)
	}
}

func TestPostServiceListPosts_Validation(t *testing.T) {
	tests := []struct {
		name       string
		uid        int64
		page, size int32
		wantErr    error
	}{
		{name: "нулевой пользователь", uid: 0, page: 1, size: 5, wantErr: domain.ErrInvalidAccessToken},
		{name: "отрицательный пользователь", uid: -1, page: 1, size: 5, wantErr: domain.ErrInvalidAccessToken},
		{name: "отрицательная страница", uid: 7, page: -1, size: 5, wantErr: domain.ErrInvalidPagination},
		{name: "отрицательный размер", uid: 7, page: 1, size: -1, wantErr: domain.ErrInvalidPagination},
		{name: "выше максимума", uid: 7, page: 1, size: 51, wantErr: domain.ErrInvalidPagination},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, _ := postSvcSetup(t, 0)
			got, err := s.ListPosts(t.Context(), tt.uid, tt.page, tt.size)
			postSvcCheckError(t, err, tt.wantErr)
			if got != nil {
				t.Errorf("posts = %v, want nil", got)
			}
		})
	}
}

func TestPostServiceListPosts_Pagination(t *testing.T) {
	tests := []struct {
		name       string
		page, size int32
		wantOffset int64
		wantLimit  int32
	}{
		{name: "первая страница", page: 1, size: 2, wantOffset: 0, wantLimit: 2},
		{name: "размер по умолчанию", page: 3, size: 0, wantOffset: 20, wantLimit: 10},
		{name: "максимум", page: 4, size: 50, wantOffset: 150, wantLimit: 50},
		{name: "смещение больше int32", page: 100000001, size: 30, wantOffset: 3000000000, wantLimit: 30},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, r := postSvcSetup(t, 1)
			ctx := t.Context()
			want := []domain.Post{{ID: "b", Title: "B"}, {ID: "a", Title: "A"}}
			r.list = func(c context.Context, offset int64, limit int32) ([]domain.Post, error) {
				if c != ctx {
					t.Error("wrong context")
				}
				if offset != tt.wantOffset || limit != tt.wantLimit {
					t.Errorf("offset, limit = %d, %d, want %d, %d", offset, limit, tt.wantOffset, tt.wantLimit)
				}
				return slices.Clone(want), nil
			}

			got, err := s.ListPosts(ctx, 7, tt.page, tt.size)
			postSvcCheckError(t, err, nil)
			if !slices.Equal(got, want) {
				t.Errorf("posts = %+v, want %+v", got, want)
			}
		})
	}
}

func TestPostServiceListPosts_RepositoryError(t *testing.T) {
	s, r := postSvcSetup(t, 1)
	ctx := t.Context()
	wantErr := errors.New("list failed")
	r.list = func(c context.Context, offset int64, limit int32) ([]domain.Post, error) {
		if c != ctx || offset != 1 || limit != 1 {
			t.Fatalf("unexpected ListPosts(%v, %d, %d)", c, offset, limit)
		}
		return nil, wantErr
	}

	got, err := s.ListPosts(ctx, 7, 2, 1)
	postSvcCheckError(t, err, wantErr)
	if got != nil {
		t.Errorf("posts = %v, want nil", got)
	}
}

func TestPostServiceGetPost_Validation(t *testing.T) {
	tests := []struct {
		name string
		uid  int64
	}{
		{name: "нулевой пользователь", uid: 0},
		{name: "отрицательный пользователь", uid: -1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, _ := postSvcSetup(t, 0)
			got, err := s.GetPost(t.Context(), tt.uid, "p1")
			postSvcCheckPost(t, got, err, nil, domain.ErrInvalidAccessToken)
		})
	}
}

func TestPostServiceGetPost_RepositoryResult(t *testing.T) {
	tests := []struct {
		name    string
		want    *domain.Post
		wantErr error
	}{
		{name: "найден", want: &domain.Post{ID: "p1", AuthorID: 8, Title: "T", Body: "B"}},
		{name: "не найден", wantErr: domain.ErrPostNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, r := postSvcSetup(t, 1)
			ctx := t.Context()
			r.get = func(c context.Context, id string) (*domain.Post, error) {
				if c != ctx || id != "p1" {
					t.Fatalf("unexpected GetPost(%v, %q)", c, id)
				}
				if tt.wantErr != nil {
					return nil, tt.wantErr
				}
				post := *tt.want
				return &post, nil
			}

			got, err := s.GetPost(ctx, 7, "p1")
			postSvcCheckPost(t, got, err, tt.want, tt.wantErr)
		})
	}
}

func TestPostServiceGetPost_CanceledContext(t *testing.T) {
	s, r := postSvcSetup(t, 1)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	r.get = func(c context.Context, id string) (*domain.Post, error) {
		if c != ctx || id != "p1" {
			t.Fatalf("unexpected GetPost(%v, %q)", c, id)
		}
		return nil, c.Err()
	}

	got, err := s.GetPost(ctx, 7, "p1")
	postSvcCheckPost(t, got, err, nil, context.Canceled)
}

func TestPostServiceCreatePost_Validation(t *testing.T) {
	tests := []struct {
		name        string
		uid         int64
		title, body string
		wantErr     error
	}{
		{name: "нулевой пользователь", uid: 0, title: "T", body: "B", wantErr: domain.ErrInvalidAccessToken},
		{name: "отрицательный пользователь", uid: -1, title: "T", body: "B", wantErr: domain.ErrInvalidAccessToken},
		{name: "пустой заголовок", uid: 7, title: "", body: "B", wantErr: domain.ErrInvalidPost},
		{name: "пробельный заголовок", uid: 7, title: " \t", body: "B", wantErr: domain.ErrInvalidPost},
		{name: "пустой текст", uid: 7, title: "T", body: "", wantErr: domain.ErrInvalidPost},
		{name: "пробельный текст", uid: 7, title: "T", body: "\n ", wantErr: domain.ErrInvalidPost},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, _ := postSvcSetup(t, 0)
			got, err := s.CreatePost(t.Context(), tt.uid, tt.title, tt.body)
			postSvcCheckPost(t, got, err, nil, tt.wantErr)
		})
	}
}

func TestPostServiceCreatePost_RepositoryResult(t *testing.T) {
	tests := []struct {
		name    string
		want    *domain.Post
		wantErr error
	}{
		{name: "создан", want: &domain.Post{ID: "new", AuthorID: 7, Title: "T", Body: " B\n"}},
		{name: "сбой записи", wantErr: errors.New("create failed")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, r := postSvcSetup(t, 1)
			ctx := t.Context()
			r.create = func(c context.Context, uid int64, title, body string) (*domain.Post, error) {
				if c != ctx || uid != 7 {
					t.Fatalf("unexpected context or user: %v, %d", c, uid)
				}
				if title != "T" || body != " B\n" {
					t.Errorf("title, body = %q, %q, want %q, %q", title, body, "T", " B\n")
				}
				if tt.wantErr != nil {
					return nil, tt.wantErr
				}
				post := *tt.want
				return &post, nil
			}

			got, err := s.CreatePost(ctx, 7, "\tT ", " B\n")
			postSvcCheckPost(t, got, err, tt.want, tt.wantErr)
		})
	}
}

func TestPostServiceUpdatePost_Validation(t *testing.T) {
	tests := []struct {
		name            string
		uid             int64
		id, title, body string
		wantErr         error
	}{
		{name: "нулевой пользователь", uid: 0, id: "p1", title: "T", body: "B", wantErr: domain.ErrInvalidAccessToken},
		{name: "отрицательный пользователь", uid: -1, id: "p1", title: "T", body: "B", wantErr: domain.ErrInvalidAccessToken},
		{name: "пустой ID", uid: 7, id: "", title: "T", body: "B", wantErr: domain.ErrInvalidPostID},
		{name: "пробельный ID", uid: 7, id: " \t", title: "T", body: "B", wantErr: domain.ErrInvalidPostID},
		{name: "пустой заголовок", uid: 7, id: "p1", title: "", body: "B", wantErr: domain.ErrInvalidPost},
		{name: "пробельный заголовок", uid: 7, id: "p1", title: " \t", body: "B", wantErr: domain.ErrInvalidPost},
		{name: "пустой текст", uid: 7, id: "p1", title: "T", body: "", wantErr: domain.ErrInvalidPost},
		{name: "пробельный текст", uid: 7, id: "p1", title: "T", body: "\n ", wantErr: domain.ErrInvalidPost},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, _ := postSvcSetup(t, 0)
			got, err := s.UpdatePost(t.Context(), tt.uid, tt.id, tt.title, tt.body)
			postSvcCheckPost(t, got, err, nil, tt.wantErr)
		})
	}
}

func TestPostServiceUpdatePost_RepositoryResult(t *testing.T) {
	tests := []struct {
		name    string
		want    *domain.Post
		wantErr error
	}{
		{name: "обновлён", want: &domain.Post{ID: "p1", AuthorID: 7, Title: "T", Body: " B\n"}},
		{name: "нет прав", wantErr: domain.ErrPostForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, r := postSvcSetup(t, 1)
			ctx := t.Context()
			r.update = func(c context.Context, uid int64, id, title, body string) (*domain.Post, error) {
				if c != ctx || uid != 7 || id != "p1" {
					t.Fatalf("unexpected context, user or post: %v, %d, %q", c, uid, id)
				}
				if title != "T" || body != " B\n" {
					t.Errorf("title, body = %q, %q, want %q, %q", title, body, "T", " B\n")
				}
				if tt.wantErr != nil {
					return nil, tt.wantErr
				}
				post := *tt.want
				return &post, nil
			}

			got, err := s.UpdatePost(ctx, 7, "p1", " T\t", " B\n")
			postSvcCheckPost(t, got, err, tt.want, tt.wantErr)
		})
	}
}

func TestPostServiceDeletePost_Validation(t *testing.T) {
	tests := []struct {
		name    string
		uid     int64
		id      string
		wantErr error
	}{
		{name: "нулевой пользователь", uid: 0, id: "p1", wantErr: domain.ErrInvalidAccessToken},
		{name: "отрицательный пользователь", uid: -1, id: "p1", wantErr: domain.ErrInvalidAccessToken},
		{name: "пустой ID", uid: 7, id: "", wantErr: domain.ErrInvalidPostID},
		{name: "пробельный ID", uid: 7, id: "\t ", wantErr: domain.ErrInvalidPostID},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, _ := postSvcSetup(t, 0)
			err := s.DeletePost(t.Context(), tt.uid, tt.id)
			postSvcCheckError(t, err, tt.wantErr)
		})
	}
}

func TestPostServiceDeletePost_RepositoryResult(t *testing.T) {
	tests := []struct {
		name    string
		wantErr error
	}{
		{name: "удалён"},
		{name: "нет прав", wantErr: domain.ErrPostForbidden},
		{name: "не найден", wantErr: domain.ErrPostNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, r := postSvcSetup(t, 1)
			ctx := t.Context()
			r.delete = func(c context.Context, uid int64, id string) error {
				if c != ctx || uid != 7 || id != "p1" {
					t.Fatalf("unexpected DeletePost(%v, %d, %q)", c, uid, id)
				}
				return tt.wantErr
			}

			err := s.DeletePost(ctx, 7, "p1")
			postSvcCheckError(t, err, tt.wantErr)
		})
	}
}
