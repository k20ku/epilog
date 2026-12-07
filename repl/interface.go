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

	// Reader returns a reader over the whole log in the snapshot format.
	//
	//   - The content is fixed at the time Reader is called: records appended
	//     afterwards must NOT appear in it. Raft persists a snapshot
	//     concurrently with Apply, so a moving snapshot would be restored
	//     with duplicates.
	//   - The format is private to the implementation. The only guarantee is
	//     that Restore accepts what Reader produced, from any instance of the
	//     same implementation.
	//   - Read errors are reported through the returned reader's Read.
	//   - An empty log yields an empty reader (immediate io.EOF).
	Reader() io.Reader

	// Restore replaces the entire log with the snapshot read from r.
	//
	//   - r must be in the format produced by Reader. Restore reads r until
	//     io.EOF and does NOT close it; the caller owns r.
	//   - After success, the log contains exactly the snapshot's records and
	//     every record keeps the offset it had at the snapshot source. The
	//     next Append is assigned the offset right after the last restored
	//     record. An empty snapshot results in an empty log.
	//   - It is all-or-nothing: if Restore returns an error (truncated or
	//     corrupt data, I/O error), the previous contents must remain
	//     readable and appendable.
	//   - Concurrent readers and writers either see the old log or the new
	//     one, never a mix.
	Restore(r io.Reader) error

	// LowestOffset returns the offset of the oldest record that can be read.
	//
	// On an empty log it returns the offset the next Append will receive,
	// so that HighestOffset() < LowestOffset() holds.
	LowestOffset() (uint64, error)

	// HighestOffset returns the offset of the newest record.
	//
	// On an empty log it returns 0 with a nil error. An empty log is
	// therefore detected by HighestOffset() < LowestOffset(), which only
	// works when the initial offset is at least 1. Raft's log starts at
	// index 1 for this reason; do not use a zero-based log here.
	HighestOffset() (uint64, error)
}
