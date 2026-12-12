package domain

import "time"

type Post struct {
	ID        string
	AuthorID  int64
	Title     string
	Body      string
	CreatedAt time.Time
	UpdatedAt time.Time
}
