package kvf

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFileRepo_LargeValueRoundTrip(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "large.kvf")
	repo := NewFileRepo(filePath, true)

	// Build a JSON-like value well above the old 64 KiB bufio.Scanner limit (> 128 KiB).
	largeValue := `{"data":"` + strings.Repeat("abcdefghij", 14*1024) + `"}`
	require.Greater(t, len(largeValue), 128*1024)

	require.NoError(t, repo.Set(&Item{Key: "before", Val: "first"}))
	require.NoError(t, repo.Set(&Item{Key: "blob", Val: largeValue, Quote: `'`}))
	require.NoError(t, repo.Set(&Item{Key: "after", Val: "last"}))

	// Update a subsequent key to ensure EnsureUpdate reads the large line without truncating the file.
	require.NoError(t, repo.Set(&Item{Key: "after", Val: "updated"}))

	gotBefore, err := repo.Get("before")
	require.NoError(t, err)
	assert.Equal(t, "first", gotBefore.Val)

	gotBlob, err := repo.Get("blob")
	require.NoError(t, err)
	assert.Equal(t, largeValue, gotBlob.Val)

	gotAfter, err := repo.Get("after")
	require.NoError(t, err)
	assert.Equal(t, "updated", gotAfter.Val)

	items, err := repo.FindAll()
	require.NoError(t, err)
	require.Len(t, *items, 3)
	assert.Equal(t, "before", (*items)[0].Key)
	assert.Equal(t, "first", (*items)[0].Val)
	assert.Equal(t, "blob", (*items)[1].Key)
	assert.Equal(t, largeValue, (*items)[1].Val)
	assert.Equal(t, "after", (*items)[2].Key)
	assert.Equal(t, "updated", (*items)[2].Val)
}

func TestFileRepo_LineEndingsAndTrailingNewline(t *testing.T) {
	tests := []struct {
		name    string
		content string
	}{
		{
			name:    "LF with trailing newline",
			content: "k1=v1\nk2=v2\nk3=v3\n",
		},
		{
			name:    "LF without trailing newline",
			content: "k1=v1\nk2=v2\nk3=v3",
		},
		{
			name:    "CRLF with trailing newline",
			content: "k1=v1\r\nk2=v2\r\nk3=v3\r\n",
		},
		{
			name:    "CRLF without trailing newline",
			content: "k1=v1\r\nk2=v2\r\nk3=v3",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			filePath := filepath.Join(dir, "test.kvf")
			require.NoError(t, os.WriteFile(filePath, []byte(tc.content), 0644))

			repo := NewFileRepo(filePath, false)

			for _, kv := range [][2]string{{"k1", "v1"}, {"k2", "v2"}, {"k3", "v3"}} {
				item, err := repo.Get(kv[0])
				require.NoError(t, err)
				assert.Equal(t, kv[1], item.Val)
			}

			items, err := repo.FindAll()
			require.NoError(t, err)
			require.Len(t, *items, 3)
			assert.Equal(t, "v1", (*items)[0].Val)
			assert.Equal(t, "v2", (*items)[1].Val)
			assert.Equal(t, "v3", (*items)[2].Val)
		})
	}
}
