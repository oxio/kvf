package kvf

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestParse_SimpleValue(t *testing.T) {
	parser := NewLineParser()
	item, err := parser.Parse("key=value")
	assert.NoError(t, err)
	assert.Equal(t, "key", item.Key)
	assert.Equal(t, "value", item.Val)
	assert.Equal(t, "", item.Quote)
	assert.Equal(t, ParseStateComplete, item.ParseState)
}

func TestParse_DoubleQuotedValue(t *testing.T) {
	parser := NewLineParser()
	item, err := parser.Parse(`key="value"`)
	assert.NoError(t, err)
	assert.Equal(t, "key", item.Key)
	assert.Equal(t, "value", item.Val)
	assert.Equal(t, `"`, item.Quote)
	assert.Equal(t, ParseStateComplete, item.ParseState)
}

func TestParse_SingleQuotedValue(t *testing.T) {
	parser := NewLineParser()
	item, err := parser.Parse(`key='value'`)
	assert.NoError(t, err)
	assert.Equal(t, "key", item.Key)
	assert.Equal(t, "value", item.Val)
	assert.Equal(t, `'`, item.Quote)
	assert.Equal(t, ParseStateComplete, item.ParseState)
}

func TestParse_MultiLineStart_DoubleQuote(t *testing.T) {
	parser := NewLineParser()
	item, err := parser.Parse(`key="line1`)
	assert.NoError(t, err)
	assert.Equal(t, "key", item.Key)
	assert.Equal(t, `"`, item.Quote)
	assert.Equal(t, ParseStateMultiLineStart, item.ParseState)
	assert.True(t, parser.IsInMultiLine())
	assert.Equal(t, "key", parser.GetCurrentKey())
}

func TestParse_MultiLineContinueAndComplete_DoubleQuote(t *testing.T) {
	parser := NewLineParser()

	// Start multi-line
	item1, err := parser.Parse(`key="line1`)
	assert.NoError(t, err)
	assert.Equal(t, ParseStateMultiLineStart, item1.ParseState)

	// Continue multi-line
	item2, err := parser.Parse("line2")
	assert.NoError(t, err)
	assert.Equal(t, ParseStateMultiLineContinue, item2.ParseState)
	assert.Equal(t, "line1\nline2", item2.Val)

	// Complete multi-line
	item3, err := parser.Parse(`line3"`)
	assert.NoError(t, err)
	assert.Equal(t, ParseStateComplete, item3.ParseState)
	assert.Equal(t, "line1\nline2\nline3", item3.Val)
	assert.False(t, parser.IsInMultiLine())
}

func TestParse_MultiLineStart_SingleQuote(t *testing.T) {
	parser := NewLineParser()
	item, err := parser.Parse(`key='line1`)
	assert.NoError(t, err)
	assert.Equal(t, "key", item.Key)
	assert.Equal(t, `'`, item.Quote)
	assert.Equal(t, ParseStateMultiLineStart, item.ParseState)
	assert.True(t, parser.IsInMultiLine())
}

func TestParse_MultiLineContinueAndComplete_SingleQuote(t *testing.T) {
	parser := NewLineParser()

	// Start multi-line
	item1, err := parser.Parse(`key='line1`)
	assert.NoError(t, err)
	assert.Equal(t, ParseStateMultiLineStart, item1.ParseState)

	// Continue multi-line
	item2, err := parser.Parse("line2")
	assert.NoError(t, err)
	assert.Equal(t, ParseStateMultiLineContinue, item2.ParseState)

	// Complete multi-line
	item3, err := parser.Parse(`line3'`)
	assert.NoError(t, err)
	assert.Equal(t, ParseStateComplete, item3.ParseState)
	assert.Equal(t, "line1\nline2\nline3", item3.Val)
	assert.False(t, parser.IsInMultiLine())
}

func TestParse_MultiLineWithEmptyLine(t *testing.T) {
	parser := NewLineParser()

	// Start multi-line
	_, err := parser.Parse(`key="line1`)
	assert.NoError(t, err)

	// Continue with content
	item2, _ := parser.Parse("line2")
	assert.Equal(t, "line1\nline2", item2.Val)

	// Empty line
	item3, _ := parser.Parse("")
	assert.Equal(t, "line1\nline2\n", item3.Val)

	// Complete
	item4, _ := parser.Parse(`line3"`)
	assert.Equal(t, "line1\nline2\n\nline3", item4.Val)
	assert.Equal(t, ParseStateComplete, item4.ParseState)
}

func TestParse_EscapedQuote_DoubleQuote(t *testing.T) {
	parser := NewLineParser()

	// Start multi-line with escaped quote in content
	item1, _ := parser.Parse(`key="line1 with \"quote`)
	assert.Equal(t, ParseStateMultiLineStart, item1.ParseState)

	// Complete - the escaped quote should not close the value
	item2, _ := parser.Parse(`continue"`)
	assert.Equal(t, ParseStateComplete, item2.ParseState)
	assert.Equal(t, "line1 with \"quote\ncontinue", item2.Val)
}

func TestParse_EscapedQuote_SingleQuote(t *testing.T) {
	parser := NewLineParser()

	// Start multi-line with escaped quote in content
	item1, _ := parser.Parse(`key='line1 with \'quote`)
	assert.Equal(t, ParseStateMultiLineStart, item1.ParseState)

	// Complete - the escaped quote should not close the value
	item2, _ := parser.Parse(`continue'`)
	assert.Equal(t, ParseStateComplete, item2.ParseState)
	assert.Equal(t, "line1 with 'quote\ncontinue", item2.Val)
}

func TestParse_SingleLineEscapes(t *testing.T) {
	testCases := []struct {
		name     string
		line     string
		expected string
	}{
		{
			name:     "escaped double quotes",
			line:     `D="\"x\""`,
			expected: `"x"`,
		},
		{
			name:     "escaped backslash",
			line:     `D="\\"`,
			expected: `\`,
		},
		{
			name:     "escaped backslash before closing quote",
			line:     `D="a\\"`,
			expected: `a\`,
		},
		{
			name:     "escaped backslash and quote",
			line:     `D="\\\"x\\\""`,
			expected: `\"x\"`,
		},
		{
			name:     "other backslashes preserved",
			line:     `D="C:\Users\foo"`,
			expected: `C:\Users\foo`,
		},
		{
			name:     "escaped single quotes and backslash",
			line:     `D='it\'s \\ here'`,
			expected: `it's \ here`,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			parser := NewLineParser()
			item, err := parser.Parse(tc.line)
			assert.NoError(t, err)
			assert.Equal(t, ParseStateComplete, item.ParseState)
			assert.Equal(t, tc.expected, item.Val)
		})
	}
}

func TestParse_EscapedClosingQuoteStartsMultiLine(t *testing.T) {
	parser := NewLineParser()

	item1, err := parser.Parse(`K="a\"`)
	assert.NoError(t, err)
	assert.Equal(t, ParseStateMultiLineStart, item1.ParseState)
	assert.True(t, parser.IsInMultiLine())

	item2, err := parser.Parse(`b"`)
	assert.NoError(t, err)
	assert.Equal(t, ParseStateComplete, item2.ParseState)
	assert.Equal(t, "a\"\nb", item2.Val)
	assert.False(t, parser.IsInMultiLine())
}

func TestParse_MultiLineLeadingNewlines(t *testing.T) {
	parser := NewLineParser()

	item1, err := parser.Parse(`K="`)
	assert.NoError(t, err)
	assert.Equal(t, ParseStateMultiLineStart, item1.ParseState)

	item2, err := parser.Parse("")
	assert.NoError(t, err)
	assert.Equal(t, ParseStateMultiLineContinue, item2.ParseState)

	item3, err := parser.Parse(`line3"`)
	assert.NoError(t, err)
	assert.Equal(t, ParseStateComplete, item3.ParseState)
	assert.Equal(t, "\n\nline3", item3.Val)
}

func TestParse_MultiLinePreservesTrailingSpaceOnFirstLine(t *testing.T) {
	parser := NewLineParser()

	item1, err := parser.Parse(`K="line1  `)
	assert.NoError(t, err)
	assert.Equal(t, ParseStateMultiLineStart, item1.ParseState)

	item2, err := parser.Parse(`line2"`)
	assert.NoError(t, err)
	assert.Equal(t, ParseStateComplete, item2.ParseState)
	assert.Equal(t, "line1  \nline2", item2.Val)
}

func TestParse_Comment(t *testing.T) {
	parser := NewLineParser()
	item, err := parser.Parse("# This is a comment")
	assert.NoError(t, err)
	assert.True(t, item.IsComment)
	assert.Equal(t, "This is a comment", item.Val)
	assert.Equal(t, ParseStateComplete, item.ParseState)
}

func TestParse_EmptyLine(t *testing.T) {
	parser := NewLineParser()
	item, err := parser.Parse("")
	assert.NoError(t, err)
	assert.True(t, item.IsEmpty)
	assert.Equal(t, ParseStateComplete, item.ParseState)
}

func TestParse_InvalidLine(t *testing.T) {
	parser := NewLineParser()
	_, err := parser.Parse("invalid_line_without_equals")
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "invalid line")
}

func TestParse_WithSpaces(t *testing.T) {
	parser := NewLineParser()
	item, err := parser.Parse("  key  =  value  ")
	assert.NoError(t, err)
	assert.Equal(t, "key", item.Key)
	assert.Equal(t, "value", item.Val)
}

func TestParse_MultiLineWithSpaces(t *testing.T) {
	parser := NewLineParser()

	item1, _ := parser.Parse(`  key  =  "line1`)
	assert.Equal(t, "key", item1.Key)
	assert.Equal(t, ParseStateMultiLineStart, item1.ParseState)

	item2, _ := parser.Parse(`line2"`)
	assert.Equal(t, ParseStateComplete, item2.ParseState)
	assert.Equal(t, "line1\nline2", item2.Val)
}

func TestParser_Reset(t *testing.T) {
	parser := NewLineParser()

	// Start multi-line
	_, err := parser.Parse(`key="line1`)
	assert.NoError(t, err)
	assert.True(t, parser.IsInMultiLine())

	// Reset
	parser.Reset()
	assert.False(t, parser.IsInMultiLine())
	assert.Equal(t, "", parser.GetCurrentKey())
}

func TestItem_ToLine_Simple(t *testing.T) {
	item := &Item{Key: "key", Val: "value", Quote: ""}
	assert.Equal(t, "key=value\n", item.ToLine())
}

func TestItem_ToLine_Quoted(t *testing.T) {
	item := &Item{Key: "key", Val: "value", Quote: `"`}
	assert.Equal(t, "key=\"value\"\n", item.ToLine())
}

func TestItem_ToLine_MultiLine(t *testing.T) {
	item := &Item{Key: "key", Val: "line1\nline2\nline3", Quote: `"`}
	expected := "key=\"line1\nline2\nline3\"\n"
	assert.Equal(t, expected, item.ToLine())
}

func TestItem_ToLine_Comment(t *testing.T) {
	item := &Item{IsComment: true, Val: "comment text"}
	assert.Equal(t, "# comment text\n", item.ToLine())
}

func TestItem_ToLine_Empty(t *testing.T) {
	item := &Item{IsEmpty: true}
	assert.Equal(t, "\n", item.ToLine())
}

func TestNewItem_WithNewlines(t *testing.T) {
	item, err := NewItem("key", "line1\nline2")
	assert.NoError(t, err)
	assert.Equal(t, "key", item.Key)
	assert.Equal(t, "line1\nline2", item.Val)
	assert.Equal(t, `"`, item.Quote) // Should auto-set double quotes for multi-line
}

func TestNewItem_WithLeadingTrailingWhitespace(t *testing.T) {
	for _, val := range []string{" value", "value ", "  value  ", " ", "\tvalue\t"} {
		item, err := NewItem("key", val)
		assert.NoError(t, err)
		assert.Equal(t, `"`, item.Quote, "expected quoting for %q", val)
		assert.Equal(t, fmt.Sprintf("key=\"%s\"\n", val), item.ToLine())
	}
}

func TestNewItem_WithInnerSpacesOnly(t *testing.T) {
	item, err := NewItem("key", "value with spaces")
	assert.NoError(t, err)
	assert.Equal(t, "", item.Quote)
}

func TestNewItem_EmptyKey(t *testing.T) {
	_, err := NewItem("", "value")
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "key is empty")
}

func TestNewItem_WithLeadingQuote(t *testing.T) {
	for _, val := range []string{`"x"`, `'x'`, `"unbalanced`, `'unbalanced`, `"`, `'`} {
		item, err := NewItem("key", val)
		assert.NoError(t, err)
		assert.Equal(t, `"`, item.Quote, "expected quoting for %q", val)
	}
}

func TestItem_ToLine_EscapesQuotedValues(t *testing.T) {
	assert.Equal(t, "A=\"\\\"x\\\"\"\n", (&Item{Key: "A", Val: `"x"`, Quote: `"`}).ToLine())
	assert.Equal(t, "A=\"a\\\\b\\\"c\"\n", (&Item{Key: "A", Val: `a\b"c`, Quote: `"`}).ToLine())
	assert.Equal(t, "A='it\\'s\\\\ok'\n", (&Item{Key: "A", Val: `it's\ok`, Quote: `'`}).ToLine())
	assert.Equal(t, "A=has \"inner\" \\ quote\n", (&Item{Key: "A", Val: `has "inner" \ quote`, Quote: ``}).ToLine())
}
