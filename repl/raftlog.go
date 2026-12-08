package repl

import (
	"log/slog"

	"github.com/hashicorp/raft"
	api "github.com/k20ku/epilog/gen/go/log/v1"
)

type RaftLog struct {
	config      Config
	raft        *raft.Raft
	StreamLayer *raft.StreamLayer
}

func NewRaftLog(config Config, clog CommitLog, logs raft.LogStore, stable raft.StableStore, snaps raft.SnapshotStore, trans raft.Transport, logger *slog.Logger) (
	*RaftLog, error,
) {
	return &RaftLog{}, nil
}

func (rl *RaftLog) Append(record *api.Record) (uint64, error) {
	return 0, nil
}
