// Package stopwatch holds the session log behind the Stopwatch tool: the
// Session type and an in-memory store.
package stopwatch

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sort"
	"sync"
	"time"
)

// Session is one saved stopwatch run.
type Session struct {
	ID          string
	Label       string
	ElapsedMs   int
	Laps        []int
	CompletedAt time.Time
	// OwnerID is the owner key of the browser that saved the run. It is never
	// sent to clients.
	OwnerID string
}

// Repository is the storage the handlers depend on, so a database can replace
// the in-memory Store later.
type Repository interface {
	// Add saves a session under s.OwnerID.
	Add(s Session)
	// List returns up to limit of owner's sessions, newest completedAt first.
	List(owner string, limit int) []Session
	// Delete removes owner's session with the given ID and reports whether it
	// existed. A session that belongs to someone else counts as not existing.
	Delete(owner, id string) bool
}

// MaxSessions is how many sessions a Store keeps in total before dropping the
// oldest, whoever owns them. It bounds memory; it does not protect one
// owner's runs from another's (see MaxSessionsPerOwner).
const MaxSessions = 1000

// MaxSessionsPerOwner is how many sessions a Store keeps for one owner before
// dropping that owner's oldest. It limits what a single browser can store. It
// is not a defence against flooding: a client that drops its cookie is a new
// owner each time, so enough requests can still push other owners' runs out
// through MaxSessions. Rate limiting and a database-backed store are the real
// controls.
const MaxSessionsPerOwner = 200

// NewID returns a random 128-bit hex ID.
func NewID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate id: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// Store is a thread-safe in-memory Repository that keeps the newest
// MaxSessionsPerOwner sessions per owner and the newest MaxSessions overall
// (by insertion order). Everything is lost when the process restarts.
type Store struct {
	mu          sync.RWMutex
	max         int
	maxPerOwner int
	sessions    []Session
}

// NewStore returns an empty Store capped at MaxSessions and
// MaxSessionsPerOwner.
func NewStore() *Store {
	return &Store{max: MaxSessions, maxPerOwner: MaxSessionsPerOwner}
}

// Add saves s, dropping its owner's oldest sessions when the per-owner cap is
// exceeded and then the oldest overall when the global cap is exceeded.
func (st *Store) Add(s Session) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.sessions = append(st.sessions, s)

	mine := 0
	for _, x := range st.sessions {
		if x.OwnerID == s.OwnerID {
			mine++
		}
	}
	if drop := mine - st.maxPerOwner; drop > 0 {
		kept := make([]Session, 0, len(st.sessions)-drop)
		for _, x := range st.sessions {
			if x.OwnerID == s.OwnerID && drop > 0 {
				drop--
				continue
			}
			kept = append(kept, x)
		}
		st.sessions = kept
	}
	if over := len(st.sessions) - st.max; over > 0 {
		// Copy so the dropped sessions can be garbage collected.
		st.sessions = append([]Session(nil), st.sessions[over:]...)
	}
}

// List returns up to limit of owner's sessions sorted by completion time,
// newest first (ties: most recently added first). The result is never nil.
func (st *Store) List(owner string, limit int) []Session {
	st.mu.RLock()
	out := make([]Session, 0, len(st.sessions))
	for i := len(st.sessions) - 1; i >= 0; i-- {
		if st.sessions[i].OwnerID == owner {
			out = append(out, st.sessions[i])
		}
	}
	st.mu.RUnlock()

	sort.SliceStable(out, func(i, j int) bool { return out[i].CompletedAt.After(out[j].CompletedAt) })
	if limit >= 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// Delete removes owner's session with the given ID and reports whether it
// existed. Another owner's session is left alone and reported as missing.
func (st *Store) Delete(owner, id string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	for i, s := range st.sessions {
		if s.ID == id && s.OwnerID == owner {
			st.sessions = append(st.sessions[:i:i], st.sessions[i+1:]...)
			return true
		}
	}
	return false
}
