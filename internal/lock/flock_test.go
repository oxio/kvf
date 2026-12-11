package lock

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func useTempLockDir(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()

	pruneMu.Lock()
	origDir := baseLockDir
	origLastPrune := lastPruneAt
	baseLockDir = dir
	lastPruneAt = time.Time{}
	pruneMu.Unlock()

	t.Cleanup(func() {
		pruneMu.Lock()
		baseLockDir = origDir
		lastPruneAt = origLastPrune
		pruneMu.Unlock()
	})

	return dir
}

func TestNew_PopulatesLockFilePathAndRefreshesMtime(t *testing.T) {
	useTempLockDir(t)
	target := filepath.Join(t.TempDir(), "target.env")

	l, err := New(target)
	require.NoError(t, err)
	require.NotEmpty(t, l.lockFilePath)

	lockPath := l.lockFilePath
	_, err = os.Stat(lockPath)
	require.NoError(t, err)
	require.NoError(t, l.Release())

	// Backdate the lock file mtime to 48 hours ago.
	staleTime := time.Now().Add(-48 * time.Hour)
	require.NoError(t, os.Chtimes(lockPath, staleTime, staleTime))

	// Re-acquiring the lock must refresh mtime so active locks never look stale.
	l2, err := New(target)
	require.NoError(t, err)
	info, err := os.Stat(l2.lockFilePath)
	require.NoError(t, err)
	assert.True(t, info.ModTime().After(staleTime.Add(24*time.Hour)), "expected New() to refresh lock file mtime")
	require.NoError(t, l2.Release())
}

func TestPruneStaleLocks_RemovesStaleAndKeepsFreshAndNonLockFiles(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	staleTime := now.Add(-25 * time.Hour)
	freshTime := now.Add(-1 * time.Hour)

	staleLock := filepath.Join(dir, "stale.lock")
	freshLock := filepath.Join(dir, "fresh.lock")
	nonLock := filepath.Join(dir, "notes.txt")
	marker := filepath.Join(dir, pruneMarkerFile)
	dirWithLockSuffix := filepath.Join(dir, "subdir.lock")

	require.NoError(t, os.WriteFile(staleLock, nil, 0600))
	require.NoError(t, os.Chtimes(staleLock, staleTime, staleTime))

	require.NoError(t, os.WriteFile(freshLock, nil, 0600))
	require.NoError(t, os.Chtimes(freshLock, freshTime, freshTime))

	require.NoError(t, os.WriteFile(nonLock, []byte("keep"), 0600))
	require.NoError(t, os.Chtimes(nonLock, staleTime, staleTime))

	require.NoError(t, os.WriteFile(marker, nil, 0644))
	require.NoError(t, os.Chtimes(marker, staleTime, staleTime))

	require.NoError(t, os.Mkdir(dirWithLockSuffix, 0755))
	require.NoError(t, os.Chtimes(dirWithLockSuffix, staleTime, staleTime))

	removed := pruneStaleLocks(dir, defaultStaleLockAge, now)
	assert.Equal(t, 1, removed)

	_, err := os.Stat(staleLock)
	assert.True(t, os.IsNotExist(err), "stale .lock file should have been removed")

	_, err = os.Stat(freshLock)
	assert.NoError(t, err, "fresh .lock file should be kept")

	_, err = os.Stat(nonLock)
	assert.NoError(t, err, "non-.lock file should be kept")

	_, err = os.Stat(marker)
	assert.NoError(t, err, "prune marker file should be kept")

	_, err = os.Stat(dirWithLockSuffix)
	assert.NoError(t, err, "directory ending in .lock should be kept")
}

func TestPruneStaleLocks_NeverRemovesActiveLock(t *testing.T) {
	dir := useTempLockDir(t)
	target := filepath.Join(t.TempDir(), "active.env")

	l, err := New(target)
	require.NoError(t, err)
	lockPath := l.lockFilePath

	// Simulate a lock that has been held longer than defaultStaleLockAge.
	now := time.Now()
	staleTime := now.Add(-48 * time.Hour)
	require.NoError(t, os.Chtimes(lockPath, staleTime, staleTime))

	// Pruning must NOT remove a lock while it is held.
	removed := pruneStaleLocks(dir, defaultStaleLockAge, now)
	assert.Equal(t, 0, removed)
	_, err = os.Stat(lockPath)
	assert.NoError(t, err, "active lock file must never be removed while held")

	// Release refreshes mtime before unlocking, so an immediate prune still keeps it.
	require.NoError(t, l.Release())
	removed = pruneStaleLocks(dir, defaultStaleLockAge, time.Now())
	assert.Equal(t, 0, removed)
	_, err = os.Stat(lockPath)
	assert.NoError(t, err, "just-released lock file should have fresh mtime and be kept")

	// Once the released lock file becomes stale, pruning cleans it up.
	require.NoError(t, os.Chtimes(lockPath, staleTime, staleTime))
	removed = pruneStaleLocks(dir, defaultStaleLockAge, now)
	assert.Equal(t, 1, removed)
	_, err = os.Stat(lockPath)
	assert.True(t, os.IsNotExist(err), "stale unlocked lock file should be removed")
}

func TestRelease_OpportunisticallyPrunesStaleLocksAndThrottles(t *testing.T) {
	dir := useTempLockDir(t)
	target := filepath.Join(t.TempDir(), "app.env")

	staleTime := time.Now().Add(-48 * time.Hour)
	stale1 := filepath.Join(dir, "111111.lock")
	require.NoError(t, os.WriteFile(stale1, nil, 0600))
	require.NoError(t, os.Chtimes(stale1, staleTime, staleTime))

	l, err := New(target)
	require.NoError(t, err)
	require.NoError(t, l.Release())

	_, err = os.Stat(stale1)
	assert.True(t, os.IsNotExist(err), "Release() should opportunistically prune stale lock files")

	_, err = os.Stat(l.lockFilePath)
	assert.NoError(t, err, "released lock file itself should remain intact")

	_, err = os.Stat(filepath.Join(dir, pruneMarkerFile))
	assert.NoError(t, err, "prune marker should be written")

	// A second stale file created immediately after should be skipped due to throttling.
	stale2 := filepath.Join(dir, "222222.lock")
	require.NoError(t, os.WriteFile(stale2, nil, 0600))
	require.NoError(t, os.Chtimes(stale2, staleTime, staleTime))

	l2, err := New(target)
	require.NoError(t, err)
	require.NoError(t, l2.Release())

	_, err = os.Stat(stale2)
	assert.NoError(t, err, "opportunistic pruning should be throttled within pruneInterval")
}

func TestConcurrentLocking_Goroutines(t *testing.T) {
	dir := useTempLockDir(t)
	target := filepath.Join(t.TempDir(), "counter.txt")
	require.NoError(t, os.WriteFile(target, []byte("0"), 0644))

	// Seed a few unrelated stale lock files so pruning does real work concurrently.
	staleTime := time.Now().Add(-48 * time.Hour)
	for i := 0; i < 5; i++ {
		p := filepath.Join(dir, fmt.Sprintf("stale-%d.lock", i))
		require.NoError(t, os.WriteFile(p, nil, 0600))
		require.NoError(t, os.Chtimes(p, staleTime, staleTime))
	}

	const (
		goroutines = 16
		iterations = 50
	)

	var (
		inCritical  atomic.Int32
		overlapSeen atomic.Bool
		wg          sync.WaitGroup
		stopPrune   = make(chan struct{})
	)

	// Run concurrent pruning while workers hammer the same lock.
	var pruneWg sync.WaitGroup
	pruneWg.Add(1)
	go func() {
		defer pruneWg.Done()
		for {
			select {
			case <-stopPrune:
				return
			default:
				pruneStaleLocks(dir, defaultStaleLockAge, time.Now())
				time.Sleep(time.Millisecond)
			}
		}
	}()

	errCh := make(chan error, goroutines*iterations)
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < iterations; i++ {
				l, err := New(target)
				if err != nil {
					errCh <- err
					return
				}

				if inCritical.Add(1) != 1 {
					overlapSeen.Store(true)
				}

				if err := incrementCounterFile(target); err != nil {
					inCritical.Add(-1)
					_ = l.Release()
					errCh <- err
					return
				}

				inCritical.Add(-1)
				if err := l.Release(); err != nil {
					errCh <- err
					return
				}
			}
		}()
	}

	wg.Wait()
	close(stopPrune)
	pruneWg.Wait()
	close(errCh)

	for err := range errCh {
		require.NoError(t, err)
	}

	assert.False(t, overlapSeen.Load(), "detected overlapping critical sections across goroutines")

	data, err := os.ReadFile(target)
	require.NoError(t, err)
	count, err := strconv.Atoi(strings.TrimSpace(string(data)))
	require.NoError(t, err)
	assert.Equal(t, goroutines*iterations, count)
}

func TestConcurrentLocking_Subprocesses(t *testing.T) {
	dir := useTempLockDir(t)
	target := filepath.Join(t.TempDir(), "subprocess-counter.txt")
	require.NoError(t, os.WriteFile(target, []byte("0"), 0644))

	const (
		processes  = 8
		iterations = 25
	)

	var wg sync.WaitGroup
	errCh := make(chan error, processes)

	for p := 0; p < processes; p++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			cmd := exec.Command(os.Args[0], "-test.run=^TestConcurrentLocking_SubprocessHelper$")
			cmd.Env = append(os.Environ(),
				"KVF_LOCK_TEST_HELPER=1",
				"KVF_LOCK_TEST_LOCKDIR="+dir,
				"KVF_LOCK_TEST_TARGET="+target,
				"KVF_LOCK_TEST_ITERS="+strconv.Itoa(iterations),
			)
			out, err := cmd.CombinedOutput()
			if err != nil {
				errCh <- fmt.Errorf("subprocess %d failed: %w\n%s", id, err, string(out))
			}
		}(p)
	}

	wg.Wait()
	close(errCh)

	for err := range errCh {
		require.NoError(t, err)
	}

	data, err := os.ReadFile(target)
	require.NoError(t, err)
	count, err := strconv.Atoi(strings.TrimSpace(string(data)))
	require.NoError(t, err)
	assert.Equal(t, processes*iterations, count)
}

func TestConcurrentLocking_SubprocessHelper(t *testing.T) {
	if os.Getenv("KVF_LOCK_TEST_HELPER") != "1" {
		return
	}

	dir := os.Getenv("KVF_LOCK_TEST_LOCKDIR")
	target := os.Getenv("KVF_LOCK_TEST_TARGET")
	iters, err := strconv.Atoi(os.Getenv("KVF_LOCK_TEST_ITERS"))
	require.NoError(t, err)

	baseLockDir = dir
	for i := 0; i < iters; i++ {
		l, err := New(target)
		require.NoError(t, err)
		require.NoError(t, incrementCounterFile(target))
		require.NoError(t, l.Release())
	}
}

func incrementCounterFile(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	val, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		return err
	}
	return os.WriteFile(path, []byte(strconv.Itoa(val+1)), 0644)
}
