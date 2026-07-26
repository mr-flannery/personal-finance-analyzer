package auth

import (
	"context"
	"os"
	"testing"
	"time"

	"pfa/internal/db"
	"pfa/internal/store"
)

// testService connects to the local dev/test postgres, or skips if unavailable.
func testService(t *testing.T) (*Service, *store.Store) {
	t.Helper()
	url := os.Getenv("PFA_TEST_DATABASE_URL")
	if url == "" {
		url = "postgres://pfa:pfa@localhost:5433/pfa?sslmode=disable"
	}
	pool, err := db.Connect(context.Background(), url)
	if err != nil {
		t.Skipf("no test database available: %v", err)
	}
	t.Cleanup(pool.Close)
	st := store.New(pool)
	return New(st, false), st
}

// TestSessionLifecycle creates a user, opens a session, resolves it, then deletes
// it and confirms it no longer resolves.
func TestSessionLifecycle(t *testing.T) {
	svc, st := testService(t)
	ctx := context.Background()

	username := "sessuser-" + time.Now().Format("150405.000")
	hash, err := HashPassword("pw")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	uid, err := st.CreateUser(ctx, username, hash)
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	sid, err := svc.CreateSession(ctx, uid, "127.0.0.1", "test-agent")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	sess, err := st.GetSession(ctx, sid)
	if err != nil {
		t.Fatalf("get session: %v", err)
	}
	if sess.UserID != uid {
		t.Errorf("session user = %d, want %d", sess.UserID, uid)
	}

	if err := svc.DeleteSession(ctx, sid); err != nil {
		t.Fatalf("delete session: %v", err)
	}
	if _, err := st.GetSession(ctx, sid); err == nil {
		t.Error("expected deleted session to be unresolvable")
	}
}

// TestExpiredSessionNotReturned confirms GetSession filters out expired rows.
func TestExpiredSessionNotReturned(t *testing.T) {
	_, st := testService(t)
	ctx := context.Background()

	username := "expuser-" + time.Now().Format("150405.000")
	hash, _ := HashPassword("pw")
	uid, err := st.CreateUser(ctx, username, hash)
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	sid, err := generateSessionID()
	if err != nil {
		t.Fatalf("gen id: %v", err)
	}
	expired := &store.Session{ID: sid, UserID: uid, ExpiresAt: time.Now().Add(-time.Hour)}
	if err := st.CreateSession(ctx, expired); err != nil {
		t.Fatalf("create expired session: %v", err)
	}
	if _, err := st.GetSession(ctx, sid); err == nil {
		t.Error("expected expired session to be filtered out")
	}
}

// TestAuthenticate verifies correct creds succeed and wrong creds fail generically.
func TestAuthenticate(t *testing.T) {
	svc, st := testService(t)
	ctx := context.Background()

	username := "authuser-" + time.Now().Format("150405.000")
	hash, _ := HashPassword("correct-pw")
	if _, err := st.CreateUser(ctx, username, hash); err != nil {
		t.Fatalf("create user: %v", err)
	}

	if _, err := svc.Authenticate(ctx, username, "correct-pw"); err != nil {
		t.Errorf("authenticate correct creds: %v", err)
	}
	if _, err := svc.Authenticate(ctx, username, "wrong-pw"); err == nil {
		t.Error("expected wrong password to fail")
	}
	if _, err := svc.Authenticate(ctx, "no-such-user", "x"); err == nil {
		t.Error("expected unknown user to fail")
	}
}
