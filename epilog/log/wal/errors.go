package wal

import (
	"errors"
	"fmt"
)

type ErrOffsetOutOfRange struct {
	Offset uint64
}

func (e ErrOffsetOutOfRange) Error() string {
	return fmt.Sprintf("wal: offset out of range: %d", e.Offset)
}

// ErrInstanceUnrecoverable is returned (wrapped) when the operation passed its
// point of no return and this Log instance can no longer be used.
// The data on disk may be intact; reopen the log with NewLog.
var ErrInstanceUnrecoverable = errors.New("wal: instance unrecoverable")
