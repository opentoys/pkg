package store

import (
	"context"
	"errors"
	"fmt"

	"appserver/internal/config"

	"github.com/opentoys/pkg/encoding/docdb"
	"github.com/opentoys/pkg/injects"
)

type Store struct {
	Config *config.Store `inject:""`
	db     *docdb.DB
}

var Instance = &Store{}

func init() { injects.Service.Register(Instance, &injects.Config{Step: injects.AfterConfig}) }
func (s *Store) Register() error {
	db, err := docdb.Open(s.Config.Path)
	if err != nil {
		return fmt.Errorf("open store: %w", err)
	}
	err = db.Collection("users").Create(context.Background(), docdb.Schema{Fields: []docdb.Field{{Name: "name", Type: docdb.TypeString, Required: true}}})
	if err != nil && !errors.Is(err, docdb.ErrCollectionAlreadyExists) {
		_ = db.Close()
		return fmt.Errorf("create users collection: %w", err)
	}
	s.db = db
	return nil
}

func (s *Store) Close() error {
	if s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Store) Users() *docdb.Collection { return s.db.Collection("users") }
