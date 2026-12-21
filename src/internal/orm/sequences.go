package orm

import (
	"log/slog"
	"time"
)

// DefaultFn computes a default at record creation time.
type DefaultFn func(e *Env) any

// nowUTC is the real clock used for audit timestamps.
func nowUTC() string {
	return time.Now().UTC().Format("2006-01-02 15:04:05")
}

// Clock returns the current ORM timestamp.
func Clock() string { return nowUTC() }

// NextSeq returns the next value of a named sequence (starts at 1),
// allocated by the store. On store failure it logs and returns 0 —
// sequence allocation failing means the store is down.
func (e *Env) NextSeq(code string) int {
	n, err := e.Store.NextSeq(code)
	if err != nil {
		slog.Error("sequence allocation failed", "code", code, "err", err)
		return 0
	}
	return n
}
