package repl

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/hashicorp/raft"
	"github.com/hashicorp/serf/serf"
)

type RaftNode struct {
	config RaftNodeConfig
	raft   *raft.Raft
	logger *slog.Logger
}

func NewRaftNode(
	config RaftNodeConfig,
	fsm raft.FSM,
	logs raft.LogStore,
	stable raft.StableStore,
	snaps raft.SnapshotStore,
	trans raft.Transport,
	logger *slog.Logger,
) (*RaftNode, error) {
	logger = logger.With(slog.String("component", "repl"))
	rc, err := config.RaftConfig()
	// Fail early with a clear error on invalid settings.
	if err != nil {
		return nil, fmt.Errorf("raft node: invalid raft config: %w", err)
	}
	r, err := raft.NewRaft(rc, fsm, logs, stable, snaps, trans)
	if err != nil {
		return nil, fmt.Errorf("raft node: new raft: %w", err)
	}
	if config.Bootstrap {
		hasState, err := raft.HasExistingState(logs, stable, snaps)
		if err != nil {
			return nil, fmt.Errorf("raft node: bootstrap raft: %w", err)
		}
		if !hasState {
			cfg := raft.Configuration{
				Servers: []raft.Server{{
					ID: raft.ServerID(config.LocalID),
				}},
			}
			if err := r.BootstrapCluster(cfg).Error(); err != nil {
				return nil, fmt.Errorf("raft node: bootstrap raft: %w", err)
			}
		}
	}
	return &RaftNode{config: config, raft: r, logger: logger}, nil
}

func (r *RaftNode) Apply(cmd []byte) (any, error) {
	applyFuture := r.raft.Apply(cmd, r.config.ApplyTimeout)
	if err := applyFuture.Error(); err != nil { // raft level: not leader, timeout, ...
		return nil, err
	}
	if err, ok := applyFuture.Response().(error); ok { // FSM level: Apply returned an error
		return nil, err
	}
	return applyFuture.Response(), nil
}

func (r *RaftNode) HandleSerf(e serf.Event) {
	switch e.EventType() {
	case serf.EventMemberJoin:
		for _, m := range e.(serf.MemberEvent).Members {
			id := m.Name
			addr := m.Addr.String()
			if err := r.addToVoters(id, addr); err != nil {
				r.logger.Error(
					"add voter",
					slog.String("ID", id),
					slog.String("Addr", addr),
					slog.Any("error", err),
				)
			}
		}
	case serf.EventMemberLeave:
		for _, m := range e.(serf.MemberEvent).Members {
			id := m.Name
			if err := r.leave(id); err != nil {
				r.logger.Error(
					"leave",
					slog.String("ID", id),
					slog.Any("error", err),
				)
			}
		}
	}
}

func (r *RaftNode) addToVoters(
	id, addr string,
) error {
	configFuture := r.raft.GetConfiguration()
	if err := configFuture.Error(); err != nil {
		return fmt.Errorf("raft node: get raft config: %w", err)
	}
	joinedID := raft.ServerID(id)
	joinedAddr := raft.ServerAddress(addr)
	for _, srv := range configFuture.Configuration().Servers {
		if srv.ID == joinedID && srv.Address == joinedAddr {
			// Server already joined
			return nil
		}
		// Remove only a different server that holds the same address.
		// A same-ID server with a new address is updated by raft.AddVoter
		if srv.ID != joinedID && srv.Address == joinedAddr {
			removeFuture := r.raft.RemoveServer(srv.ID, 0, r.config.EnqueueTimeout)
			if err := removeFuture.Error(); err != nil {
				return fmt.Errorf("raft node: remove serverID=%s: %w", srv.ID, err)
			}
		}
	}
	addFuture := r.raft.AddVoter(joinedID, joinedAddr, 0, r.config.EnqueueTimeout)
	if err := addFuture.Error(); err != nil {
		return fmt.Errorf("raft node: addVoter serverID=%s: %w", joinedID, err)
	}
	return nil
}

func (r *RaftNode) leave(id string) error {
	removeFuture := r.raft.RemoveServer(raft.ServerID(id), 0, r.config.EnqueueTimeout)
	return removeFuture.Error()
}

func (r *RaftNode) WaitForLeader(ctx context.Context) error {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if leader := r.raft.Leader(); leader != "" {
				return nil
			}
		}
	}
}

// Shutdown stops Raft and waits for its goroutines to exit.
// It does not close the log store, stable store, snapshot store or the
// commit log: whoever created them owns them and must close them
// after Shutdown returns.
func (r *RaftNode) Shutdown() error {
	return r.raft.Shutdown().Error()
}
