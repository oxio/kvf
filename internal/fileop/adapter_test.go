package fileop

import (
	"bufio"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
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
