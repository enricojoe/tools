package stopwatch

import (
	"reflect"
	"strconv"
	"sync"
	"testing"
	"time"
)

func TestNewID(t *testing.T) {
	a, err := NewID()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := NewID()
	if len(a) != 32 || a == b {
		t.Errorf("ids %q and %q: want distinct 32-char hex", a, b)
	}
}

func ids(ss []Session) []string {
	out := []string{}
	for _, s := range ss {
		out = append(out, s.ID)
	}
	return out
}

func TestStoreList(t *testing.T) {
	base := time.Date(2026, 3, 10, 0, 0, 0, 0, time.UTC)
	at := func(h int) time.Time { return base.Add(time.Duration(h) * time.Hour) }

	tests := []struct {
		name  string
		limit int
		want  []string
	}{
		{"newest first", 10, []string{"c", "d", "a", "b"}},
		{"limit truncates", 2, []string{"c", "d"}},
		{"limit zero is empty", 0, []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := NewStore()
			// Inserted out of chronological order; a and d tie at 10h and the
			// later insertion (d) comes first.
			st.Add(Session{ID: "a", OwnerID: "o", CompletedAt: at(10)})
			st.Add(Session{ID: "b", OwnerID: "o", CompletedAt: at(5)})
			st.Add(Session{ID: "c", OwnerID: "o", CompletedAt: at(20)})
			st.Add(Session{ID: "d", OwnerID: "o", CompletedAt: at(10)})
			got := st.List("o", tt.limit)
			if got == nil {
				t.Fatal("got nil, want non-nil slice")
			}
			if !reflect.DeepEqual(ids(got), tt.want) {
				t.Errorf("ids = %v, want %v", ids(got), tt.want)
			}
		})
	}

	t.Run("empty store is empty, not nil", func(t *testing.T) {
		if got := NewStore().List("o", 5); got == nil || len(got) != 0 {
			t.Errorf("got %v, want empty non-nil slice", got)
		}
	})
}

func TestStoreCap(t *testing.T) {
	st := &Store{max: 3, maxPerOwner: 3}
	base := time.Date(2026, 3, 10, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 5; i++ {
		st.Add(Session{ID: string(rune('a' + i)), OwnerID: "o", CompletedAt: base.Add(time.Duration(i) * time.Minute)})
	}
	if got := ids(st.List("o", 10)); !reflect.DeepEqual(got, []string{"e", "d", "c"}) {
		t.Errorf("got %v, want the newest three (e, d, c)", got)
	}
}

func TestStoreOwnerCap(t *testing.T) {
	// Owner A is capped at 2 and may not push B out of the store.
	st := &Store{max: 10, maxPerOwner: 2}
	base := time.Date(2026, 3, 10, 0, 0, 0, 0, time.UTC)
	at := func(i int) time.Time { return base.Add(time.Duration(i) * time.Minute) }
	st.Add(Session{ID: "b1", OwnerID: "B", CompletedAt: at(0)})
	for i, id := range []string{"a1", "a2", "a3", "a4"} {
		st.Add(Session{ID: id, OwnerID: "A", CompletedAt: at(i + 1)})
	}
	st.Add(Session{ID: "b2", OwnerID: "B", CompletedAt: at(9)})

	if got := ids(st.List("A", 10)); !reflect.DeepEqual(got, []string{"a4", "a3"}) {
		t.Errorf("A has %v, want its newest two (a4, a3)", got)
	}
	if got := ids(st.List("B", 10)); !reflect.DeepEqual(got, []string{"b2", "b1"}) {
		t.Errorf("B has %v, want both (b2, b1)", got)
	}
}

func TestStoreGlobalCapAcrossOwners(t *testing.T) {
	st := &Store{max: 3, maxPerOwner: 3}
	base := time.Date(2026, 3, 10, 0, 0, 0, 0, time.UTC)
	for i, o := range []string{"A", "B", "A", "B"} {
		st.Add(Session{ID: string(rune('a' + i)), OwnerID: o, CompletedAt: base.Add(time.Duration(i) * time.Minute)})
	}
	if got := ids(st.List("A", 10)); !reflect.DeepEqual(got, []string{"c"}) {
		t.Errorf("A has %v, want [c]", got)
	}
	if got := ids(st.List("B", 10)); !reflect.DeepEqual(got, []string{"d", "b"}) {
		t.Errorf("B has %v, want [d b]", got)
	}
}

func TestNewStoreCaps(t *testing.T) {
	st := NewStore()
	if st.max != MaxSessions || st.maxPerOwner != MaxSessionsPerOwner || MaxSessionsPerOwner != 200 {
		t.Errorf("caps = %d/%d, want %d/%d", st.max, st.maxPerOwner, MaxSessions, MaxSessionsPerOwner)
	}
	base := time.Date(2026, 3, 10, 0, 0, 0, 0, time.UTC)
	for i := 0; i < MaxSessionsPerOwner+5; i++ {
		st.Add(Session{ID: strconv.Itoa(i), OwnerID: "A", CompletedAt: base.Add(time.Duration(i) * time.Second)})
	}
	if got := len(st.List("A", MaxSessions)); got != MaxSessionsPerOwner {
		t.Errorf("A keeps %d sessions, want %d", got, MaxSessionsPerOwner)
	}
}

func TestStoreIsPerOwner(t *testing.T) {
	st := NewStore()
	now := time.Date(2026, 3, 10, 0, 0, 0, 0, time.UTC)
	st.Add(Session{ID: "a1", OwnerID: "A", CompletedAt: now})
	st.Add(Session{ID: "b1", OwnerID: "B", CompletedAt: now})

	if got := ids(st.List("B", 10)); !reflect.DeepEqual(got, []string{"b1"}) {
		t.Errorf("B lists %v, want [b1]", got)
	}
	if st.Delete("B", "a1") {
		t.Error("B deleted A's session")
	}
	if got := ids(st.List("A", 10)); !reflect.DeepEqual(got, []string{"a1"}) {
		t.Errorf("A lists %v after B's delete attempt, want [a1]", got)
	}
	if !st.Delete("A", "a1") {
		t.Error("A could not delete its own session")
	}
}

func TestStoreDelete(t *testing.T) {
	tests := []struct {
		name string
		id   string
		want bool
		left []string
	}{
		{"existing", "b", true, []string{"c", "a"}},
		{"missing", "zzz", false, []string{"c", "b", "a"}},
		{"empty id", "", false, []string{"c", "b", "a"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := NewStore()
			base := time.Date(2026, 3, 10, 0, 0, 0, 0, time.UTC)
			for i, id := range []string{"a", "b", "c"} {
				st.Add(Session{ID: id, OwnerID: "o", CompletedAt: base.Add(time.Duration(i) * time.Minute)})
			}
			if got := st.Delete("o", tt.id); got != tt.want {
				t.Errorf("Delete = %v, want %v", got, tt.want)
			}
			if got := ids(st.List("o", 10)); !reflect.DeepEqual(got, tt.left) {
				t.Errorf("remaining = %v, want %v", got, tt.left)
			}
		})
	}
}

func TestStoreConcurrent(t *testing.T) {
	st := NewStore()
	now := time.Now()
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		id := strconv.Itoa(i)
		wg.Add(3)
		go func() { defer wg.Done(); st.Add(Session{ID: id, OwnerID: "o", CompletedAt: now}) }()
		go func() { defer wg.Done(); st.List("o", 10) }()
		go func() { defer wg.Done(); st.Delete("o", id) }()
	}
	wg.Wait()
}
