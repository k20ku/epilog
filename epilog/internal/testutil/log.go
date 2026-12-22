package testutil

import (
	"log/slog"
	"testing"

	"github.com/k20ku/epilog/epilog/log/wal"
	"github.com/k20ku/epilog/epilog/server"
	"github.com/stretchr/testify/require"
)

func NewWalCommitLog(t *testing.T) (
	clog server.CommitLog,
	closeLog func(),
) {
	t.Helper()

	dir := t.TempDir()
	wlog, err := wal.NewLog(dir, wal.NewConfig())
	require.NoErrorf(t, err, "new log at %d", dir)
	clog = server.NewWalCommitLog(wlog, slog.New(slog.DiscardHandler))
	return clog, func() { _ = wlog.Close() }
}
