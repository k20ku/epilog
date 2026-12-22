package repl

import (
	"context"
	"io"

	api "github.com/k20ku/epilog/gen/go/log/v1"
)

// CommitLog is the local, durable log that the Raft layer replicates into.
//
// All methods must be safe for concurrent use. Implementations are expected
// to be the real log package and the in-memory fake used by tests; both must
// satisfy the contract below, and the contract is what the FSM tests rely on.
type CommitLog interface {
	// Read is the only part of server.CommitLog the Raft layer needs.
	// Writes must go through RaftLog.Append and reach the log via
	// FSMLog.ApplyAppend.
	Read(ctx context.Context, off uint64) (*api.Record, error)
	FSMLog
	io.Closer
}
