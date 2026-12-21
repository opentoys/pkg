package service

import (
	"context"
	"errors"
	"strings"

	"appserver/internal/store"
	"github.com/opentoys/pkg/encoding/docdb"
	"github.com/opentoys/pkg/injects"
	"github.com/opentoys/pkg/stringx/uuid"
)

var ErrEmptyName = errors.New("name is required")

type User struct {
	ID   string `json:"id" docdb:"_id"`
	Name string `json:"name" docdb:"name"`
}
type Users struct {
	Store *store.Store `inject:""`
}

func init() { injects.Service.Register(&Users{}, &injects.Config{Step: injects.AfterStore}) }
func (s *Users) Create(ctx context.Context, name string) (User, error) {
	u := User{ID: uuid.NewString(), Name: strings.TrimSpace(name)}
	if u.Name == "" {
		return User{}, ErrEmptyName
	}
	return u, s.Store.Users().Insert(ctx, u)
}
func (s *Users) List(ctx context.Context) ([]User, error) {
	users := []User{}
	err := s.Store.Users().Filter(docdb.Map{}).Find(ctx, &users)
	return users, err
}
func (s *Users) Find(ctx context.Context, id string) (User, error) {
	var user User
	err := s.Store.Users().Filter(docdb.Map{docdb.Id: id}).One(ctx, &user)
	return user, err
}
