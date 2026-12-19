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

func (l *Log) buildSnapshotLog(r io.Reader, tmpDir string) error {
	panic("unimplemented")
}
