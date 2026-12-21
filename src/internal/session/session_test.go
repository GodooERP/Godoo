package session

import (
	"testing"
	"time"
)

func TestCreateGetDestroy(t *testing.T) {
	s := NewMemoryStore(time.Minute)
	sess := s.Create()
	if sess.ID == "" || sess.CSRF == "" {
		t.Fatal("session must have id and csrf secret")
	}
	got, ok := s.Get(sess.ID)
	if !ok || got != sess {
		t.Fatal("Get must return the created session")
	}
	s.Destroy(sess.ID)
	if _, ok := s.Get(sess.ID); ok {
		t.Fatal("destroyed session must be gone")
	}
	if _, ok := s.Get(""); ok {
		t.Fatal("empty id must miss")
	}
}

func TestAuthenticateBindAndExpiry(t *testing.T) {
	s := NewMemoryStore(time.Minute)
	now := time.Now()
	s.nowFunc = func() time.Time { return now }

	sess := s.AuthenticateBind(1001, "admin", "godoo_backend", "fp")
	if sess.UID != 1001 || sess.Login != "admin" || sess.DBName != "godoo_backend" {
		t.Fatalf("bound session = %+v", sess)
	}
	// Sliding expiry: touch extends past the original deadline.
	s.nowFunc = func() time.Time { return now.Add(50 * time.Second) }
	s.Touch(sess.ID)
	s.nowFunc = func() time.Time { return now.Add(90 * time.Second) } // past original 60s, within touched
	if _, ok := s.Get(sess.ID); !ok {
		t.Fatal("touched session must still be valid")
	}
	// Past the touched expiry (50s + 60s): gone.
	s.nowFunc = func() time.Time { return now.Add(111 * time.Second) }
	if _, ok := s.Get(sess.ID); ok {
		t.Fatal("expired session must be evicted")
	}
}
