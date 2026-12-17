package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// lockWait is how long a writer waits for another to finish (§7.2), and
// lockPoll how often it tries in the meantime. Variables for tests.
var (
	lockWait = 30 * time.Second
	lockPoll = 50 * time.Millisecond
)

// ErrBusy is returned when another process holds the store's lock.
var ErrBusy = errors.New("another gol is changing plugins")

// held is the locks this process holds, by store directory. The lock is
// re-entrant within the process: an install holds it from staging to the
// state write, and the consent record written meanwhile takes it again.
var held = struct {
	sync.Mutex
	m map[string]*heldLock
}{m: map[string]*heldLock{}}

type heldLock struct {
	f *os.File
	n int
}

// Lock takes the store's exclusive advisory lock, waiting up to lockWait, and
// returns the function that releases it.
func (s *Store) Lock() (func(), error) {
	return s.lock(lockWait)
}

// lock is Lock waiting up to wait.
func (s *Store) lock(wait time.Duration) (func(), error) {
	held.Lock()
	defer held.Unlock()
	if h := held.m[s.dir]; h != nil {
		h.n++
		return s.releaser(), nil
	}
	if err := os.MkdirAll(s.dir, dirMode); err != nil {
		return nil, unavailable(fmt.Errorf("creating the plugin store %s: %w", s.dir, err))
	}
	path := filepath.Join(s.dir, lockFileName)
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, fileMode) //nolint:gosec // the store's own lock file
	if err != nil {
		return nil, unavailable(fmt.Errorf("opening the plugin store lock: %w", err))
	}
	if err := waitForLock(f, path, wait); err != nil {
		_ = f.Close()
		return nil, err
	}
	_ = f.Truncate(0)
	_, _ = f.WriteAt([]byte(strconv.Itoa(os.Getpid())+"\n"), 0)
	held.m[s.dir] = &heldLock{f: f, n: 1}
	return s.releaser(), nil
}

// releaser returns the function that gives up one hold of the lock.
func (s *Store) releaser() func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			held.Lock()
			defer held.Unlock()
			h := held.m[s.dir]
			if h == nil {
				return
			}
			if h.n--; h.n > 0 {
				return
			}
			delete(held.m, s.dir)
			_ = h.f.Close()
		})
	}
}

// waitForLock tries the lock until it is free or wait has passed.
func waitForLock(f *os.File, path string, wait time.Duration) error {
	deadline := time.Now().Add(wait)
	for {
		ok, err := tryLock(f)
		if err != nil {
			return fmt.Errorf("locking the plugin store: %w", err)
		}
		if ok {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%w (pid %s); try again when it has finished", ErrBusy, holder(path))
		}
		time.Sleep(lockPoll)
	}
}

// holder is the pid written in the lock file, "unknown" when unreadable.
func holder(path string) string {
	data, err := os.ReadFile(path) //nolint:gosec // the store's own lock file
	pid := strings.TrimSpace(string(data))
	if err != nil || pid == "" {
		return "unknown"
	}
	return pid
}

// inFlight is the staging directories this process is filling, which a
// cleanup must not take for an interrupted run's.
var inFlight = stagingSet{m: map[string]bool{}}

type stagingSet struct {
	sync.Mutex
	m map[string]bool
}

func (s *stagingSet) add(dir string) {
	s.Lock()
	defer s.Unlock()
	s.m[dir] = true
}

func (s *stagingSet) remove(dir string) {
	s.Lock()
	defer s.Unlock()
	delete(s.m, dir)
}

func (s *stagingSet) has(dir string) bool {
	s.Lock()
	defer s.Unlock()
	return s.m[dir]
}
