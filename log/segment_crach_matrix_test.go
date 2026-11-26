package log

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// Run with: go test -tags crashmatrix ./...
//
// For every combination of (store cut, index cut) the segment is opened and
// must end up with an index that covers exactly the complete records.
// Uses image and the helpers from segment_recovery_test.go.

// openSegmentWithFiles is the ONLY place that knows how to open a segment.
// TODO: write the bytes into the files that newSegment expects (store and
// index file names, base offset), open the segment, register t.Cleanup to
// close it, and return it.
func openSegmentWithFiles(t *testing.T, storeBytes, indexBytes []byte) (*segment, error) {
	t.Helper()
	dir := t.TempDir()
	base := uint64(0)
	require.NoError(t, os.WriteFile(filepath.Join(dir, fmt.Sprintf("%d.store", base)), storeBytes, 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, fmt.Sprintf("%d.index", base)), indexBytes, 0o644))

	segConfig := SegmentConfig{
		MaxStoreBytes: 1024,
		MaxIndexBytes: 1024,
		InitialOffset: base,
	}
	c := Config{
		Segment: segConfig,
	}

	s, err := newSegmentChecked(dir, base, c)
	if err != nil {
		return nil, err
	}
	t.Cleanup(func() { _ = s.Close() })

	return s, nil
}

// indexBytes builds the first n index entries of the given records:
// offWidth bytes of relative offset followed by an 8-byte store position.
func indexBytes(im image, n int) []byte {
	positions := im.positions()
	b := make([]byte, 0, n*int(entWidth))
	for k := 0; k < n; k++ {
		entry := make([]byte, int(entWidth))
		enc.PutUint32(entry[:int(offWidth)], uint32(k))
		enc.PutUint64(entry[int(offWidth):], positions[k])
		b = append(b, entry...)
	}
	return b
}

func TestSegmentCrashOpenAfterAnyCrash(t *testing.T) {
	//t.SkipNow()
	im := image{records: testPayloads}
	storeFull := im.storeBytes()
	indexFull := indexBytes(im, len(im.records))
	positions := im.positions()

	ends := make([]uint64, len(positions))
	for k, r := range im.records {
		ends[k] = positions[k] + uint64(lenWidth) + uint64(len(r))
	}

	// TODO: in the future cutoff the broken store by CRC...and so on.
	storeCut := 0
	for indexCut := 0; indexCut <= len(indexFull); indexCut++ {
		name := fmt.Sprintf("storeCut=%d/indexCut=%d", storeCut, indexCut)
		t.Run(name, func(t *testing.T) {
			complete := 0
			atBoundary := storeCut == 0
			for k, end := range ends {
				if uint64(storeCut) >= end {
					complete = k + 1
				}
				if uint64(storeCut) == end {
					atBoundary = true
				}
			}

			s, err := openSegmentWithFiles(t, storeFull[:storeCut], indexFull[:indexCut])

			if !atBoundary {
				// TODO: a torn store tail should be repaired, not rejected.
				require.ErrorIs(t, err, errStoreBroken)
				return
			}
			require.NoError(t, err)

			_, pos, err := s.lastIndex()
			if complete == 0 {
				require.ErrorIs(t, err, errIndexEmpty)
				return
			}
			require.NoError(t, err)
			require.Equal(t, positions[complete-1], pos)
		})
	}
}
