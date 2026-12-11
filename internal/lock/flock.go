package lock

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/OneOfOne/xxhash"
	"github.com/gofrs/flock"
)

const (
	// defaultStaleLockAge is the minimum idle age (by modification time) before
	// opportunistic pruning may remove an unused lock file.
	defaultStaleLockAge = 24 * time.Hour

	// defaultPruneInterval throttles opportunistic pruning so frequent lock
	// cycles do not scan baseLockDir on every call.
	defaultPruneInterval = 1 * time.Hour

	pruneMarkerFile = ".last-prune"
)

var (
	baseLockDir string
	pruneMu     sync.Mutex
	lastPruneAt time.Time
)

type Lock struct {
	lockFilePath string
	lock         *flock.Flock
}

func New(filePath string) (*Lock, error) {
	lockFilePath, err := obtainLockFilePath(filePath)
	if err != nil {
		return nil, err
	}

	fileLock := flock.New(lockFilePath)

	res, err := retryWithBackoff(
		func() (bool, error) {
			return true, fileLock.Lock()
		},
		10,
		time.Millisecond,
		2.0,
	)

	if err != nil {
		return nil, err
	}

	if !res {
		return nil, fmt.Errorf("failed to obtain lock for file")
	}

	// Refresh mtime while holding the lock so frequently reused lock files
	// never appear stale to the opportunistic pruner.
	touchFile(lockFilePath, time.Now())

	return &Lock{
		lockFilePath: lockFilePath,
		lock:         fileLock,
	}, nil
}

// Release unlocks the file lock without unlinking the lock file.
//
// Deliberately NOT unlinking in Release() avoids the classic Unix flock+unlink
// race: flock(2) locks an inode/open file description rather than a path. If
// Process A unlinks the lock file before unlocking while Process B is blocked
// waiting on it, Process B acquires the lock on the unlinked inode while
// Process C creates a new inode at the same path and acquires a concurrent
// lock, breaking mutual exclusion.
//
// Instead, Release() refreshes the lock file's mtime before unlocking (so even
// long-held locks are marked recently active) and then triggers throttled,
// best-effort pruning of stale (>24h idle) unlocked lock files in baseLockDir.
func (l *Lock) Release() error {
	if l.lockFilePath != "" {
		touchFile(l.lockFilePath, time.Now())
	}

	err := l.lock.Unlock()

	maybePruneStaleLocks(baseLockDir, defaultStaleLockAge, defaultPruneInterval, time.Now())

	return err
}

func maybePruneStaleLocks(dir string, maxAge, interval time.Duration, now time.Time) {
	if !pruneMu.TryLock() {
		return
	}
	defer pruneMu.Unlock()

	if !lastPruneAt.IsZero() && now.Sub(lastPruneAt) < interval {
		return
	}

	markerPath := filepath.Join(dir, pruneMarkerFile)
	if info, err := os.Stat(markerPath); err == nil && now.Sub(info.ModTime()) < interval {
		lastPruneAt = info.ModTime()
		return
	}

	pruneStaleLocks(dir, maxAge, now)
	lastPruneAt = now
	touchPruneMarker(markerPath, now)
}

// pruneStaleLocks removes .lock files in dir whose modification time is older
// than maxAge and that are not currently locked.
//
// Race safety:
//   - Active and recently used locks have their mtime updated in New() and
//     Release(), so they are skipped before ever being opened.
//   - Any stale candidate is locked with a non-blocking TryLock() before
//     removal; if another process holds the lock (even longer than maxAge),
//     TryLock() returns false and the file is left untouched.
//   - After acquiring TryLock(), the file's mtime is re-checked via os.Stat()
//     in case another process acquired and released it between ReadDir and
//     TryLock.
//   - On Unix, os.Remove() runs while the exclusive TryLock is held, then
//     Unlock() releases the fd. On Windows, open handles prevent os.Remove(),
//     so Unlock() runs first and os.Remove() follows; if another process opened
//     the file concurrently, Windows rejects removal and the file is kept.
func pruneStaleLocks(dir string, maxAge time.Duration, now time.Time) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}

	cutoff := now.Add(-maxAge)
	removed := 0

	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".lock") {
			continue
		}

		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}

		if info.ModTime().After(cutoff) {
			continue
		}

		lockPath := filepath.Join(dir, entry.Name())
		if removeIfStaleAndUnlocked(lockPath, cutoff) {
			removed++
		}
	}

	return removed
}

func removeIfStaleAndUnlocked(lockPath string, cutoff time.Time) bool {
	candidate := flock.New(lockPath)
	locked, err := candidate.TryLock()
	if err != nil || !locked {
		return false
	}

	// Re-stat while holding the lock in case another process used this lock
	// between ReadDir and TryLock (or recreated it).
	info, err := os.Stat(lockPath)
	if err != nil || info.ModTime().After(cutoff) {
		_ = candidate.Unlock()
		return false
	}

	if runtime.GOOS == "windows" {
		_ = candidate.Unlock()
		return os.Remove(lockPath) == nil
	}

	removeErr := os.Remove(lockPath)
	_ = candidate.Unlock()
	return removeErr == nil
}

func touchFile(path string, now time.Time) {
	_ = os.Chtimes(path, now, now)
}

func touchPruneMarker(markerPath string, now time.Time) {
	if err := os.Chtimes(markerPath, now, now); err == nil {
		return
	}
	f, err := os.OpenFile(markerPath, os.O_CREATE|os.O_WRONLY, 0644)
	if err == nil {
		_ = f.Close()
		_ = os.Chtimes(markerPath, now, now)
	}
}

func obtainLockFilePath(filePath string) (string, error) {
	hash := xxhash.New64()
	_, err := hash.WriteString(filePath)
	if err != nil {
		return "", err
	}
	sum := strconv.FormatUint(hash.Sum64(), 10)
	lockFilePath := filepath.Join(baseLockDir, sum+".lock")

	return lockFilePath, nil
}

func retryWithBackoff(
	fn func() (bool, error),
	maxRetries int,
	initialInterval time.Duration,
	factor float64,
) (bool, error) {
	interval := initialInterval

	for i := 0; i < maxRetries; i++ {
		success, err := fn()

		if err != nil {
			return false, err
		}

		if success {
			return true, nil
		}

		if i < maxRetries-1 {
			time.Sleep(interval)
			interval = time.Duration(float64(interval) * factor)
		}
	}

	return false, nil
}

func init() {
	if runtime.GOOS == "windows" {
		baseLockDir = filepath.Join(os.TempDir(), "kvf-locks")
	} else {
		// Use user's cache directory or temp directory for locks
		// to avoid permission issues with /var/lock
		cacheDir, err := os.UserCacheDir()
		if err != nil {
			baseLockDir = filepath.Join(os.TempDir(), "kvf-locks")
		} else {
			baseLockDir = filepath.Join(cacheDir, "kvf-locks")
		}
	}

	err := os.MkdirAll(baseLockDir, 0755)
	if err != nil && !os.IsExist(err) {
		panic(err)
	}
}
