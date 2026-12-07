package repl

import (
	"io"

	"github.com/k20ku/epilog/server"
)

type CommitLog interface {
	server.CommitLog

	Reader() io.Reader
	Restore(r io.ReadCloser) error
}
