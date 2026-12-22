package repl

import (
	"errors"
	"fmt"
	"time"

	"github.com/hashicorp/raft"
)

type Config struct {
	DataDir string // used by DiskDeps only
	Raft    RaftNodeConfig
}

type RaftNodeConfig struct {
	LocalID   string
	Bootstrap bool

	ApplyTimeout       time.Duration
	HeartbeatTimeout   time.Duration // zero means raft's default
	ElectionTimeout    time.Duration
	LeaderLeaseTimeout time.Duration
	CommitTimeout      time.Duration
	// EnqueueTimeout bounds only the time to enqueue an Apply or
	// a configuration change on the leader. It does not bound
	// commit; use ctx for that.
	EnqueueTimeout    time.Duration
	SnapshotThreshold uint64
	SnapshotInterval  time.Duration
	TrailingLogs      uint64
}

// raftConfig converts Config into raft.Config, filling only the fields
// that are set so that raft's defaults apply to zero values.
func (c RaftNodeConfig) RaftConfig() (*raft.Config, error) {
	rc := raft.DefaultConfig()
	if c.LocalID == "" {
		return nil, errors.New("repl: LocalID is required")
	}
	rc.LocalID = raft.ServerID(c.LocalID)
	if c.HeartbeatTimeout > 0 {
		rc.HeartbeatTimeout = c.HeartbeatTimeout
	}
	if c.ElectionTimeout > 0 {
		rc.ElectionTimeout = c.ElectionTimeout
	}
	if c.LeaderLeaseTimeout > 0 {
		rc.LeaderLeaseTimeout = c.LeaderLeaseTimeout
	}
	if c.CommitTimeout > 0 {
		rc.CommitTimeout = c.CommitTimeout
	}
	if c.SnapshotThreshold > 0 {
		rc.SnapshotThreshold = c.SnapshotThreshold
	}
	if c.SnapshotInterval > 0 {
		rc.SnapshotInterval = c.SnapshotInterval
	}
	if c.TrailingLogs > 0 {
		rc.TrailingLogs = c.TrailingLogs
	}
	if err := raft.ValidateConfig(rc); err != nil {
		return nil, fmt.Errorf("repl: init config: %w", err)
	}
	return rc, nil
}
