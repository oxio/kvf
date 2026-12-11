package kvf

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestItemCollection_Get(t *testing.T) {
	t.Run("nil collection and nil items", func(t *testing.T) {
		var nilCol *ItemCollection
		val, ok := nilCol.Get("key")
		assert.False(t, ok)
		assert.Empty(t, val)

		emptyStruct := &ItemCollection{}
		val, ok = emptyStruct.Get("key")
		assert.False(t, ok)
		assert.Empty(t, val)
	})

	t.Run("looks up keys skipping comments, empty lines, and nil entries", func(t *testing.T) {
		col := NewItemCollection()
		col.Add(&Item{IsComment: true, Key: "COMMENTED", Val: "ignored comment"})
		col.Add(&Item{IsEmpty: true, Key: "EMPTY_LINE", Val: "ignored empty"})
		col.Add(nil)
		col.Add(&Item{Key: "HOST", Val: "localhost"})
		col.Add(&Item{Key: "PORT", Val: "8080"})
		col.Add(&Item{Key: "EMPTY_VAL", Val: ""})
		col.Add(&Item{Key: "MULTILINE", Val: "line1\nline2", Quote: `"`})

		val, ok := col.Get("HOST")
		assert.True(t, ok)
		assert.Equal(t, "localhost", val)

		val, ok = col.Get("PORT")
		assert.True(t, ok)
		assert.Equal(t, "8080", val)

		// Empty value is still found (ok == true).
		val, ok = col.Get("EMPTY_VAL")
		assert.True(t, ok)
		assert.Equal(t, "", val)

		val, ok = col.Get("MULTILINE")
		assert.True(t, ok)
		assert.Equal(t, "line1\nline2", val)

		// Comments and empty lines are skipped.
		val, ok = col.Get("COMMENTED")
		assert.False(t, ok)
		assert.Empty(t, val)

		val, ok = col.Get("EMPTY_LINE")
		assert.False(t, ok)
		assert.Empty(t, val)

		// Missing key and empty key.
		val, ok = col.Get("MISSING")
		assert.False(t, ok)
		assert.Empty(t, val)

		val, ok = col.Get("")
		assert.False(t, ok)
		assert.Empty(t, val)

		// Case-sensitive lookup.
		val, ok = col.Get("host")
		assert.False(t, ok)
		assert.Empty(t, val)
	})

	t.Run("duplicate keys return first occurrence", func(t *testing.T) {
		col := NewItemCollection()
		col.Add(&Item{Key: "DUP", Val: "first"})
		col.Add(&Item{Key: "DUP", Val: "second"})

		val, ok := col.Get("DUP")
		assert.True(t, ok)
		assert.Equal(t, "first", val)
	})
}
