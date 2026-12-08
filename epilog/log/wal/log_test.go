package wal

import (
	"errors"
	"fmt"
	"io"
	"testing"

	api "github.com/k20ku/epilog/gen/go/log/v1"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

const (
	numberOfEntries = uint64(3)
)

func TestLogBasic(t *testing.T) {
	scenarios := map[string]func(
		t *testing.T, lg *Log,
	){
		"append and read a record succeeds": testAppendRead,
		"offset out of range error":         testOutRangeErr,
		"init with existing segments":       testInitExisting,
		"reader":                            testReader,
		"truncate":                          testTruncate,
	}

	for scenario, fn := range scenarios {
		t.Run(scenario, func(t *testing.T) {
			dir := t.TempDir()

			c := Config{}
			c.Segment.MaxIndexBytes = numberOfEntries * entWidth
			lg, err := NewLog(dir, c)
			require.NoError(t, err)

			fn(t, lg)
		})
	}
}

func testAppendRead(t *testing.T, lg *Log) {
	append := &api.Record{
		Value: []byte("Hello Proglog!"),
	}
	off, err := lg.Append(append)
	require.NoError(t, err)
	require.Equal(t, uint64(0), off)

	read, err := lg.Read(off)
	require.NoError(t, err)
	require.Equal(t, append.Value, read.Value)
}

func testOutRangeErr(t *testing.T, lg *Log) {
	read, err := lg.Read(1)
	require.Nil(t, read)
	outOfRangeErr, ok := errors.AsType[ErrOffsetOutOfRange](err)
	require.True(t, ok, "err is not OutOfBounds")
	require.Equal(t, uint64(1), outOfRangeErr.Offset)
}

func testInitExisting(t *testing.T, lg *Log) {
	append := &api.Record{
		Value: []byte("Hello Proglog!"),
	}
	for range numberOfEntries {
		_, err := lg.Append(append)
		require.NoError(t, err)
	}
	require.NoError(t, lg.Close())

	off, err := lg.LowestOffset()
	require.NoError(t, err)
	require.Equal(t, uint64(0), off)
	off, err = lg.HighestOffset()
	require.NoError(t, err)
	require.Equal(t, numberOfEntries-1, off)

	newLg, err := NewLog(lg.Dir, lg.Config)
	require.NoError(t, err)

	off, err = newLg.LowestOffset()
	require.NoError(t, err)
	require.Equal(t, uint64(0), off)
	off, err = newLg.HighestOffset()
	require.NoError(t, err)
	require.Equal(t, numberOfEntries-1, off)
}

func testReader(t *testing.T, log *Log) {
	append := &api.Record{
		Value: []byte("Hello Proglog!"),
	}
	off, err := log.Append(append)
	require.NoError(t, err)
	require.Equal(t, uint64(0), off)

	reader := log.Reader()
	b, err := io.ReadAll(reader)
	require.NoError(t, err)

	read := &api.Record{}
	err = proto.Unmarshal(b[lenWidth:], read)
	require.NoError(t, err)
	require.Equal(t, append.Value, read.Value)
}

func testTruncate(t *testing.T, log *Log) {
	append := &api.Record{
		Value: []byte("Hello Proglog!"),
	}

	for range numberOfEntries * 2 {
		_, err := log.Append(append)
		require.NoError(t, err)
	}

	truncateOffset := numberOfEntries
	err := log.Truncate(truncateOffset)
	require.NoError(t, err)

	{
		record, err := log.Read(0)
		require.Nil(t, record)
		require.Error(t, err, "read truncated offset")
		_, ok := errors.AsType[ErrOffsetOutOfRange](err)
		require.True(t, ok, "read offset 0 is not out of range")
	}

	{
		record, err := log.Read(truncateOffset)
		require.NoError(t, err, "trunc lowest offset not read")
		require.Equal(t, record.Offset, truncateOffset, "read trunc offset")
	}
}

func TestLogConfig(t *testing.T) {
	tests := map[string]struct {
		MaxStoreBytes uint64
		MaxIndexBytes uint64
	}{
		"MaxIndexBytes is less than MaxStoreBytes": {
			1024,
			numberOfEntries * entWidth,
		},
		"MaxIndexBytes is greater than MaxStoreBytes": {
			1,
			1024,
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()

			c := Config{}
			c.Segment.MaxStoreBytes = tt.MaxStoreBytes
			c.Segment.MaxIndexBytes = tt.MaxIndexBytes

			l, err := NewLog(dir, c)
			require.NoError(t, err)

			msg := "Hello"
			for i := uint64(0); i < 5; i++ {
				value := fmt.Sprintf("%s%d", msg, i)
				record := &api.Record{Value: []byte(value)}
				_, err := l.Append(record)
				require.NoErrorf(t, err, "writing %d-th loop", i)
			}
			for i := uint64(0); i < 5; i++ {
				record, err := l.Read(i)
				require.NoErrorf(t, err, "reading %d-th loop: ", i)
				require.Equal(t, string(record.Value), fmt.Sprintf("%s%d", msg, i))
			}
		})
	}
}
