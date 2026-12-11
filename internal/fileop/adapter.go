package fileop

import (
	"bufio"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/oxio/kvf/v2/internal/lock"
)

type FileAdapter interface {
	ReadByLine(lineCallback ReaderFunc) error
	EnsureReadByLine(lineCallback ReaderFunc) error
	EnsureUpdate(
		readCallback ReaderFunc,
		updateCallback UpdateFunc,
		writeCallback WriterFunc,
	) error
	EnsureWrite(writeCallback WriterFunc) error
}

type ReaderFunc func(line string) error
type UpdateFunc func() error
type WriterFunc func(writer *bufio.Writer) (bytesWritten int64, err error)

type DefaultAdapter struct {
	filePath                string
	noErrOnInaccessibleFile bool
}

var _ FileAdapter = &DefaultAdapter{}

func NewFileAdapter(filePath string, noErrOnInaccessibleFile bool) *DefaultAdapter {
	return &DefaultAdapter{
		filePath:                filePath,
		noErrOnInaccessibleFile: noErrOnInaccessibleFile,
	}
}

func (adapter *DefaultAdapter) ReadByLine(lineCallback ReaderFunc) (retErr error) {
	l, err := lock.New(adapter.filePath)
	if err != nil {
		return err
	}
	defer func() {
		if releaseErr := l.Release(); releaseErr != nil && retErr == nil {
			retErr = releaseErr
		}
	}()

	fp, err := os.Open(adapter.filePath)
	if err != nil {
		if adapter.noErrOnInaccessibleFile && (os.IsNotExist(err) || os.IsPermission(err)) {
			return nil
		}
		return err
	}
	defer func() {
		if closeErr := fp.Close(); closeErr != nil && retErr == nil {
			retErr = closeErr
		}
	}()

	return adapter.readLine(fp, lineCallback)
}

func (adapter *DefaultAdapter) EnsureReadByLine(lineCallback ReaderFunc) (retErr error) {
	l, err := lock.New(adapter.filePath)
	if err != nil {
		return err
	}
	defer func() {
		if releaseErr := l.Release(); releaseErr != nil && retErr == nil {
			retErr = releaseErr
		}
	}()

	fp, err := os.OpenFile(adapter.filePath, os.O_RDONLY|os.O_CREATE, 0644)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := fp.Close(); closeErr != nil && retErr == nil {
			retErr = closeErr
		}
	}()

	return adapter.readLine(fp, lineCallback)
}

func (adapter *DefaultAdapter) readExistingFile(lineCallback ReaderFunc) (retErr error) {
	fp, err := os.Open(adapter.filePath)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := fp.Close(); closeErr != nil && retErr == nil {
			retErr = closeErr
		}
	}()

	return adapter.readLine(fp, lineCallback)
}

func (adapter *DefaultAdapter) readLine(r io.Reader, lineCallback ReaderFunc) error {
	reader := bufio.NewReader(r)
	for {
		line, readErr := reader.ReadString('\n')
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return readErr
		}

		if len(line) > 0 || readErr == nil {
			line = strings.TrimSuffix(line, "\n")
			line = strings.TrimSuffix(line, "\r")
			if err := lineCallback(line); err != nil {
				return err
			}
		}

		if errors.Is(readErr, io.EOF) {
			return nil
		}
	}
}

func (adapter *DefaultAdapter) EnsureUpdate(
	readCallback ReaderFunc,
	updateCallback UpdateFunc,
	writeCallback WriterFunc,
) (retErr error) {
	l, err := lock.New(adapter.filePath)
	if err != nil {
		return err
	}
	defer func() {
		if releaseErr := l.Release(); releaseErr != nil && retErr == nil {
			retErr = releaseErr
		}
	}()

	perm := os.FileMode(0644)
	if info, err := os.Stat(adapter.filePath); err == nil {
		perm = info.Mode().Perm()
		if err := adapter.readExistingFile(readCallback); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}

	if err := updateCallback(); err != nil {
		return err
	}

	return adapter.writeAtomically(perm, writeCallback)
}

func (adapter *DefaultAdapter) EnsureWrite(writeCallback WriterFunc) (retErr error) {
	l, err := lock.New(adapter.filePath)
	if err != nil {
		return err
	}
	defer func() {
		if releaseErr := l.Release(); releaseErr != nil && retErr == nil {
			retErr = releaseErr
		}
	}()

	perm := os.FileMode(0644)
	if info, err := os.Stat(adapter.filePath); err == nil {
		perm = info.Mode().Perm()
	} else if !os.IsNotExist(err) {
		return err
	}

	return adapter.writeAtomically(perm, writeCallback)
}

func (adapter *DefaultAdapter) writeAtomically(perm os.FileMode, writeCallback WriterFunc) error {
	dir := filepath.Dir(adapter.filePath)
	tmp, err := os.CreateTemp(dir, ".kvf-tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}

	writer := bufio.NewWriter(tmp)
	if _, err := writeCallback(writer); err != nil {
		_ = tmp.Close()
		return err
	}

	if err := writer.Flush(); err != nil {
		_ = tmp.Close()
		return err
	}

	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}

	if err := tmp.Close(); err != nil {
		return err
	}

	if err := os.Rename(tmpPath, adapter.filePath); err != nil {
		return err
	}
	cleanup = false

	return nil
}
