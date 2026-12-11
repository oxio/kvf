package kvf

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/oxio/kvf/v2/internal/fileop"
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

type countingAdapter struct {
	fileop.FileAdapter
	readByLineCalls   int
	ensureUpdateCalls int
	ensureWriteCalls  int
}

func (c *countingAdapter) ReadByLine(lineCallback fileop.ReaderFunc) error {
	c.readByLineCalls++
	return c.FileAdapter.ReadByLine(lineCallback)
}

func (c *countingAdapter) EnsureUpdate(
	readCallback fileop.ReaderFunc,
	updateCallback fileop.UpdateFunc,
	writeCallback fileop.WriterFunc,
) error {
	c.ensureUpdateCalls++
	return c.FileAdapter.EnsureUpdate(readCallback, updateCallback, writeCallback)
}

func (c *countingAdapter) EnsureWrite(writeCallback fileop.WriterFunc) error {
	c.ensureWriteCalls++
	return c.FileAdapter.EnsureWrite(writeCallback)
}

func TestFileRepo_SetAll_UpdatesAppendsAndPreservesFormattingInSingleWrite(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "config.kvf")

	initial := "# header comment\n\nexisting_quoted=\"old1\"\nexisting_plain=old2\n# middle comment\nkeep=untouched\n"
	require.NoError(t, os.WriteFile(filePath, []byte(initial), 0644))

	counter := &countingAdapter{FileAdapter: fileop.NewFileAdapter(filePath, false)}
	repo := &FileRepo{
		adapter: counter,
		parser:  NewLineParser(),
	}

	err := repo.SetAll([]*Item{
		{Key: "existing_quoted", Val: "new1"},             // empty Quote should preserve existing `"`
		{Key: "existing_plain", Val: "new2", Quote: "'"},  // non-empty Quote should update Quote
		{Key: "appended_first", Val: "val1"},              // new key appended in order
		{Key: "appended_second", Val: "val2", Quote: `"`}, // second new key appended in order
		{Key: "appended_first", Val: "val1_override"},     // duplicate key in same batch updates in place
	})
	require.NoError(t, err)
	assert.Equal(t, 1, counter.ensureUpdateCalls, "SetAll should perform a single EnsureUpdate cycle")
	assert.Equal(t, 0, counter.ensureWriteCalls)

	raw, err := os.ReadFile(filePath)
	require.NoError(t, err)

	expected := strings.Join([]string{
		"# header comment",
		"",
		`existing_quoted="new1"`,
		`existing_plain='new2'`,
		"# middle comment",
		"keep=untouched",
		"appended_first=val1_override",
		`appended_second="val2"`,
		"",
	}, "\n")
	assert.Equal(t, expected, string(raw))
}

func TestFileRepo_SetAll_CreatesNewFile(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "new.kvf")
	repo := NewFileRepo(filePath, false)

	err := repo.SetAll([]*Item{
		{Key: "a", Val: "1"},
		{Key: "b", Val: "2", Quote: `"`},
	})
	require.NoError(t, err)

	raw, err := os.ReadFile(filePath)
	require.NoError(t, err)
	assert.Equal(t, "a=1\nb=\"2\"\n", string(raw))
}

func TestFileRepo_SetAll_EmptySlice(t *testing.T) {
	t.Run("existing file unchanged without write", func(t *testing.T) {
		dir := t.TempDir()
		filePath := filepath.Join(dir, "existing.kvf")
		initial := "# keep me\na=1\n"
		require.NoError(t, os.WriteFile(filePath, []byte(initial), 0644))

		counter := &countingAdapter{FileAdapter: fileop.NewFileAdapter(filePath, false)}
		repo := &FileRepo{adapter: counter, parser: NewLineParser()}

		require.NoError(t, repo.SetAll([]*Item{}))
		require.NoError(t, repo.SetAll(nil))
		assert.Equal(t, 0, counter.ensureUpdateCalls)

		raw, err := os.ReadFile(filePath)
		require.NoError(t, err)
		assert.Equal(t, initial, string(raw))
	})

	t.Run("non-existent file is not created", func(t *testing.T) {
		dir := t.TempDir()
		filePath := filepath.Join(dir, "missing.kvf")
		repo := NewFileRepo(filePath, false)

		require.NoError(t, repo.SetAll([]*Item{}))
		_, err := os.Stat(filePath)
		assert.True(t, os.IsNotExist(err))
	})
}

func TestFileRepo_ReplaceAll_OverwritesExistingAndDiscardsStaleKeys(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "replace.kvf")

	// Include stale keys and even malformed/unclosed multi-line content to verify
	// ReplaceAll does not parse the old file before overwriting.
	initial := "stale1=old1\nstale2=old2\nbroken=\"unclosed multiline\n"
	require.NoError(t, os.WriteFile(filePath, []byte(initial), 0644))

	counter := &countingAdapter{FileAdapter: fileop.NewFileAdapter(filePath, false)}
	repo := &FileRepo{
		adapter: counter,
		parser:  NewLineParser(),
	}

	err := repo.ReplaceAll([]*Item{
		{IsComment: true, Val: "fresh file"},
		{Key: "fresh1", Val: "v1"},
		{Key: "fresh2", Val: "v2", Quote: `"`},
	})
	require.NoError(t, err)
	assert.Equal(t, 1, counter.ensureWriteCalls, "ReplaceAll should perform a single EnsureWrite cycle")
	assert.Equal(t, 0, counter.ensureUpdateCalls)
	assert.Equal(t, 0, counter.readByLineCalls)

	raw, err := os.ReadFile(filePath)
	require.NoError(t, err)
	assert.Equal(t, "# fresh file\nfresh1=v1\nfresh2=\"v2\"\n", string(raw))

	_, err = repo.Get("stale1")
	assert.ErrorIs(t, err, ErrItemNotFound)
}

func TestFileRepo_ReplaceAll_CreatesFileIfNotExists(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "created.kvf")
	repo := NewFileRepo(filePath, false)

	err := repo.ReplaceAll([]*Item{
		{Key: "k1", Val: "v1"},
		{Key: "k2", Val: "v2"},
	})
	require.NoError(t, err)

	raw, err := os.ReadFile(filePath)
	require.NoError(t, err)
	assert.Equal(t, "k1=v1\nk2=v2\n", string(raw))
}

func TestFileRepo_ReplaceAll_EmptySlice(t *testing.T) {
	t.Run("existing file truncated to empty", func(t *testing.T) {
		dir := t.TempDir()
		filePath := filepath.Join(dir, "truncate.kvf")
		require.NoError(t, os.WriteFile(filePath, []byte("stale=value\n"), 0644))

		repo := NewFileRepo(filePath, false)
		require.NoError(t, repo.ReplaceAll([]*Item{}))

		raw, err := os.ReadFile(filePath)
		require.NoError(t, err)
		assert.Empty(t, string(raw))

		items, err := repo.FindAll()
		require.NoError(t, err)
		assert.Empty(t, *items)
	})

	t.Run("non-existent file created empty", func(t *testing.T) {
		dir := t.TempDir()
		filePath := filepath.Join(dir, "empty.kvf")
		repo := NewFileRepo(filePath, false)

		require.NoError(t, repo.ReplaceAll(nil))

		raw, err := os.ReadFile(filePath)
		require.NoError(t, err)
		assert.Empty(t, string(raw))
	})
}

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

func TestFileRepo_FindAllCollection_SinglePassMultiKeyLookup(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "config.kvf")

	content := strings.Join([]string{
		"# Header comment",
		"",
		"HOST=localhost",
		`PORT="8080"`,
		"EMPTY=",
		"MULTI=\"line1",
		"line2\"",
		"DUP=first",
		"DUP=second",
		"",
	}, "\n")
	require.NoError(t, os.WriteFile(filePath, []byte(content), 0644))

	counter := &countingAdapter{FileAdapter: fileop.NewFileAdapter(filePath, false)}
	repo := &FileRepo{
		adapter: counter,
		parser:  NewLineParser(),
	}

	col, err := repo.FindAllCollection()
	require.NoError(t, err)
	assert.Equal(t, 1, counter.readByLineCalls, "FindAllCollection should read the file only once")

	host, ok := col.Get("HOST")
	assert.True(t, ok)
	assert.Equal(t, "localhost", host)

	port, ok := col.Get("PORT")
	assert.True(t, ok)
	assert.Equal(t, "8080", port)

	emptyVal, ok := col.Get("EMPTY")
	assert.True(t, ok)
	assert.Equal(t, "", emptyVal)

	multi, ok := col.Get("MULTI")
	assert.True(t, ok)
	assert.Equal(t, "line1\nline2", multi)

	dup, ok := col.Get("DUP")
	assert.True(t, ok)
	assert.Equal(t, "first", dup)

	_, ok = col.Get("NON_EXISTENT")
	assert.False(t, ok)

	// Multiple lookups must not trigger any additional file reads.
	assert.Equal(t, 1, counter.readByLineCalls)
}

func TestFileRepo_FindAllCollection_Errors(t *testing.T) {
	t.Run("missing file returns error when noErrorOnInaccessibleFile is false", func(t *testing.T) {
		dir := t.TempDir()
		repo := NewFileRepo(filepath.Join(dir, "missing.kvf"), false)

		col, err := repo.FindAllCollection()
		assert.Error(t, err)
		assert.Nil(t, col)
	})

	t.Run("missing file returns empty collection when noErrorOnInaccessibleFile is true", func(t *testing.T) {
		dir := t.TempDir()
		repo := NewFileRepo(filepath.Join(dir, "missing.kvf"), true)

		col, err := repo.FindAllCollection()
		require.NoError(t, err)
		require.NotNil(t, col)
		_, ok := col.Get("ANY")
		assert.False(t, ok)
	})

	t.Run("unclosed multiline value returns error", func(t *testing.T) {
		dir := t.TempDir()
		filePath := filepath.Join(dir, "broken.kvf")
		require.NoError(t, os.WriteFile(filePath, []byte("BROKEN=\"unclosed\n"), 0644))

		repo := NewFileRepo(filePath, false)
		col, err := repo.FindAllCollection()
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "unclosed multi-line value")
		assert.Nil(t, col)
	})
}
