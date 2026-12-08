// Package repl defines replication logic of commit log.
package repl

import (
	"errors"
	"fmt"
	"io"

	"github.com/hashicorp/raft"
	api "github.com/k20ku/epilog/gen/go/log/v1"
	"google.golang.org/protobuf/proto"
)

// RequestType represents multiple commands applied to the Raft's finite state-machine
//
//   - AppendRequest
type RequestType uint8

const (
	AppendRequestType RequestType = iota
)

//
//  - A fsm applies to the commands
//  - A log store Raft stores the commands
//  - A stable store that Raft stores cluster's conf (addresses).
//  - A snapshot store where Raft stores snapshot
//  - A transport that Raft's connect with server's peers.

type LogFSMSnapshotter interface {
	Append(*api.Record) (uint64, error)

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
	Restore(io.Reader) error
}

var _ raft.FSM = (*LogFSM)(nil)

type LogFSM struct {
	snapshotter LogFSMSnapshotter
}

// Apply is called once a raft.Log entry is committed by a majority of the cluster.
//
// Apply should apply the entry to the LogFSM. Apply must be deterministic and
// produce the same result on all peers in the cluster.
//
// The returned value is returned to the client as the raft.ApplyFuture.Response.
//
// An entry's first byte represents RequestType. By RequestTypes, Apply switches.
//
//   - AppendRequestType: appends data to the local commit log and
//     returns gRPC *api.ProduceResponse if successful
//     else error
func (fsm *LogFSM) Apply(entry *raft.Log) interface{} {
	data := entry.Data
	// avoid panic in getting index
	if len(data) == 0 {
		return errors.New("fsm Apply: empty entry")
	}
	reqType := RequestType(data[0])
	switch reqType {
	case AppendRequestType:
		return logAppendsBytes(fsm.snapshotter, data[1:])
	default:
		return nil
	}
}

func logAppendsBytes(log LogFSMSnapshotter, b []byte) interface{} {
	var req api.ProduceRequest
	err := proto.Unmarshal(b, &req)
	if err != nil {
		return fmt.Errorf("fsm marchal request: %w", err)
	}

	offset, err := log.Append(req.Record)
	if err != nil {
		return fmt.Errorf("fsm append to log: %w", err)
	}

	return &api.ProduceResponse{Offset: offset}
}

// Snapshot returns an raft.FSMSnapshot that represents a point-in-time
// snapshot of the FMS's state.
//
// raft.FSMSnapshot is used:
//   - to support log compaction
//   - to restore the LogFSM to a previous state,
//   - to bring out-of-date followers up to a recent raft.log index.
//
// The Snapshot implementation should return quickly, because Apply can not
// be called while Snapshot is running. Generally this means Snapshot should
// only capture a pointer to the state, and any expensive IO should happen
// as part of raft.FSMSnapshot.Persist.
//
// Apply and Snapshot are always called from the same thread, but Apply will
// be called concurrently with raft.FSMSnapshot.Persist. This means the LogFSM should
// be implemented to allow for concurrent updates while a snapshot is happening.
//
// Clients of this library should make no assumptions about whether a returned
// Snapshot() will actually be stored by Raft. In fact it's quite possible that
// any Snapshot returned by this call will be discarded, and that
// raft.FSMSnapshot.Persist will never be called. Raft will always call
// raft.FSMSnapshot.Release however.
func (fsm *LogFSM) Snapshot() (raft.FSMSnapshot, error) {
	reader := fsm.snapshotter.Reader()
	return &LogFSMSnapshot{reader: reader}, nil
}

var _ raft.FSMSnapshot = (*LogFSMSnapshot)(nil)

// LogFSMSnapshot is returned by an LogFSM in response to a Snapshot.
//
// It must be safe to invoke LogFSMSnapshot methods with concurrent calls to Apply.
type LogFSMSnapshot struct {
	reader io.Reader
}

// Persist should dump all necessary state to the WriteCloser 'sink',
// and call sink.Close() when finished or call sink.Cancel() on error.
func (s *LogFSMSnapshot) Persist(sink raft.SnapshotSink) error {
	if _, err := io.Copy(sink, s.reader); err != nil {
		return errors.Join(
			sink.Cancel(),
			fmt.Errorf("snapshot copy from reader: %w", err))
	}
	return sink.Close()
}

// Release is invoked when we are finished with the snapshot.
func (*LogFSMSnapshot) Release() {}

// Restore is used to restore an FSM from a snapshot. It is not called
// concurrently with any other command. The FSM must discard all previous
// state before restoring the snapshot.
func (fsm *LogFSM) Restore(rc io.ReadCloser) error {
	// https://github.com/hashicorp/nomad/blob/99fa2774301199ee20e661c7c1832a6ee1d5c553/helper/raftutil/fsm.go#L101
	//  err = fsm.Restore(source)
	//	source.Close()
	//
	// https://github.com/hashicorp/raft/blob/dd4346dbb127604c840301273c1441db09728bad/fsm.go#L277
	// defer func() { _ = source.Close() }()
	// if err := fsm.Restore(crc); err != nil {
	// 	return err
	// }
	// https://github.com/hashicorp/nomad/blob/d7d6b9c2844222284be750cc647d8c363498c5b4/nomad/fsm.go#L1589-L1590
	// raft also closes rc after Restore returns; closing here is redundant
	// but harmless, and keeps Restore safe to call outside of raft.
	defer func() { _ = rc.Close() }()
	if err := fsm.snapshotter.Restore(rc); err != nil {
		return fmt.Errorf("fsm restore log: %w", err)
	}
	return nil
}
