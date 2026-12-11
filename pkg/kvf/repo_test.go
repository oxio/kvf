package kvf

import (
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFileRepo_ConcurrentSetAndGet(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "repo.kvf")

	// Seed with an initial key so concurrent Get calls always have a valid file.
	seedRepo := NewFileRepo(filePath, false)
	require.NoError(t, seedRepo.Set(&Item{Key: "seed", Val: "initial"}))

	const numWriters = 30
	const numReaders = 20

	var wg sync.WaitGroup
	errCh := make(chan error, numWriters+numReaders*10)

	for i := 0; i < numWriters; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			repo := NewFileRepo(filePath, false)
			if err := repo.Set(&Item{
				Key: fmt.Sprintf("k%d", i),
				Val: fmt.Sprintf("v%d", i),
			}); err != nil {
				errCh <- err
			}
		}()
	}

	for i := 0; i < numReaders; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 5; j++ {
				repo := NewFileRepo(filePath, false)
				item, err := repo.Get("seed")
				if err != nil {
					errCh <- err
					continue
				}
				if item.Val != "initial" {
					errCh <- fmt.Errorf("unexpected seed value: %q", item.Val)
				}

				targetKey := fmt.Sprintf("k%d", i%numWriters)
				item, err = repo.Get(targetKey)
				if err != nil && !errors.Is(err, ErrItemNotFound) {
					errCh <- err
					continue
				}
				if err == nil && item.Val != fmt.Sprintf("v%d", i%numWriters) {
					errCh <- fmt.Errorf("unexpected value for %s: %q", targetKey, item.Val)
				}
			}
		}()
	}

	wg.Wait()
	close(errCh)

	for err := range errCh {
		assert.NoError(t, err)
	}

	verifyRepo := NewFileRepo(filePath, false)
	for i := 0; i < numWriters; i++ {
		item, err := verifyRepo.Get(fmt.Sprintf("k%d", i))
		require.NoError(t, err)
		assert.Equal(t, fmt.Sprintf("v%d", i), item.Val)
	}
}
