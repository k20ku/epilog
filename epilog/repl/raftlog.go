package repl

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/hashicorp/raft"
	"github.com/k20ku/epilog/epilog/server"
	api "github.com/k20ku/epilog/gen/go/log/v1"
)

var _ server.CommitLog = (*RaftLog)(nil)

type RaftLog struct {
	config Config
	node   *RaftNode
	clog   CommitLog
}

func NewRaftLog(
	config Config,
	clog CommitLog,
	logs raft.LogStore,
	stable raft.StableStore,
	snaps raft.SnapshotStore,
	trans raft.Transport,
	logger *slog.Logger,
) (*RaftLog, error) {
	logger = logger.With(slog.String("compoment", "repl"))
	fsm := &LogFSM{log: clog}
	node, err := NewRaftNode(config.Raft, fsm, logs, stable, snaps, trans, logger)
	if err != nil {
		return nil, fmt.Errorf("new raft log: %w", err)
	}
	return &RaftLog{config: config, node: node}, nil
}

// Read reads offset off from the local log. It only returns committed records,
// but a follower may lag behind the leader, so a record the leader has
// already acknowledged can be reported as ErrOffsetOutOfRange here.
// Callers that tail the log should treat that error as "not yet" and retry.
// Read implements [server.CommitLog].
func (rl *RaftLog) Read(ctx context.Context, off uint64) (*api.Record, error) {
	return rl.clog.Read(ctx, off)
}

// Append implements [server.CommitLog].
func (rl *RaftLog) Append(ctx context.Context, record *api.Record) (uint64, error) {
	cmd, err := EncodeCommand(AppendRequestType, record)
	if err != nil {
		return 0, fmt.Errorf("raft log append: %w", err)
	}

	res, err := rl.node.Apply(cmd)
	if err != nil {
		return 0, rl.toServer(err)
	}

	resp, ok := res.(*api.ProduceResponse)
	if !ok {
		return 0, fmt.Errorf("unexpected fsm response %T", res)
	}

	return resp.Offset, nil
}

// toServerError maps raft's errors onto the errors the server layer
// understands. Anything else is returned unchanged.
func (rl *RaftLog) toServer(err error) error {
	switch {
	case errors.Is(err, raft.ErrNotLeader):
		leader, _ := rl.node.raft.LeaderWithID() // address; empty during an election
		return server.ErrNotLeader{Leader: string(leader)}
	case errors.Is(err, raft.ErrLeadershipLost),
		errors.Is(err, raft.ErrLeadershipTransferInProgress),
		errors.Is(err, raft.ErrEnqueueTimeout),
		errors.Is(err, raft.ErrRaftShutdown):
		return server.ErrNotLeader{}
	default:
		return err
	}
}
