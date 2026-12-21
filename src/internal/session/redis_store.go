package session

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/redis/go-redis/v9"
)

// RedisStore is a Store backed by Redis: one JSON value per session under
// godoo:session:<sha256(sid)>, with the Redis TTL as the expiry mechanism
// (sliding via EXPIRE on Touch). Sessions survive Godoo restarts (and
// Redis restarts, given AOF persistence on the Redis side).
type RedisStore struct {
	client *redis.Client
	ttl    time.Duration
}

var _ Store = (*RedisStore)(nil)

// NewRedisStore creates a Store on the given Redis client with the given
// inactivity TTL.
func NewRedisStore(client *redis.Client, ttl time.Duration) *RedisStore {
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	return &RedisStore{client: client, ttl: ttl}
}

// sessionKey hashes the sid at rest so a leaked Redis dump does not leak
// live session ids.
func sessionKey(id string) string {
	sum := sha256.Sum256([]byte(id))
	return "godoo:session:" + hex.EncodeToString(sum[:])
}

func (s *RedisStore) opCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 5*time.Second)
}

func (s *RedisStore) save(sess *Session) {
	data, err := json.Marshal(sess)
	if err != nil {
		slog.Error("session marshal failed", "err", err)
		return
	}
	ctx, cancel := s.opCtx()
	defer cancel()
	if err := s.client.Set(ctx, sessionKey(sess.ID), data, s.ttl).Err(); err != nil {
		slog.Error("session save failed", "err", err)
	}
}

func (s *RedisStore) newSession() *Session {
	now := time.Now()
	return &Session{
		ID:        randomID(),
		CSRF:      randomID(),
		CreatedAt: now,
		ExpiresAt: now.Add(s.ttl),
	}
}

// Create makes a new anonymous session (for CSRF on the login page).
func (s *RedisStore) Create() *Session {
	sess := s.newSession()
	s.save(sess)
	return sess
}

// Get returns a live session by id. The Redis TTL is authoritative:
// ExpiresAt is recomputed from PTTL so Touch (EXPIRE-only) stays correct.
func (s *RedisStore) Get(id string) (*Session, bool) {
	if id == "" {
		return nil, false
	}
	ctx, cancel := s.opCtx()
	defer cancel()
	key := sessionKey(id)
	data, err := s.client.Get(ctx, key).Bytes()
	if err != nil {
		if err != redis.Nil {
			slog.Error("session get failed", "err", err)
		}
		return nil, false
	}
	var sess Session
	if err := json.Unmarshal(data, &sess); err != nil {
		slog.Error("session unmarshal failed", "err", err)
		return nil, false
	}
	if pttl, err := s.client.PTTL(ctx, key).Result(); err == nil && pttl > 0 {
		sess.ExpiresAt = time.Now().Add(pttl)
	}
	return &sess, true
}

// Touch slides the expiry forward (Odoo session.touch()).
func (s *RedisStore) Touch(id string) {
	if id == "" {
		return
	}
	ctx, cancel := s.opCtx()
	defer cancel()
	if err := s.client.Expire(ctx, sessionKey(id), s.ttl).Err(); err != nil {
		slog.Error("session touch failed", "err", err)
	}
}

// AuthenticateBind creates a fresh authenticated session for uid
// (privilege change: callers destroy the pre-login session — sid rotation).
func (s *RedisStore) AuthenticateBind(uid int, login, dbname, fingerprint string) *Session {
	sess := s.newSession()
	sess.UID = uid
	sess.Login = login
	sess.DBName = dbname
	sess.Fingerprint = fingerprint
	s.save(sess)
	return sess
}

// SetAuthLogin remembers a login attempt for form prefill, preserving TTL.
func (s *RedisStore) SetAuthLogin(id, login string) {
	if id == "" {
		return
	}
	ctx, cancel := s.opCtx()
	defer cancel()
	key := sessionKey(id)
	data, err := s.client.Get(ctx, key).Bytes()
	if err != nil {
		return
	}
	var sess Session
	if err := json.Unmarshal(data, &sess); err != nil {
		return
	}
	sess.AuthLogin = login
	out, err := json.Marshal(sess)
	if err != nil {
		return
	}
	if err := s.client.Set(ctx, key, out, redis.KeepTTL).Err(); err != nil {
		slog.Error("session save failed", "err", err)
	}
}

// Destroy removes a session (logout).
func (s *RedisStore) Destroy(id string) {
	if id == "" {
		return
	}
	ctx, cancel := s.opCtx()
	defer cancel()
	if err := s.client.Del(ctx, sessionKey(id)).Err(); err != nil {
		slog.Error("session destroy failed", "err", err)
	}
}
