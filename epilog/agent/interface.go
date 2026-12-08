package agent

import (
	"io"

	"github.com/k20ku/epilog/epilog/membership"
)

type AgentHandler interface {
	membership.Handler
	io.Closer
}
