package fileop

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type failingReader struct {
	chunks []string
	err    error
	index  int
}

func (f *failingReader) Read(p []byte) (int, error) {
	if f.index < len(f.chunks) {
		n := copy(p, f.chunks[f.index])
		f.index++
		return n, nil
	}
	return 0, f.err
}

func TestReadLine_LineEndingsAndEOF(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected []string
	}{
		{
			name:     "empty input",
			input:    "",
			expected: nil,
		},
		{
			name:     "LF with trailing newline",
			input:    "a=1\nb=2\n",
			expected: []string{"a=1", "b=2"},
		},
		{
			name:     "LF without trailing newline",
			input:    "a=1\nb=2",
			expected: []string{"a=1", "b=2"},
		},
		{
			name:     "CRLF with trailing newline",
			input:    "a=1\r\nb=2\r\n",
			expected: []string{"a=1", "b=2"},
		},
		{
			name:     "CRLF without trailing newline",
			input:    "a=1\r\nb=2",
			expected: []string{"a=1", "b=2"},
		},
		{
			name:     "single empty LF line",
			input:    "\n",
			expected: []string{""},
		},
		{
			name:     "single empty CRLF line",
			input:    "\r\n",
			expected: []string{""},
		},
		{
			name:     "blank line between entries with CRLF",
			input:    "a=1\r\n\r\nb=2\r\n",
			expected: []string{"a=1", "", "b=2"},
		},
	}

	adapter := &DefaultAdapter{}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var lines []string
			err := adapter.readLine(strings.NewReader(tc.input), func(line string) error {
				lines = append(lines, line)
				return nil
			})
			require.NoError(t, err)
			assert.Equal(t, tc.expected, lines)
		})
	}
}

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

func TestReadLine_LongLineExceeding64KiB(t *testing.T) {
	largeVal := strings.Repeat("a", 150*1024)
	input := "before=1\nbig=" + largeVal + "\nafter=2"

	adapter := &DefaultAdapter{}
	var lines []string
	err := adapter.readLine(strings.NewReader(input), func(line string) error {
		lines = append(lines, line)
		return nil
	})
	require.NoError(t, err)
	require.Len(t, lines, 3)
	assert.Equal(t, "before=1", lines[0])
	assert.Equal(t, "big="+largeVal, lines[1])
	assert.Equal(t, "after=2", lines[2])
}

func TestReadLine_PropagatesReadError(t *testing.T) {
	readErr := errors.New("disk read failure")
	reader := &failingReader{
		chunks: []string{"first=1\n"},
		err:    readErr,
	}

	adapter := &DefaultAdapter{}
	var lines []string
	err := adapter.readLine(reader, func(line string) error {
		lines = append(lines, line)
		return nil
	})
	require.ErrorIs(t, err, readErr)
	assert.Equal(t, []string{"first=1"}, lines)
}

func TestReadLine_PropagatesCallbackError(t *testing.T) {
	cbErr := errors.New("callback failed")
	adapter := &DefaultAdapter{}

	t.Run("mid-file", func(t *testing.T) {
		err := adapter.readLine(strings.NewReader("a=1\nb=2\n"), func(line string) error {
			if line == "a=1" {
				return cbErr
			}
			return nil
		})
		require.ErrorIs(t, err, cbErr)
	})

	t.Run("final line at EOF without newline", func(t *testing.T) {
		err := adapter.readLine(strings.NewReader("a=1\nb=2"), func(line string) error {
			if line == "b=2" {
				return cbErr
			}
			return nil
		})
		require.ErrorIs(t, err, cbErr)
	})
}

func TestReadByLine_FileWithCRLFAndLongLine(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "test.kvf")

	largeLine := "payload=" + strings.Repeat("x", 140*1024)
	content := "first=one\r\n" + largeLine + "\r\nlast=two"
	require.NoError(t, os.WriteFile(filePath, []byte(content), 0644))

	adapter := NewFileAdapter(filePath, false)
	var lines []string
	err := adapter.ReadByLine(func(line string) error {
		lines = append(lines, line)
		return nil
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"first=one", largeLine, "last=two"}, lines)
}

func TestEnsureWrite_CreatesAndTruncates(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "write.kvf")
	adapter := NewFileAdapter(filePath, false)

	// Create new file
	err := adapter.EnsureWrite(func(writer *bufio.Writer) (int64, error) {
		n, err := writer.WriteString("a=1\nb=2\nc=3\n")
		return int64(n), err
	})
	require.NoError(t, err)

	raw, err := os.ReadFile(filePath)
	require.NoError(t, err)
	assert.Equal(t, "a=1\nb=2\nc=3\n", string(raw))

	// Overwrite with shorter content to verify truncation
	err = adapter.EnsureWrite(func(writer *bufio.Writer) (int64, error) {
		n, err := writer.WriteString("x=9\n")
		return int64(n), err
	})
	require.NoError(t, err)

	raw, err = os.ReadFile(filePath)
	require.NoError(t, err)
	assert.Equal(t, "x=9\n", string(raw))

	// Propagate writer callback error
	writeErr := errors.New("write failed")
	err = adapter.EnsureWrite(func(writer *bufio.Writer) (int64, error) {
		return 0, writeErr
	})
	require.ErrorIs(t, err, writeErr)
}

var _ io.Reader = &failingReader{}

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

func TestEnsureWrite_PreservesExistingFilePermissions(t *testing.T) {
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
			err = adapter.EnsureWrite(func(writer *bufio.Writer) (int64, error) {
				n, err := writer.WriteString("key=new\n")
				return int64(n), err
			})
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

func TestEnsureWrite_NewFileDefaultsTo0644(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX file permissions are not applicable on Windows")
	}

	dir := t.TempDir()
	filePath := filepath.Join(dir, "new.kvf")

	adapter := NewFileAdapter(filePath, false)
	err := adapter.EnsureWrite(func(writer *bufio.Writer) (int64, error) {
		n, err := writer.WriteString("k=v\n")
		return int64(n), err
	})
	require.NoError(t, err)

	content, err := os.ReadFile(filePath)
	require.NoError(t, err)
	assert.Equal(t, "k=v\n", string(content))

	info, err := os.Stat(filePath)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0644), info.Mode().Perm())
}

func TestEnsureWrite_WriteCallbackErrorLeavesOriginalUntouchedAndCleansTempFile(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "config.kvf")
	original := "key1=value1\nkey2=value2\n"

	err := os.WriteFile(filePath, []byte(original), 0644)
	require.NoError(t, err)

	expectedErr := errors.New("simulated mid-write failure")
	adapter := NewFileAdapter(filePath, false)

	err = adapter.EnsureWrite(func(writer *bufio.Writer) (int64, error) {
		// Write more than bufio's default 4KB buffer so data is flushed to the temp file
		// before the error occurs.
		payload := strings.Repeat("corrupted=data\n", 500)
		n, writeErr := writer.WriteString(payload)
		require.NoError(t, writeErr)
		return int64(n), expectedErr
	})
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

func TestEnsureWrite_NewFileWriteCallbackErrorLeavesNoFiles(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "does-not-exist.kvf")
	expectedErr := errors.New("write failed")

	adapter := NewFileAdapter(filePath, false)
	err := adapter.EnsureWrite(func(writer *bufio.Writer) (int64, error) {
		n, _ := writer.WriteString("partial=data\n")
		return int64(n), expectedErr
	})
	require.ErrorIs(t, err, expectedErr)

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Empty(t, entries)
}

func TestEnsureWrite_ConcurrentReadWriteNoCorruption(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "concurrent-write.kvf")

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
			err := adapter.EnsureWrite(func(writer *bufio.Writer) (int64, error) {
				var total int64
				for j := 0; j < 20; j++ {
					n, wErr := writer.WriteString(fmt.Sprintf("writer%d_key%d=val%d\n", i, j, j))
					total += int64(n)
					if wErr != nil {
						return total, wErr
					}
				}
				return total, nil
			})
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

	// Ensure no leftover temp files.
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "concurrent-write.kvf", entries[0].Name())
}
