package repl

import (
	"time"

	"github.com/hashicorp/raft"
)

type RaftNode struct {
	raft *raft.Raft
}

func (r *RaftNode) Apply(cmd []byte, timeout time.Duration) (any, error) {
	future := r.raft.Apply(cmd, timeout)
	if future.Error() != nil { // raft level: not leader, timeout, ...
		return nil, future.Error()
	}
	if err, ok := future.Response().(error); ok { // FSM level: Apply returned an error
		return nil, err
	}
	return future.Response(), nil
}

func (*RaftNode) Join(id, addr string) error {
	panic("unimplemented")
}

func (*RaftNode) Leave(id string) error {
	panic("unimplemented")
}

func (*RaftNode) Failed() error {
	panic("unimplemented")
}
