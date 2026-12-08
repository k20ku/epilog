package wal

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

// This file reuses the helpers from store_last_position_test.go:
// encodeRecord, encodeHeader, join and newTestStore.

var testPayloads = [][]byte{[]byte("a"), []byte("bb"), []byte("ccc")}

// image describes the on-disk state left behind by a crash.
// No Append is involved: the state is declared, not produced.
type image struct {
	records  [][]byte // complete records in the store file
	tornTail []byte   // partial bytes after the last complete record
	indexed  int      // number of index entries; entry k -> record k
}

// positions returns the store position of each complete record.
func (im image) positions() []uint64 {
	out := make([]uint64, len(im.records))
	var pos uint64
	for k, r := range im.records {
		out[k] = pos
		pos += uint64(lenWidth) + uint64(len(r))
	}
	return out
}

// completeEnd returns the end position of the last complete record.
func (im image) completeEnd() uint64 {
	var end uint64
	for _, r := range im.records {
		end += uint64(lenWidth) + uint64(len(r))
	}
	return end
}

func (im image) storeBytes() []byte {
	parts := make([][]byte, 0, len(im.records)+1)
	for _, r := range im.records {
		parts = append(parts, encodeRecord(r))
	}
	parts = append(parts, im.tornTail)
	return join(parts...)
}

// indexLast mimics segment.lastIndex(): the position of the last index entry.
// Entries beyond the complete records (an index that is ahead of the store)
// point at completeEnd, then 64 bytes apart.
func (im image) indexLast() (uint64, error) {
	if im.indexed == 0 {
		return 0, errIndexEmpty
	}
	k := im.indexed - 1
	if k < len(im.records) {
		return im.positions()[k], nil
	}
	return im.completeEnd() + uint64(k-len(im.records))*64, nil
}

func TestSegmentRecoveryPlanRecovery(t *testing.T) {
	recs := func(n int) [][]byte { return testPayloads[:n] }
	tornHeader := []byte{0x00, 0x00, 0x00}
	tornBody := join(encodeHeader(100), []byte("xx"))

	tests := []struct {
		name    string
		im      image
		want    recoveryAction
		wantErr error
	}{
		{
			name: "empty segment",
			im:   image{},
			want: recoveryNone,
		},
		{
			name: "healthy: index covers the store",
			im:   image{records: recs(3), indexed: 3},
			want: recoveryNone,
		},
		{
			name: "index lags behind the store",
			im:   image{records: recs(3), indexed: 1},
			want: recoveryRebuild,
		},
		{
			name: "index is empty, store has records",
			im:   image{records: recs(3), indexed: 0},
			want: recoveryRebuild,
		},
		{
			name: "index is empty, store has a single record",
			im:   image{records: recs(1), indexed: 0},
			want: recoveryRebuild,
		},
		{
			name: "index is ahead of the store",
			im:   image{records: recs(2), indexed: 3},
			want: recoveryRebuild,
		},
		{
			name: "index has entries, store is empty",
			im:   image{indexed: 2},
			want: recoveryRebuild,
		},
		{
			// Index emptiness is checked before the store tail is scanned;
			// BuildIndexFromStore must handle the partial tail.
			name: "torn tail, index is empty",
			im:   image{records: recs(3), tornTail: tornHeader, indexed: 0},
			want: recoveryRebuild,
		},
		{
			// TODO: these should be repaired (tail truncated) instead of failing.
			name:    "torn tail (partial body), index covers all complete records",
			im:      image{records: recs(3), tornTail: tornBody, indexed: 3},
			wantErr: errStoreBroken,
		},
		{
			name:    "torn tail, index lags behind",
			im:      image{records: recs(3), tornTail: tornHeader, indexed: 1},
			wantErr: errStoreBroken,
		},
		{
			// The index entry points at the record that was only partially flushed.
			name:    "index entry points into the torn tail",
			im:      image{records: recs(2), tornTail: tornHeader, indexed: 3},
			wantErr: errStoreBroken,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestStore(t, tc.im.storeBytes())
			idxPos, idxErr := tc.im.indexLast()

			got, err := planRecovery(s, idxPos, idxErr)
			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

// Any error from reading the last index other than "empty" is not recoverable here.
func TestSegmentRecoveryPlanRecoveryIndexReadError(t *testing.T) {
	s := newTestStore(t, image{records: testPayloads}.storeBytes())

	_, err := planRecovery(s, 0, errIndexOutOfRange{})
	require.Error(t, err)
}

// Cut the store at every byte: LastPositionAbove must report exactly the
// complete records before the cut, and errStoreBroken unless the cut falls
// on a record boundary.
func TestSegmentRecoveryLastPositionAboveEveryTruncation(t *testing.T) {
	im := image{records: testPayloads}
	full := im.storeBytes()
	positions := im.positions()

	ends := make([]uint64, len(positions))
	for k, r := range im.records {
		ends[k] = positions[k] + uint64(lenWidth) + uint64(len(r))
	}

	for cut := 0; cut <= len(full); cut++ {
		t.Run(fmt.Sprintf("cut=%d", cut), func(t *testing.T) {
			complete := 0
			atBoundary := cut == 0
			for k, end := range ends {
				if uint64(cut) >= end {
					complete = k + 1
				}
				if uint64(cut) == end {
					atBoundary = true
				}
			}
			var wantLast uint64
			if complete > 0 {
				wantLast = positions[complete-1]
			}

			s := newTestStore(t, full[:cut])
			got, found, err := s.LastPositionAbove(0)

			require.Equal(t, wantLast, got)
			require.Equal(t, complete > 0, found)
			if atBoundary {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, errStoreBroken)
			}
		})
	}
}
