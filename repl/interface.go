package repl

import (
	"io"

	"github.com/k20ku/epilog/server"
)

// CommitLog is the local, durable log that the Raft layer replicates into.
//
// It extends server.CommitLog (Append and Read) with what snapshotting,
// restoring and the raft.LogStore adapter need.
//
// All methods must be safe for concurrent use. Implementations are expected
// to be the real log package and the in-memory fake used by tests; both must
// satisfy the contract below, and the contract is what the FSM tests rely on.
type CommitLog interface {
	server.CommitLog

	Reader() io.Reader

	Restore(r io.Reader) error
}
