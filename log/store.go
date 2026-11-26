package log

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"sync"
)

var (
	enc = binary.BigEndian // network endian

	// errors
	errSyncStoreFailed = errors.New("sync store failed")
	errStoreBroken     = errors.New("store file is broken")
)

const (
	lenWidth = 8 // 64 bit length
)

type RelativePosition uint64

type store struct {
	*os.File
	mu   sync.Mutex
	buf  *bufio.Writer
	size uint64
}

// simple wrapper API around a file,
// which has two major APIs: read and append.
func newStore(f *os.File) (*store, error) {
	fi, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("failed to init store: cannot get file size: %w", err)
	}

	size := uint64(fi.Size())
	return &store{
		File: f,
		size: size,
		buf:  bufio.NewWriter(f),
	}, nil
}

// Writes to the buffer instead of writing directly to the file
// so as to reducing syscalls.
// It returns number of bytes written and the beginning of the appended position.
func (s *store) Append(p []byte) (n uint64, pos uint64, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pos = s.size
	if err := binary.Write(s.buf, enc, uint64(len(p))); err != nil {
		return 0, 0, fmt.Errorf("failed to write number of bytes: %w", err)
	}
	w, err := s.buf.Write(p)
	if err != nil {
		return 0, 0, fmt.Errorf("failed to write bytes: %w", err)
	}
	w += lenWidth
	s.size += uint64(w)
	return uint64(w), pos, nil
}

// returns the record stored at the given position
// At end of store, error is io.EOF
func (s *store) Read(pos uint64) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.buf.Flush(); err != nil {
		return nil, fmt.Errorf("flush buffer: %w", err)
	}
	size := make([]byte, lenWidth)
	if _, err := s.File.ReadAt(size, int64(pos)); err != nil {
		return nil, err
	}
	b := make([]byte, enc.Uint64(size))
	if _, err := s.File.ReadAt(b, int64(pos+lenWidth)); err != nil {
		return nil, err
	}
	return b, nil
}

// ReadAt reads len(p) bytes from the File starting at byte offset off.
// It returns the number of bytes read and the error, if any.
// ReadAt always returns a non-nil error when n < len(b). At end of file, that error is io.EOF.
func (s *store) ReadAt(p []byte, off int64) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.buf.Flush(); err != nil {
		return 0, errSyncStoreFailed
	}
	return s.File.ReadAt(p, off)
}

// persists any buffered data before closing file.
func (s *store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.sync(); err != nil {
		return err
	}
	return s.File.Close()
}

// Sync this store to stable storage
// if sync is dailed, returns errSyncStoreFailed
func (s *store) Sync() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sync()
}

func (s *store) sync() error {
	if err := s.buf.Flush(); err != nil {
		return errSyncStoreFailed
	}
	if err := s.File.Sync(); err != nil {
		return errSyncStoreFailed
	}
	return nil
}

// flushedSize returns the number of bytes actually written to the file.
// The caller must hold s.mu.
func (s *store) flushedSize() uint64 {
	return s.size - uint64(s.buf.Buffered())
}

// LastPositionAbove returns the position where last position record begins
// error is
//   - errStoreBroken
//   - other I/O error
func (s *store) LastPositionAbove(pos uint64) (
	lastPos uint64, found bool, err error,
) {
	// The position is converted to int64 for ReadAt below.
	if pos > math.MaxInt64 {
		return 0,
			false,
			fmt.Errorf(
				"invalid position: %d: exceeds max file offset",
				pos,
			)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	// After the flush, s.size == the size of the file
	if err := s.buf.Flush(); err != nil {
		return 0, false, fmt.Errorf("failed to flush buffer: %w", err)
	}

	header := make([]byte, lenWidth)
	for pos < s.size {
		// The length prefix itself must fit in the remaining bytes.
		if s.size-pos < lenWidth {
			return lastPos, found, errStoreBroken
		}

		if _, err := s.File.ReadAt(header, int64(pos)); err != nil {
			if errors.Is(err, io.EOF) {
				// The file is shorter than s.size
				return lastPos, found, errStoreBroken
			}

			return lastPos, found, fmt.Errorf(
				"store failed to get last position above %d pos: %w", pos, err)

		}

		bodyPos := pos + lenWidth
		size := enc.Uint64(header)
		// Compare against the remaining bytes instead of adding size to pos,
		// so that a corrupted size cannot overflow uint64. The record body is
		// not read: it is enough to know that it fits in the store.
		if size > s.size-bodyPos {
			return lastPos, found, errStoreBroken
		}

		lastPos, found = pos, true
		pos += lenWidth + size
	}
	return lastPos, found, nil
}
