package wal

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const (
	restoreDirSuffix = ".store"
	oldDirSuffix     = ".old"
)

func (l *Log) Restore(r io.Reader) error {
	dir := l.Dir
	tmpDir := dir + restoreDirSuffix
	oldDir := dir + oldDirSuffix

	if err := errors.Join(
		os.RemoveAll(tmpDir),
		os.RemoveAll(oldDir),
	); err != nil {
		return fmt.Errorf("log restore: clean leftovers: %w", err)
	}

	// Abort: drop half-built log unless it was replaced.
	committed := false
	defer func() {
		if !committed {
			_ = os.RemoveAll(tmpDir)
		}
	}()

	if err := l.buildSnapshotLog(r, tmpDir); err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.replaceDir(tmpDir, oldDir); err != nil {
		return err
	}
	committed = true
	return nil
}

func (l *Log) replaceDir(tmpDir string, oldDir string) error {
	dir := l.Dir

	var closeErrs []error
	for _, s := range l.segments {
		closeErrs = append(closeErrs, s.Close())
	}
	if err := errors.Join(closeErrs...); err != nil {
		return l.reopen(fmt.Errorf("log store: close old segments: %w", err))
	}

	if err := os.Rename(dir, oldDir); err != nil {
		return l.reopen(fmt.Errorf("log restore: move old dir: %w", err))
	}
	if err := os.Rename(tmpDir, dir); err != nil {
		rollbackErr := os.Rename(oldDir, dir)
		return l.reopen(errors.Join(
			fmt.Errorf("log restore: install new dir: %w", err),
			rollbackErr,
		))
	}
	if err := dirSync(filepath.Dir(dir)); err != nil {
		return l.reopen(fmt.Errorf("%w: fsync parent dir: %w", ErrInstanceUnrecoverable, err))
	}
	if err := l.reopen(nil); err != nil {
		return fmt.Errorf("%w: %w", ErrInstanceUnrecoverable, err)
	}

	// Best effort cleanup; oldDir removed again on next start
	_ = os.RemoveAll(oldDir)
	return nil
}

// reopen drops all in-memory segments and loads whatever is in l.Dir.
// It returns cause joined with any error from resetuping.
// The caller MUST hold l.mu for writing.
func (l *Log) reopen(cause error) error {
	panic("unimplemented")
}

func (l *Log) buildSnapshotLog(r io.Reader, tmpDir string) (err error) {
	// Upper bound for a single record. Guards against a corrupted length
	// prefix causing unbounded memory allocation.
	maxRecordSize := int64(l.Segment.MaxStoreBytes)
	_ = maxRecordSize
	//		if size > maxRecordSize {
	//			return fmt.Errorf("log restore: record size %d exceeds limit %d", size, maxRecordSize)
	//		}

	var nl *Log
	defer func() {
		if err != nil && nl != nil {
			_ = nl.Close()
		}
	}()

	sizeBuf := make([]byte, lenWidth)
	for {
		if _, rerr := io.ReadFull(r, sizeBuf); rerr == io.EOF {
			break
		} else if rerr != nil {
			return fmt.
		}

	}
	panic("unimplemented")
}
