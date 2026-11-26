package repl

import (
	"github.com/hashicorp/raft"
	"github.com/k20ku/epilog/log"
)

type Config struct {
	Raft struct {
		raft.Config
		StreamLayer *raft.StreamLayer
		Bootstrap   bool
	}
	Segment log.SegmentConfig
}
