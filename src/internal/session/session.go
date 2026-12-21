// Package session provides server-side sessions for the Godoo web layer,
// mirroring Odoo's model (o.d. http.Session): an opaque session_id cookie
// maps to server-side state with a sliding inactivity expiry (default
// 7 days, Odoo's SESSION_LIFETIME).
//
// Store implementations: MemoryStore (single process, lost on restart;
// tests/dev) and RedisStore (redis_store.go, survives server restarts).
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

// Store is the session persistence contract. Implementations must be
// goroutine-safe. Expiry is lazy: Get on an expired session reports a
// miss.
type Store interface {
	// Create makes a new anonymous session (for CSRF on the login page).
	Create() *Session
	// Get returns a live session by id.
	Get(id string) (*Session, bool)
	// Touch slides the expiry forward (Odoo session.touch()).
	Touch(id string)
	// AuthenticateBind creates a fresh authenticated session for uid
	// (privilege change: callers destroy the pre-login session — sid
	// rotation).
	AuthenticateBind(uid int, login, dbname, fingerprint string) *Session
	// SetAuthLogin remembers a login attempt for form prefill.
	SetAuthLogin(id, login string)
	// Destroy removes a session (logout).
	Destroy(id string)
}

// MemoryStore is a goroutine-safe in-memory Store with sliding expiry.
type MemoryStore struct {
	mu      sync.Mutex
	byID    map[string]*Session
	ttl     time.Duration
	nowFunc func() time.Time
}

var _ Store = (*MemoryStore)(nil)

// NewMemoryStore creates an in-memory store with the given inactivity TTL.
func NewMemoryStore(ttl time.Duration) *MemoryStore {
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	return &MemoryStore{byID: map[string]*Session{}, ttl: ttl, nowFunc: time.Now}
}

func randomID() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// Create makes a new anonymous session (for CSRF on the login page).
func (s *MemoryStore) Create() *Session {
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
func (s *MemoryStore) Get(id string) (*Session, bool) {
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
func (s *MemoryStore) Touch(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sess, ok := s.byID[id]; ok {
		sess.ExpiresAt = s.nowFunc().Add(s.ttl)
	}
}

// AuthenticateBind creates a fresh authenticated session for uid
// (privilege change: callers destroy the pre-login session — sid rotation).
func (s *MemoryStore) AuthenticateBind(uid int, login, dbname, fingerprint string) *Session {
	sess := s.Create()
	sess.UID = uid
	sess.Login = login
	sess.DBName = dbname
	sess.Fingerprint = fingerprint
	return sess
}

// SetAuthLogin remembers a login attempt for form prefill.
func (s *MemoryStore) SetAuthLogin(id, login string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sess, ok := s.byID[id]; ok {
		sess.AuthLogin = login
	}
}

// Destroy removes a session (logout).
func (s *MemoryStore) Destroy(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.byID, id)
}
