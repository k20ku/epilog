package repl

import (
	"github.com/hashicorp/raft"
)

type Config struct {
	Raft struct {
		raft.Config
		Bootstrap bool
	}
	/*
		Log struct {
			InitialOffset uint64
		}
	*/
}
