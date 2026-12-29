package relaybase

import (
	"sync"
	"testing"
)

func TestConnLimiter_enforces_max(t *testing.T) {
	l := NewConnLimiter(2)

	if !l.Acquire("u1") {
		t.Fatal("first acquire failed")
	}
	if !l.Acquire("u1") {
		t.Fatal("second acquire failed")
	}
	if l.Acquire("u1") {
		t.Fatal("third acquire should have failed")
	}
}

func TestConnLimiter_release_allows_reacquire(t *testing.T) {
	l := NewConnLimiter(1)

	if !l.Acquire("u1") {
		t.Fatal("acquire failed")
	}
	l.Release("u1")
	if !l.Acquire("u1") {
		t.Fatal("acquire after release failed")
	}
}

func TestConnLimiter_independent_users(t *testing.T) {
	l := NewConnLimiter(1)

	if !l.Acquire("u1") {
		t.Fatal("acquire failed")
	}
	if !l.Acquire("u2") {
		t.Fatal("different user should not be affected")
	}
}

func TestConnLimiter_concurrent(t *testing.T) {
	const max = 5
	const goroutines = 50
	l := NewConnLimiter(max)

	var wg sync.WaitGroup
	acquired := make(chan struct{}, goroutines)

	for range goroutines {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if l.Acquire("u1") {
				acquired <- struct{}{}
			}
		}()
	}
	wg.Wait()
	close(acquired)

	if n := len(acquired); n != max {
		t.Errorf("want %d successful acquires, got %d", max, n)
	}
}

func TestConnLimiter_forgets_idle_users(t *testing.T) {
	l := NewConnLimiter(2)
	l.Acquire("u1")
	l.Release("u1")
	if len(l.counts) != 0 {
		t.Errorf("idle user is still tracked: %v", l.counts)
	}
}
