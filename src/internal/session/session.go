// Package session provides server-side sessions for the Godoo web layer,
// mirroring Odoo's model (o.d. http.Session): an opaque session_id cookie
// maps to server-side state with a sliding inactivity expiry (default
// 7 days, Odoo's SESSION_LIFETIME). v1 is in-memory (single process;
// restart loses sessions) — a PostgreSQL-backed store can replace this
// without changing callers.
package session

import (
	"crypto/rand"
	"encoding/base64"
	"sync"
	"time"
)

// DefaultTTL mirrors Odoo's SESSION_LIFETIME (7 days).
const DefaultTTL = 7 * 24 * time.Hour

// Session is one server-side session record.
type Session struct {
	ID          string
	UID         int    // 0 = anonymous (pre-login)
	Login       string // authenticated login, if any
	DBName      string
	CSRF        string // per-session CSRF secret
	Fingerprint string // sha256 hex of the user's stored password hash at login
	AuthLogin   string // last attempted login (prefill, like Odoo)
	CreatedAt   time.Time
	ExpiresAt   time.Time
}

// Store is a goroutine-safe in-memory session store with sliding expiry.
type Store struct {
	mu      sync.Mutex
	byID    map[string]*Session
	ttl     time.Duration
	nowFunc func() time.Time
}

// New creates a store with the given inactivity TTL.
func New(ttl time.Duration) *Store {
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	return &Store{byID: map[string]*Session{}, ttl: ttl, nowFunc: time.Now}
}

func randomID() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// Create makes a new anonymous session (for CSRF on the login page).
func (s *Store) Create() *Session {
	now := s.nowFunc()
	sess := &Session{
		ID:        randomID(),
		CSRF:      randomID(),
		CreatedAt: now,
		ExpiresAt: now.Add(s.ttl),
	}
	s.mu.Lock()
	s.byID[sess.ID] = sess
	s.mu.Unlock()
	return sess
}

// Get returns a live session by id, lazily evicting expired ones.
func (s *Store) Get(id string) (*Session, bool) {
	if id == "" {
		return nil, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.byID[id]
	if !ok {
		return nil, false
	}
	if !s.nowFunc().Before(sess.ExpiresAt) {
		delete(s.byID, id)
		return nil, false
	}
	return sess, true
}

// Touch slides the expiry forward (Odoo session.touch()).
func (s *Store) Touch(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sess, ok := s.byID[id]; ok {
		sess.ExpiresAt = s.nowFunc().Add(s.ttl)
	}
}

// AuthenticateBind creates a fresh authenticated session for uid
// (privilege change: callers destroy the pre-login session — sid rotation).
func (s *Store) AuthenticateBind(uid int, login, dbname, fingerprint string) *Session {
	sess := s.Create()
	sess.UID = uid
	sess.Login = login
	sess.DBName = dbname
	sess.Fingerprint = fingerprint
	return sess
}

// SetAuthLogin remembers a login attempt for form prefill.
func (s *Store) SetAuthLogin(id, login string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sess, ok := s.byID[id]; ok {
		sess.AuthLogin = login
	}
}

// Destroy removes a session (logout).
func (s *Store) Destroy(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.byID, id)
}
