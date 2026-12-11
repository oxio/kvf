package fileop

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEnsureUpdate_PreservesExistingFilePermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX file permissions are not applicable on Windows")
	}

	testCases := []struct {
		name string
		perm os.FileMode
	}{
		{name: "0600 owner read-write", perm: 0600},
		{name: "0640 owner rw group r", perm: 0640},
		{name: "0755 executable", perm: 0755},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			filePath := filepath.Join(dir, "test.kvf")

			err := os.WriteFile(filePath, []byte("key=old\n"), tc.perm)
			require.NoError(t, err)
			// Enforce exact permissions regardless of process umask.
			err = os.Chmod(filePath, tc.perm)
			require.NoError(t, err)

			adapter := NewFileAdapter(filePath, false)
			err = adapter.EnsureUpdate(
				func(line string) error { return nil },
				func() error { return nil },
				func(writer *bufio.Writer) (int64, error) {
					n, err := writer.WriteString("key=new\n")
					return int64(n), err
				},
			)
			require.NoError(t, err)

			content, err := os.ReadFile(filePath)
			require.NoError(t, err)
			assert.Equal(t, "key=new\n", string(content))

			info, err := os.Stat(filePath)
			require.NoError(t, err)
			assert.Equal(t, tc.perm, info.Mode().Perm())
		})
	}
}

func TestEnsureUpdate_NewFileDefaultsTo0644(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX file permissions are not applicable on Windows")
	}

	dir := t.TempDir()
	filePath := filepath.Join(dir, "new.kvf")

	adapter := NewFileAdapter(filePath, false)
	err := adapter.EnsureUpdate(
		func(line string) error { return nil },
		func() error { return nil },
		func(writer *bufio.Writer) (int64, error) {
			n, err := writer.WriteString("k=v\n")
			return int64(n), err
		},
	)
	require.NoError(t, err)

	content, err := os.ReadFile(filePath)
	require.NoError(t, err)
	assert.Equal(t, "k=v\n", string(content))

	info, err := os.Stat(filePath)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0644), info.Mode().Perm())
}

func TestEnsureUpdate_WriteCallbackErrorLeavesOriginalUntouchedAndCleansTempFile(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "config.kvf")
	original := "key1=value1\nkey2=value2\n"

	err := os.WriteFile(filePath, []byte(original), 0644)
	require.NoError(t, err)

	expectedErr := errors.New("simulated mid-write failure")
	adapter := NewFileAdapter(filePath, false)

	err = adapter.EnsureUpdate(
		func(line string) error { return nil },
		func() error { return nil },
		func(writer *bufio.Writer) (int64, error) {
			// Write more than bufio's default 4KB buffer so data is flushed to the temp file
			// before the error occurs.
			payload := strings.Repeat("corrupted=data\n", 500)
			n, writeErr := writer.WriteString(payload)
			require.NoError(t, writeErr)
			return int64(n), expectedErr
		},
	)
	require.ErrorIs(t, err, expectedErr)

	// Original file must remain completely untouched.
	content, err := os.ReadFile(filePath)
	require.NoError(t, err)
	assert.Equal(t, original, string(content))

	// No temp files may be left behind in the directory.
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "config.kvf", entries[0].Name())
}

func TestEnsureUpdate_NewFileWriteCallbackErrorLeavesNoFiles(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "does-not-exist.kvf")
	expectedErr := errors.New("write failed")

	adapter := NewFileAdapter(filePath, false)
	err := adapter.EnsureUpdate(
		func(line string) error { return nil },
		func() error { return nil },
		func(writer *bufio.Writer) (int64, error) {
			n, _ := writer.WriteString("partial=data\n")
			return int64(n), expectedErr
		},
	)
	require.ErrorIs(t, err, expectedErr)

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Empty(t, entries)
}

func TestEnsureUpdate_ConcurrentReadWriteNoCorruption(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "concurrent.kvf")

	err := os.WriteFile(filePath, []byte("seed=0\n"), 0644)
	require.NoError(t, err)

	const numWriters = 20
	const numReaders = 20

	var wg sync.WaitGroup
	errCh := make(chan error, numWriters+numReaders*10)

	for i := 0; i < numWriters; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			adapter := NewFileAdapter(filePath, false)
			var lines []string
			err := adapter.EnsureUpdate(
				func(line string) error {
					lines = append(lines, line)
					return nil
				},
				func() error {
					lines = append(lines, fmt.Sprintf("key%d=val%d", i, i))
					return nil
				},
				func(writer *bufio.Writer) (int64, error) {
					var total int64
					for _, l := range lines {
						n, wErr := writer.WriteString(l + "\n")
						total += int64(n)
						if wErr != nil {
							return total, wErr
						}
					}
					return total, nil
				},
			)
			if err != nil {
				errCh <- err
			}
		}()
	}

	for i := 0; i < numReaders; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			adapter := NewFileAdapter(filePath, false)
			for j := 0; j < 5; j++ {
				err := adapter.ReadByLine(func(line string) error {
					if !strings.Contains(line, "=") {
						return fmt.Errorf("corrupted line read: %q", line)
					}
					return nil
				})
				if err != nil {
					errCh <- err
				}
			}
		}()
	}

	wg.Wait()
	close(errCh)

	for err := range errCh {
		assert.NoError(t, err)
	}

	content, err := os.ReadFile(filePath)
	require.NoError(t, err)
	text := string(content)
	assert.Contains(t, text, "seed=0\n")
	for i := 0; i < numWriters; i++ {
		assert.Contains(t, text, fmt.Sprintf("key%d=val%d\n", i, i))
	}

	// Ensure no leftover temp files.
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "concurrent.kvf", entries[0].Name())
}
