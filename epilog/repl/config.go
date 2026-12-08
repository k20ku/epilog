package repl

import (
	"time"
)

type Config struct {
	LocalID   string
	Bootstrap bool
	DataDir   string // used by DiskDeps only

	ApplyTimeout       time.Duration
	HeartbeatTimeout   time.Duration // zero means raft's default
	ElectionTimeout    time.Duration
	LeaderLeaseTimeout time.Duration
	CommitTimeout      time.Duration
	SnapshotThreshold  uint64
	SnapshotInterval   time.Duration
	TrailingLogs       uint64
}
