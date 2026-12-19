package repl

import (
	"errors"
	"fmt"
	"io"

	"github.com/k20ku/epilog/epilog/log/wal"
	"github.com/k20ku/epilog/epilog/server"
	logv1 "github.com/k20ku/epilog/gen/go/log/v1"
)

var _ CommitLog = (*walLog)(nil)

// walLog adapts *wal.Log to fsmlog.FSMLog. It maps wal's own
// unrecoverable error to the one defined by the fsmlog contract, so
// that neither package has to import the other.
type walLog struct {
	commitlog server.CommitLog
	wallog    *wal.Log
}

func NewWalLog(dir string, config wal.Config) (CommitLog, error) {
	wallog, err := wal.NewLog(dir, config)
	if err != nil {
		return nil, err
	}
	commitlog := server.NewWalCommitLog(wallog)
	return &walLog{
		commitlog: commitlog,
		wallog:    wallog,
	}, nil
}

// Append implements [CommitLog].
func (w *walLog) Append(record *logv1.Record) (offset uint64, err error) {
	return w.commitlog.Append(record)
}

// Read implements [CommitLog].
func (w *walLog) Read(off uint64) (*logv1.Record, error) {
	return w.commitlog.Read(off)
}

// Reader implements [CommitLog].
func (w *walLog) Reader() io.Reader {
	return w.wallog.Reader()
}

// Read implements [CommitLog].
func (w walLog) Restore(r io.Reader) error {
	err := w.wallog.Restore(r)
	if errors.Is(err, wal.ErrInstanceUnrecoverable) {
		return fmt.Errorf("%w: %w", ErrUnrecoverable, err)
	}
	return err
}
