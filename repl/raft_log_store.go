package repl

import (
	"errors"
	"fmt"

	"github.com/hashicorp/raft"
	api "github.com/k20ku/epilog/gen/go/log/v1"
	"github.com/k20ku/epilog/server"
)

var _ raft.LogStore = (*LogStore)(nil)

// LogStoreBackend is what LogStore needs from the log that stores Raft's own
// entries. It is a different instance from the FSM's log: Reader and Restore
// are never used on it, and Truncate/TruncateSuffix are never used on the
// FSM's log.
//
// Raft indexes start at 1, so the log must be created with an initial
// offset of 1 (see CommitLog.HighestOffset for why).
type LogStoreBackend interface {
	server.CommitLog

	LowestOffset() (uint64, error)
	HighestOffset() (uint64, error)

	// Truncate removes records from the FRONT of the log. It backs log
	// compaction after a snapshot (DeleteRange(first, max)).
	//
	//   - Records with offset > lowest are never removed.
	//   - Records with offset <= lowest MAY remain: the removal granularity
	//     is implementation-defined. Callers must not rely on every record
	//     <= lowest being gone; they may only rely on LowestOffset()
	//     reflecting what is left.
	//   - The offset of the next Append is unchanged, and the log stays
	//     appendable, even when lowest >= HighestOffset().
	//   - lowest below LowestOffset(), or an empty log, is a no-op returning
	//     nil. Calling it repeatedly with the same argument is safe.
	//   - On success the removal is durable.
	//   - It is not all-or-nothing, but it removes the oldest records first.
	//     After an error or a crash the remaining records are still
	//     contiguous and readable.
	Truncate(lowest uint64) error

	// TruncateSuffix removes records from the BACK of the log. It backs
	// DeleteRange(min, last), which a follower issues when its entries
	// conflict with the leader's.
	//
	//   - It is exact: every record with offset >= from is removed and every
	//     record with offset < from is untouched and still readable.
	//   - Afterwards the next Append receives offset `from`, and
	//     HighestOffset() is from-1 (or the log is empty, see below).
	//   - If from <= LowestOffset() the log becomes empty and is re-based
	//     at `from`: LowestOffset() == from, and the next Append gets `from`.
	//   - If from is greater than the offset the next Append would receive,
	//     there is nothing to remove: it is a no-op returning nil. It never
	//     moves the next offset forward (no gaps are created).
	//   - It is all-or-nothing, including across a crash. After an error or
	//     a crash, reopening the log yields either the complete old log or
	//     the complete new one, never a state where some records < from are
	//     missing, or where records >= from are readable after a success.
	//   - On success the result is durable.
	//   - It is safe for concurrent use. Reads block while it runs.
	TruncateSuffix(from uint64) error
}

type LogStore struct {
	backend LogStoreBackend
}

// NOTE: raft.LogStore requires 0 for no entry.

// GetLog implements [raft.LogStore].
func (s *LogStore) GetLog(index uint64, log *raft.Log) error {
	record, err := s.backend.Read(index)
	if err != nil {
		err, ok := errors.AsType[server.ErrOffsetOutOfRange](err)
		if ok {
			return raft.ErrLogNotFound
		}
		return fmt.Errorf("LogStore read index %d: %w", index, err)
	}
	log.Data = record.Value
	log.Index = record.Offset
	// log.Type = raft.LogType(record.Type)
	// log.Term = record.Term
	return nil
}

// DeleteRange implements [raft.LogStore].
func (s *LogStore) DeleteRange(min uint64, max uint64) error {
	last, first, err := s.GetBounds()
	if err != nil {
		return fmt.Errorf("delete range: %w", err)
	}

	switch {
	case last == first:
		// Empty log: nop and return nil
		return nil
	case max >= last:
		// Suffix delete: a follower drops entries that conflict with leader's.
		// Must be exact: everything >= min has to go.
		// The next appended index becomes min.
		return s.backend.TruncateSuffix(min)
	case min <= first:
		// Prefix delete: log compaction after a snapshot.
		return s.backend.Truncate(max)
	default:
		// raft never deletes the middle of the log.
		return fmt.Errorf("delete range [%d, %d]: middle deletion is not supported: %w", min, max, err)
	}
}

// FirstIndex implements [raft.LogStore].
func (s *LogStore) FirstIndex() (uint64, error) {
	high, low, err := s.GetBounds()
	if err != nil {
		return 0, err
	}
	if high < low {
		return 0, nil
	}
	return low, nil
}

// LastIndex implements [raft.LogStore].
func (s *LogStore) LastIndex() (uint64, error) {
	high, low, err := s.GetBounds()
	if err != nil {
		return 0, err
	}
	if high < low {
		return 0, nil
	}
	return high, nil
}

// StoreLog implements [raft.LogStore].
func (s *LogStore) StoreLog(log *raft.Log) error {
	return s.StoreLogs([]*raft.Log{log})
}

// StoreLogs implements [raft.LogStore].
func (s *LogStore) StoreLogs(logs []*raft.Log) error {
	for _, l := range logs {
		next, err := s.NextIndex()
		if err != nil {
			return err
		}
		if next != l.Index {
			// if l.Index > next && (all the local entries behind the snapshot) {
			//   RestoreBackendLog()
			//   baseOffset = l.Index
			// }
			return fmt.Errorf("store logs: expected index %d, got %d: %w", next, l.Index, err)
		}
		off, err := s.backend.Append(&api.Record{Value: l.Data /*, Term: l.Term,  Type: l.Term */})
		if err != nil {
			return err
		}
		// invariance: Append must have used the expected offset
		if off != l.Index {
			return fmt.Errorf("store logs: ")
		}
	}
	return nil
}

// NextIndex returns the index the next appended entry must have.
//
// Empty log: LowestOffset (the offset the next Append receives).
// Otherwise: the last index + 1.
func (s *LogStore) NextIndex() (uint64, error) {
	high, low, err := s.GetBounds()
	if err != nil {
		return 0, err
	}
	if high < low {
		return 0, nil
	}
	return high + 1, nil
}

func (s *LogStore) GetBounds() (high, low uint64, err error) {
	if low, err = s.backend.LowestOffset(); err != nil {
		return 0, 0, fmt.Errorf("log store lowest offset: %w", err)
	}
	if high, err = s.backend.HighestOffset(); err != nil {
		return 0, 0, fmt.Errorf("log store highest offset: %w", err)
	}
	return high, low, nil
}
