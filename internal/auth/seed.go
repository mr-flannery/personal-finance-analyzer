package auth

import (
	"context"
	"errors"
	"fmt"
	"log"

	"pfa/internal/store"
)

// CreateSeedUser creates the single application user if none exists yet. It is a
// no-op when the user already exists, so it is safe to run on every startup.
func CreateSeedUser(ctx context.Context, st *store.Store, username, password string) error {
	if username == "" || password == "" {
		return errors.New("seed user requires PFA_ADMIN_USERNAME and PFA_ADMIN_PASSWORD")
	}
	exists, err := st.UserExists(ctx, username)
	if err != nil {
		return fmt.Errorf("check existing user: %w", err)
	}
	if exists {
		return nil
	}
	hash, err := HashPassword(password)
	if err != nil {
		return fmt.Errorf("hash password: %w", err)
	}
	if _, err := st.CreateUser(ctx, username, hash); err != nil {
		return fmt.Errorf("create seed user: %w", err)
	}
	log.Printf("created seed user %q", username)
	return nil
}

// Authenticate verifies credentials and returns the user, or an error.
func (s *Service) Authenticate(ctx context.Context, username, password string) (*store.User, error) {
	user, err := s.store.GetUserByUsername(ctx, username)
	if err != nil {
		return nil, errors.New("invalid username or password")
	}
	if err := VerifyPassword(password, user.PasswordHash); err != nil {
		return nil, errors.New("invalid username or password")
	}
	return user, nil
}
