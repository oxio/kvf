package kvf

import (
	"bufio"
	"errors"
	"fmt"
	"github.com/oxio/kvf/v2/internal/fileop"
)

type Repo interface {
	Get(key string) (*Item, error)
	Set(item *Item) error
}

var _ Repo = &FileRepo{}

var (
	ErrItemNotFound = errors.New("item not found")
)

type FileRepo struct {
	adapter fileop.FileAdapter
	parser  *LineParser
}

func NewFileRepo(filePath string, noErrorOnInaccessibleFile bool) *FileRepo {
	return &FileRepo{
		adapter: fileop.NewFileAdapter(filePath, noErrorOnInaccessibleFile),
		parser:  NewLineParser(),
	}
}

// FindAllCollection reads the file once and returns all parsed items wrapped in
// an ItemCollection, allowing callers to look up multiple keys in a single pass
// via ItemCollection.Get without re-reading the file.
func (r *FileRepo) FindAllCollection() (*ItemCollection, error) {
	collection := NewItemCollection()
	err := r.adapter.ReadByLine(r.makeReader(collection))
	if err != nil {
		return nil, err
	}
	// Check if we ended in the middle of a multi-line value
	if r.parser.IsInMultiLine() {
		return nil, fmt.Errorf("unclosed multi-line value for key: %s", r.parser.GetCurrentKey())
	}
	return collection, nil
}

func (r *FileRepo) FindAll() (*[]*Item, error) {
	collection, err := r.FindAllCollection()
	if err != nil {
		return nil, err
	}
	return collection.Items, nil
}

func (r *FileRepo) Get(key string) (*Item, error) {
	if "" == key {
		return nil, fmt.Errorf("key is empty")
	}

	collection, err := r.FindAllCollection()
	if err != nil {
		return nil, err
	}

	for _, item := range *collection.Items {
		if item.IsEmpty || item.IsComment {
			continue
		}
		if item.Key == key {
			return item, nil
		}
	}

	return nil, ErrItemNotFound
}

// Set updates an existing item or appends a new item to the file.
func (r *FileRepo) Set(item *Item) error {
	return r.SetAll([]*Item{item})
}

// SetAll acquires the file lock once, reads existing items once, updates or
// appends all incoming items in order (preserving existing quotes when an
// incoming item's Quote is empty, and preserving comments and empty lines),
// and writes the file once.
func (r *FileRepo) SetAll(items []*Item) error {
	if len(items) == 0 {
		return nil
	}

	var collection = NewItemCollection()
	read := r.makeReader(collection)
	update := r.makeBatchUpdater(collection, items)
	write := r.makeWriter(collection)

	return r.adapter.EnsureUpdate(read, update, write)
}

// ReplaceAll acquires the file lock once and writes items as the complete
// contents of the file, discarding any previous keys without parsing the
// existing file.
func (r *FileRepo) ReplaceAll(items []*Item) error {
	var collection = NewItemCollection()
	for _, item := range items {
		if item == nil {
			continue
		}
		collection.Add(item)
	}
	write := r.makeWriter(collection)

	return r.adapter.EnsureWrite(write)
}

func (r *FileRepo) makeReader(collection *ItemCollection) fileop.ReaderFunc {
	r.parser.Reset()
	// Track the current multi-line item being accumulated
	var currentMultiLineItem *Item

	return func(line string) error {
		item, err := r.parser.Parse(line)
		if err != nil {
			return err
		}

		switch item.ParseState {
		case ParseStateMultiLineStart:
			// Start accumulating a multi-line value
			currentMultiLineItem = item
		case ParseStateMultiLineContinue:
			// Continue accumulating - update the value
			if currentMultiLineItem != nil {
				currentMultiLineItem.Val = item.Val
			}
		case ParseStateComplete:
			if currentMultiLineItem != nil {
				// Multi-line just completed - use the completed item's value
				currentMultiLineItem.Val = item.Val
				currentMultiLineItem.ParseState = ParseStateComplete
				*collection.Items = append(*collection.Items, currentMultiLineItem)
				currentMultiLineItem = nil
			} else {
				// Regular complete item
				*collection.Items = append(*collection.Items, item)
			}
		}
		return nil
	}
}

func (r *FileRepo) makeBatchUpdater(collection *ItemCollection, incomingItems []*Item) fileop.UpdateFunc {
	return func() error {
		if r.parser.IsInMultiLine() {
			return fmt.Errorf("unclosed multi-line value for key: %s", r.parser.GetCurrentKey())
		}

		keyIndex := make(map[string]int, len(*collection.Items))
		for idx, item := range *collection.Items {
			if item.IsEmpty || item.IsComment {
				continue
			}
			if _, exists := keyIndex[item.Key]; !exists {
				keyIndex[item.Key] = idx
			}
		}

		for _, incoming := range incomingItems {
			if incoming == nil {
				continue
			}
			if !incoming.IsEmpty && !incoming.IsComment {
				if idx, found := keyIndex[incoming.Key]; found {
					item := (*collection.Items)[idx]
					item.Val = incoming.Val
					if incoming.Quote != "" {
						item.Quote = incoming.Quote
					}
					(*collection.Items)[idx] = item
					continue
				}
			}
			copied := *incoming
			*collection.Items = append(*collection.Items, &copied)
			if !copied.IsEmpty && !copied.IsComment {
				keyIndex[copied.Key] = len(*collection.Items) - 1
			}
		}
		return nil
	}
}

func (r *FileRepo) makeWriter(collection *ItemCollection) fileop.WriterFunc {
	return func(writer *bufio.Writer) (bytesWritten int64, err error) {
		for _, item := range *collection.Items {
			var n, err = writer.WriteString(item.ToLine())
			bytesWritten += int64(n)
			if err != nil {
				return bytesWritten, err
			}
		}
		return bytesWritten, nil
	}
}
