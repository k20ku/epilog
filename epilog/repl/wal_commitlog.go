package repl

import (
	"context"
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
	wlog *wal.Log
}

// Close implements [CommitLog].
func (w *walLog) Close() error {
	return w.wlog.Close()
}

// ApplyAppend implements [CommitLog].
func (w *walLog) ApplyAppend(record *logv1.Record) (uint64, error) {
	panic("unimplemented")
}

func NewWalCommitLogLog(dir string, config wal.Config) (CommitLog, error) {
	wallog, err := wal.NewLog(dir, config)
	if err != nil {
		return nil, err
	}
	return &walLog{
		wlog: wallog,
	}, nil
}

// Read implements [CommitLog].
func (w *walLog) Read(ctx context.Context, off uint64) (*logv1.Record, error) {
	return server.WalCommitLogRead(ctx, w.wlog, off, nil)
}

// Reader implements [CommitLog].
func (w *walLog) Reader() io.Reader {
	return w.wlog.Reader()
}

// Read implements [CommitLog].
func (w *walLog) Restore(r io.Reader) error {
	err := w.wlog.Restore(r)
	if errors.Is(err, wal.ErrInstanceUnrecoverable) {
		return fmt.Errorf("%w: %w", ErrUnrecoverable, err)
	}
	return err
}
