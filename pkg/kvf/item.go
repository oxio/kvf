package kvf

import (
	"fmt"
	"strings"
)

// ParseState represents the parsing state of an Item
type ParseState int

const (
	// ParseStateComplete indicates the item is fully parsed
	ParseStateComplete ParseState = iota
	// ParseStateMultiLineStart indicates a multi-line value has started but not completed
	ParseStateMultiLineStart
	// ParseStateMultiLineContinue indicates a multi-line value is continuing
	ParseStateMultiLineContinue
)

type Item struct {
	IsEmpty    bool
	IsComment  bool
	Key        string
	Val        string
	Quote      string
	ParseState ParseState
}

func NewItem(key string, val string) (*Item, error) {
	if "" == key {
		return nil, fmt.Errorf("key is empty")
	}
	item := &Item{
		Key: key,
		Val: val,
	}
	// Newlines, leading/trailing whitespace, or a leading quote character
	// would be lost or misparsed on the next read, so wrap in double quotes.
	if strings.Contains(val, "\n") || val != strings.TrimSpace(val) ||
		strings.HasPrefix(val, "\"") || strings.HasPrefix(val, "'") {
		item.Quote = "\""
	}
	return item, nil
}

type ItemCollection struct {
	Items *[]*Item
}

func NewItemCollection() *ItemCollection {
	return &ItemCollection{
		Items: &[]*Item{},
	}
}

func (ic *ItemCollection) Add(item *Item) {
	*ic.Items = append(*ic.Items, item)
}

// Get returns the value of the first non-empty, non-comment item matching key,
// along with true. If the key is empty, not found, or the collection is nil,
// it returns "", false.
func (ic *ItemCollection) Get(key string) (string, bool) {
	if ic == nil || ic.Items == nil || key == "" {
		return "", false
	}
	for _, item := range *ic.Items {
		if item == nil || item.IsEmpty || item.IsComment {
			continue
		}
		if item.Key == key {
			return item.Val, true
		}
	}
	return "", false
}

func (i *Item) ToLine() string {
	if i.IsEmpty {
		return "\n"
	}
	if i.IsComment {
		return fmt.Sprintf("# %s\n", i.Val)
	}
	val := i.Val
	if i.Quote != "" {
		val = escapeQuotedValue(val, i.Quote)
	}
	return fmt.Sprintf("%s=%s%s%s\n", i.Key, i.Quote, val, i.Quote)
}

func escapeQuotedValue(val string, quote string) string {
	val = strings.ReplaceAll(val, `\`, `\\`)
	val = strings.ReplaceAll(val, quote, `\`+quote)
	return val
}
