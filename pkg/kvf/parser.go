package kvf

import (
	"fmt"
	"strings"
	"unicode"
)

type LineParser struct {
	inMultiLine  bool
	currentKey   string
	currentQuote string
	lineBuffer   strings.Builder
}

func NewLineParser() *LineParser {
	return &LineParser{}
}

// Reset clears the parser state for reuse
func (p *LineParser) Reset() {
	p.inMultiLine = false
	p.currentKey = ""
	p.currentQuote = ""
	p.lineBuffer.Reset()
}

// Parse parses a single line and returns an Item.
// For multi-line values, it returns items with ParseStateMultiLineStart/Continue
// until the closing quote is found.
func (p *LineParser) Parse(line string) (*Item, error) {
	// If we're in the middle of a multi-line value, continue accumulating
	if p.inMultiLine {
		return p.continueMultiLine(line)
	}

	trimmed := strings.TrimSpace(line)

	item := &Item{ParseState: ParseStateComplete}

	if trimmed == "" {
		return &Item{IsEmpty: true, ParseState: ParseStateComplete}, nil
	} else if strings.HasPrefix(trimmed, "#") {
		item.IsComment = true
		item.Val = strings.TrimSpace(strings.TrimLeft(trimmed, "#"))
	} else {
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			return nil, fmt.Errorf("invalid line: %s", trimmed)
		}
		item.Key = strings.TrimSpace(parts[0])
		rawVal := strings.TrimLeftFunc(parts[1], unicode.IsSpace)

		// Check for quoted values
		if strings.HasPrefix(rawVal, "\"") {
			item.Quote = "\""
		} else if strings.HasPrefix(rawVal, "'") {
			item.Quote = "'"
		}

		// Handle quoted values
		if item.Quote != "" {
			rest := rawVal[1:]
			closingIdx := p.findClosingQuote(rest, item.Quote)
			if closingIdx < 0 {
				// Start multi-line mode
				p.inMultiLine = true
				p.currentKey = item.Key
				p.currentQuote = item.Quote
				p.lineBuffer.Reset()
				// Store the value without the opening quote
				p.lineBuffer.WriteString(rest)
				item.ParseState = ParseStateMultiLineStart
				return item, nil
			}
			// Single-line quoted value - extract and unescape
			item.Val = unescapeQuotedValue(rest[:closingIdx], item.Quote)
		} else {
			item.Val = strings.TrimSpace(parts[1])
		}
	}

	return item, nil
}

// continueMultiLine handles lines that are part of a multi-line value
func (p *LineParser) continueMultiLine(line string) (*Item, error) {
	item := &Item{
		Key:        p.currentKey,
		Quote:      p.currentQuote,
		ParseState: ParseStateMultiLineContinue,
	}

	// Check if this line contains the closing quote
	closingIdx := p.findClosingQuote(line, p.currentQuote)

	if closingIdx >= 0 {
		// Found closing quote - complete the multi-line value
		p.lineBuffer.WriteString("\n")
		p.lineBuffer.WriteString(line[:closingIdx])
		item.Val = unescapeQuotedValue(p.lineBuffer.String(), p.currentQuote)
		item.ParseState = ParseStateComplete

		// Reset parser state
		p.Reset()
	} else {
		// Still continuing - add newline and append
		p.lineBuffer.WriteString("\n")
		p.lineBuffer.WriteString(line)
		item.Val = p.lineBuffer.String()
	}

	return item, nil
}

// unescapeQuotedValue decodes \\ and \<quote> escape sequences inside a quoted value.
func unescapeQuotedValue(val string, quote string) string {
	if !strings.Contains(val, `\`) {
		return val
	}
	q := quote[0]
	var b strings.Builder
	b.Grow(len(val))
	for i := 0; i < len(val); i++ {
		if val[i] == '\\' && i+1 < len(val) && (val[i+1] == '\\' || val[i+1] == q) {
			b.WriteByte(val[i+1])
			i++
		} else {
			b.WriteByte(val[i])
		}
	}
	return b.String()
}

// findClosingQuote finds the index of the closing quote in a line,
// respecting escaped quotes. Returns -1 if not found.
func (p *LineParser) findClosingQuote(line string, quote string) int {
	escapeChar := `\`
	escaped := false

	for i, ch := range line {
		if escaped {
			escaped = false
			continue
		}
		if string(ch) == escapeChar {
			escaped = true
			continue
		}
		if string(ch) == quote {
			return i
		}
	}
	return -1
}

// IsInMultiLine returns true if the parser is currently in multi-line mode
func (p *LineParser) IsInMultiLine() bool {
	return p.inMultiLine
}

// GetCurrentKey returns the key being parsed in multi-line mode
func (p *LineParser) GetCurrentKey() string {
	return p.currentKey
}
