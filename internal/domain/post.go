package domain

import "time"

type Post struct {
	ID        string
	AuthorID  int64
	Title     string
	Body      string
	CreateAt  time.Time
	UpdatedAt time.Time
}
