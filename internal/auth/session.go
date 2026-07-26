package auth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"time"

	"pfa/internal/store"
)

const (
	sessionIDLength = 32
	sessionDuration = 24 * time.Hour
)

// Service holds the auth dependencies. Prod controls secure-cookie behavior.
type Service struct {
	store *store.Store
	prod  bool
}

func New(st *store.Store, prod bool) *Service {
	return &Service{store: st, prod: prod}
}

func (s *Service) cookieSettings() (name string, secure bool) {
	if s.prod {
		return "__Secure-session", true
	}
	return "session", false
}

// CreateSession generates an ID, persists the session, and returns the ID.
func (s *Service) CreateSession(ctx context.Context, userID int64, ip, userAgent string) (string, error) {
	id, err := generateSessionID()
	if err != nil {
		return "", err
	}
	sess := &store.Session{
		ID:        id,
		UserID:    userID,
		ExpiresAt: time.Now().Add(sessionDuration),
		IP:        ip,
		UserAgent: userAgent,
	}
	if err := s.store.CreateSession(ctx, sess); err != nil {
		return "", err
	}
	return id, nil
}

// UserForRequest resolves the authenticated user from the request's session
// cookie, or (nil, nil) when there is no valid session.
func (s *Service) UserForRequest(ctx context.Context, r *http.Request) (*store.User, error) {
	name, _ := s.cookieSettings()
	cookie, err := r.Cookie(name)
	if err != nil || cookie.Value == "" {
		return nil, nil
	}
	sess, err := s.store.GetSession(ctx, cookie.Value)
	if err != nil {
		return nil, nil // expired or unknown session — treat as anonymous
	}
	return s.store.GetUserByID(ctx, sess.UserID)
}

func (s *Service) SetSessionCookie(w http.ResponseWriter, id string) {
	name, secure := s.cookieSettings()
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    id,
		Path:     "/",
		MaxAge:   int(sessionDuration.Seconds()),
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteStrictMode,
	})
}

func (s *Service) ClearSessionCookie(w http.ResponseWriter) {
	name, secure := s.cookieSettings()
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteStrictMode,
		Expires:  time.Unix(0, 0),
	})
}

func (s *Service) SessionCookieValue(r *http.Request) string {
	name, _ := s.cookieSettings()
	if c, err := r.Cookie(name); err == nil {
		return c.Value
	}
	return ""
}

func (s *Service) DeleteSession(ctx context.Context, id string) error {
	return s.store.DeleteSession(ctx, id)
}

func generateSessionID() (string, error) {
	b := make([]byte, sessionIDLength)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate session id: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// ClientIP extracts a best-effort client IP for the session record.
func ClientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		if ip := net.ParseIP(xff); ip != nil {
			return ip.String()
		}
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}
