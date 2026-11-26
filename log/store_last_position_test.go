package log

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// encodeRecord builds the on-disk representation of one record:
// an lenWidth-byte length prefix followed by the payload.
// It is written independently of store.Append so that these tests
// do not depend on the code path that LastPositionAbove is meant to recover.
func encodeRecord(payload []byte) []byte {
	b := make([]byte, int(lenWidth)+len(payload))
	enc.PutUint64(b, uint64(len(payload)))
	copy(b[int(lenWidth):], payload)
	return b
}

// encodeHeader builds only the length prefix (used to simulate a torn write
// or a corrupted length).
func encodeHeader(size uint64) []byte {
	b := make([]byte, int(lenWidth))
	enc.PutUint64(b, size)
	return b
}

func join(parts ...[]byte) []byte { return bytes.Join(parts, nil) }

// newTestStore creates a store backed by a temp file pre-filled with raw bytes.
func newTestStore(t *testing.T, raw []byte) *store {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "store_test")
	require.NoError(t, err)
	t.Cleanup(func() { _ = f.Close() })

	if len(raw) > 0 {
		_, err = f.Write(raw)
		require.NoError(t, err)
	}
	s, err := newStore(f)
	require.NoError(t, err)
	return s
}

func TestStoreLastPositionAbove(t *testing.T) {
	a := encodeRecord([]byte("hello"))
	b := encodeRecord([]byte("world!!"))
	c := encodeRecord(nil) // empty payload is a valid record

	posB := uint64(len(a))
	posC := uint64(len(a) + len(b))
	all := join(a, b, c)

	tests := []struct {
		name      string
		raw       []byte
		pos       uint64
		wantLast  uint64
		wantFound bool
		wantErr   error
	}{
		{
			name: "empty file",
			raw:  nil,
			pos:  0,
		},
		{
			name:      "single record",
			raw:       a,
			pos:       0,
			wantLast:  0,
			wantFound: true,
		},
		{
			name:      "multiple records returns the last one",
			raw:       all,
			pos:       0,
			wantLast:  posC,
			wantFound: true,
		},
		{
			name:      "start from the middle record boundary",
			raw:       all,
			pos:       posB,
			wantLast:  posC,
			wantFound: true,
		},
		{
			name:      "start exactly at the last record",
			raw:       all,
			pos:       posC,
			wantLast:  posC,
			wantFound: true,
		},
		{
			name:      "only an empty-payload record",
			raw:       c,
			pos:       0,
			wantLast:  0,
			wantFound: true,
		},
		{
			name: "pos at EOF",
			raw:  all,
			pos:  uint64(len(all)),
		},
		{
			name: "pos beyond EOF",
			raw:  all,
			pos:  uint64(len(all)) + 10,
		},
		{
			// The valid records before the damage are still reported.
			name:      "torn write: truncated length prefix",
			raw:       join(a, b, []byte{0x00, 0x00, 0x00}),
			pos:       0,
			wantLast:  posB,
			wantFound: true,
			wantErr:   errStoreBroken,
		},
		{
			name:      "torn write: length prefix without body",
			raw:       join(a, b, encodeHeader(5)),
			pos:       0,
			wantLast:  posB,
			wantFound: true,
			wantErr:   errStoreBroken,
		},
		{
			name:      "torn write: truncated body",
			raw:       join(a, b, encodeHeader(100), bytes.Repeat([]byte{'x'}, 10)),
			pos:       0,
			wantLast:  posB,
			wantFound: true,
			wantErr:   errStoreBroken,
		},
		{
			name:    "torn write in the very first record",
			raw:     join(encodeHeader(5), []byte("he")),
			pos:     0,
			wantErr: errStoreBroken,
		},
		{
			name:      "corrupted length: huge value",
			raw:       join(a, encodeHeader(1<<40)),
			pos:       0,
			wantLast:  0,
			wantFound: true,
			wantErr:   errStoreBroken,
		},
		{
			// pos + lenWidth + size would overflow uint64 and wrap around
			// to a small value if the check were written as an addition.
			name:      "corrupted length: overflows uint64",
			raw:       join(a, encodeHeader(math.MaxUint64-3), []byte("xxxx")),
			pos:       0,
			wantLast:  0,
			wantFound: true,
			wantErr:   errStoreBroken,
		},
		{
			name:      "corrupted length: max uint64",
			raw:       join(a, encodeHeader(math.MaxUint64)),
			pos:       0,
			wantLast:  0,
			wantFound: true,
			wantErr:   errStoreBroken,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestStore(t, tc.raw)

			got, found, err := s.LastPositionAbove(tc.pos)
			require.Equal(t, tc.wantLast, got)
			require.Equal(t, tc.wantFound, found)
			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
		})
	}
}

// A position that cannot be converted to a file offset is an invalid argument,
// not a sign of a broken store.
func TestStoreLastPositionAboveInvalidPosition(t *testing.T) {
	s := newTestStore(t, encodeRecord([]byte("hello")))

	_, found, err := s.LastPositionAbove(math.MaxInt64 + 1)
	require.Error(t, err)
	require.NotErrorIs(t, err, errStoreBroken)
	require.False(t, found)
}

// Data still sitting in the bufio.Writer must be visible: the method flushes first.
func TestStoreLastPositionAboveFlushesBuffer(t *testing.T) {
	a := encodeRecord([]byte("hello"))
	b := encodeRecord([]byte("world"))

	s := newTestStore(t, a)

	// Write the second record only into the buffer (not yet in the file).
	_, err := s.buf.Write(b)
	require.NoError(t, err)
	s.size += uint64(len(b))
	require.Equal(t, len(b), s.buf.Buffered(), "precondition: record must be unflushed")

	got, found, err := s.LastPositionAbove(0)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, uint64(len(a)), got)
	require.Zero(t, s.buf.Buffered(), "buffer must be empty after the call")
}

// Rebuild scenario: reopen an existing file and recover the last position.
func TestStoreLastPositionAboveAfterReopen(t *testing.T) {
	a := encodeRecord([]byte("first"))
	b := encodeRecord([]byte("second"))

	path := filepath.Join(t.TempDir(), "store")
	require.NoError(t, os.WriteFile(path, join(a, b), 0o644))

	f, err := os.OpenFile(path, os.O_RDWR|os.O_APPEND, 0o644)
	require.NoError(t, err)
	t.Cleanup(func() { _ = f.Close() })

	s, err := newStore(f)
	require.NoError(t, err)
	require.Equal(t, uint64(len(a)+len(b)), s.size)

	got, found, err := s.LastPositionAbove(0)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, uint64(len(a)), got)
}
