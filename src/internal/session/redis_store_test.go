package session

import (
	"context"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// TestRedisStore exercises the Redis-backed store against a real Redis
// (DB 15, flushed around the test). Skipped when Redis is unreachable,
// mirroring how the PG store tests assume a local PostgreSQL.
func TestRedisStore(t *testing.T) {
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379", DB: 15})
	defer client.Close()
	ctx := context.Background()
	if err := client.Ping(ctx).Err(); err != nil {
		t.Skipf("redis unreachable: %v", err)
	}
	if err := client.FlushDB(ctx).Err(); err != nil {
		t.Fatal(err)
	}
	defer client.FlushDB(ctx)

	s := NewRedisStore(client, time.Minute)
	sess := s.AuthenticateBind(1001, "admin", "godoo_backend", "fp")
	if sess.UID != 1001 || sess.Login != "admin" {
		t.Fatalf("bound session = %+v", sess)
	}
	got, ok := s.Get(sess.ID)
	if !ok || got.UID != 1001 || got.Fingerprint != "fp" {
		t.Fatalf("Get = %+v ok=%v", got, ok)
	}
	s.SetAuthLogin(sess.ID, "admin2")
	got, ok = s.Get(sess.ID)
	if !ok || got.AuthLogin != "admin2" {
		t.Fatalf("after SetAuthLogin = %+v ok=%v", got, ok)
	}
	// Touch keeps the session alive with a fresh TTL.
	s.Touch(sess.ID)
	pttl, err := client.PTTL(ctx, sessionKey(sess.ID)).Result()
	if err != nil {
		t.Fatal(err)
	}
	if pttl <= 0 || pttl > time.Minute {
		t.Fatalf("pttl after Touch = %v, want (0, 1m]", pttl)
	}
	s.Destroy(sess.ID)
	if _, ok := s.Get(sess.ID); ok {
		t.Fatal("destroyed session must be gone")
	}
	if _, ok := s.Get(""); ok {
		t.Fatal("empty id must miss")
	}

	// Expiry: short TTL lapses.
	short := NewRedisStore(client, 60*time.Millisecond)
	dying := short.Create()
	if _, ok := short.Get(dying.ID); !ok {
		t.Fatal("fresh short session must hit")
	}
	time.Sleep(120 * time.Millisecond)
	if _, ok := short.Get(dying.ID); ok {
		t.Fatal("expired session must miss")
	}
}
