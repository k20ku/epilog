// Package wal provides WAL Commit-Log implementation
package wal

import (
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	api "github.com/k20ku/epilog/gen/go/log/v1"
)

type Log struct {
	Config

	Dir string

	mu            sync.RWMutex // Readers > Writers
	activeSegment *segment     // the active segment to append writes to
	segments      []*segment   // all segments orderd in ascending order based upon their baseOffsets.
}

// NewLog returns the new log with the given config.
//
// If config is not specified, it sets up config with default value
// that set MaxStoreBytes and MaxStoreBytes to 1024, 1024 respectively
// at log.Config.Segment
//
//   - It sets up for the segments that already on the disk.
//   - Or bootstraps the initial segment if there is no stored segment on the disk.
func NewLog(dir string, c Config) (*Log, error) {
	// mut config is done safely thanks to the call-by-value
	dir = filepath.Clean(dir)
	if c.Segment.MaxStoreBytes == 0 {
		c.Segment.MaxStoreBytes = 1024
	}
	if c.Segment.MaxIndexBytes == 0 {
		c.Segment.MaxIndexBytes = 1024
	}
	l := &Log{
		Dir:    dir,
		Config: c,
	}

	if err := l.setup(); err != nil {
		return nil, fmt.Errorf("failed to setup log: %w", err)
	}

	return l, nil
}

func (l *Log) setup() error {
	if err := os.MkdirAll(l.Dir, 0o755); err != nil {
		return fmt.Errorf("mkdir %s: %w", l.Dir, err)
	}
	baseOffsets, err := loadBaseOffsets(l.Dir)
	if err != nil {
		return err
	}

	if err := l.buildSegments(baseOffsets); err != nil {
		return err
	}
	// no segment on the disk
	// bootstrapping
	if l.segments == nil {
		baseOffset := l.Config.Segment.InitialOffset
		if err := l.appendSegment(baseOffset); err != nil {
			return err
		}
	}
	return nil
}

// Returns all existing segment base offsets in ascending order.
func loadBaseOffsets(dir string) ([]uint64, error) {
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf(
			"failed to read dir(%s) to load the base offsets: %w",
			dir, err,
		)
	}
	// fetch baseOffsets from fileNames
	var baseOffsets []uint64
	for _, file := range files {
		fileExt := path.Ext(file.Name())
		// skip other than .store ext
		// this is because store is the source of truth
		if fileExt != ".store" {
			continue
		}
		offStr := strings.TrimSuffix(
			file.Name(),
			fileExt,
		)
		off, err := strconv.ParseUint(offStr, 10, 0)
		if err != nil {
			fmt.Printf("file name %s is invalid, we skip this", file)
			continue
		}
		baseOffsets = append(baseOffsets, off)
	}

	// ordering baseOffsets in ascending order
	slices.Sort(baseOffsets)

	return baseOffsets, nil
}

func loadSegments(dir string, baseOffset uint64, config SegmentConfig) ([]*segment, error) {
	baseOffsets, err := loadBaseOffsets(dir)
	if err != nil {
		return nil, err
	}
	segments := make([]*segment, 0, len(baseOffsets))
	_ = segments
	panic("in inplemantation")
}

func (l *Log) buildSegments(baseOffsets []uint64) error {
	// log appends the new segment for each baseOffset
	for i, baseOffset := range baseOffsets {
		if i < len(baseOffsets)-1 {
			s, err := newSegment(l.Dir, baseOffset, l.Config.Segment)
			if err != nil {
				return fmt.Errorf("log building intermediate segment: %w", err)
			}
			l.segments = append(l.segments, s)
		} else {
			if err := l.appendSegment(baseOffset); err != nil {
				return fmt.Errorf(
					"log building last segments: %w", err,
				)
			}
		}
	}

	return nil
}

// this is not opened method
// The caller MUST hold ths lock of this Log
func (l *Log) appendSegment(baseOffset uint64) error {
	s, err := newSegmentChecked(l.Dir, baseOffset, l.Config.Segment)
	if err != nil {
		return fmt.Errorf(
			"log failed to new segment (baseOffset: %d): %w",
			baseOffset, err)
	}
	l.segments = append(l.segments, s)
	l.activeSegment = s
	return nil
}

// Append is safe with concurrent accesses.
func (l *Log) Append(record *api.Record) (off uint64, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	off, err = l.activeSegment.Append(record)
	if err != nil {
		return 0, fmt.Errorf("log failed to append: %w", err)
	}
	if l.activeSegment.IsMaxed() {
		if err := l.activeSegment.Sync(); err != nil {
			return 0, err
		}
		err = l.appendSegment(off + 1)
	}
	return off, err
}

// Read Record at off offfset.
// If offset is not exist, returns ErrOffsetOutOfRange
func (l *Log) Read(off uint64) (*api.Record, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()

	s, found := l.binarySearch(off)
	if !found || s == nil {
		return nil, ErrOffsetOutOfRange{Offset: off}
	}

	record, err := s.Read(off)
	if err != nil {
		return nil, fmt.Errorf("read segment offset %d: %w", off, err)
	}
	return record, nil
}

// binarySearch finds the segment containing off
// caller must hold mu for reading or writing
func (l *Log) binarySearch(off uint64) (s *segment, found bool) {
	if l.activeSegment.baseOffset <= off && off < l.activeSegment.nextOffset {
		return l.activeSegment, true
	}
	// Search uses binary search to find and return the
	// smallest index i in [0, len(l.segments))
	// at which `off < l.segments[i].baseOffset`,
	// assuming that on the range [0, len(l.segment)),
	// `off < l.segments[i].baseOffset` implies `off < l.segments[i+1].baseOffset`.
	// Search returns the first `off < l.segments[index].baseOffset` index.
	// If there is no such index, Search returns len(l.segments).
	n := sort.Search(len(l.segments), func(i int) bool {
		return off < l.segments[i].baseOffset // CAUTION: not <=
	})
	if n <= 0 || n >= len(l.segments) {
		return nil, false
	}

	return l.segments[n-1], true
}

// Close this Log, iterating over the segment and close them.
func (l *Log) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()

	for _, s := range l.segments {
		if err := s.Close(); err != nil {
			return fmt.Errorf(
				"log closing losing segment at base offset %d: %w",
				s.baseOffset, err)
		}
	}
	if err := dirSync(l.Dir); err != nil {
		return fmt.Errorf("fsync %s: %w", l.Dir, err)
	}
	return nil
}

// Sync persists all segments
func (l *Log) Sync() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, s := range l.segments {
		if err := s.Sync(); err != nil {
			return fmt.Errorf("log sync: %w", err)
		}
	}
	if err := dirSync(l.Dir); err != nil {
		return fmt.Errorf("fsync %s: %w", l.Dir, err)
	}
	return nil
}

// Truncate removes whole segments whose highest offset is <= lowest.
// The segment that receives Append is never removed.
//
// Implementation notes (the observable contract is on LogStoreBackend):
//   - Removal is segment granular: a segment is removed only when every
//     record in it has offset <= lowest. A segment that still holds a record
//     > lowest stays whole, which is why records <= lowest may remain.
//   - The active segment (the one that receives Append) is never removed,
//     so the log stays appendable even when lowest >= HighestOffset().
//   - Segments are removed oldest first, then the directory is synced.
//     A crash in between leaves a contiguous suffix of segments.
//
// Note: Truncate is not atomic. If an error occurs while removing segments,
// some segments may already have been removed from disk while l.segments has
// not yet been updated. Consider improving recovery or consistency handling.
func (l *Log) Truncate(lowest uint64) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	var segments []*segment
	for _, s := range l.segments {
		if s.nextOffset-1 <= lowest {
			baseOffset := s.baseOffset
			if err := s.Remove(); err != nil {
				// TODO: Segment removal is irreversible. If Remove fails after some
				/// segments have already been deleted, Truncate exits with a partially
				// applied state.
				return fmt.Errorf(
					"trancate baseOffset %d segment: %w",
					baseOffset, err,
				)
			}
			continue
		}
		segments = append(segments, s)
	}

	if err := dirSync(l.Dir); err != nil {
		return fmt.Errorf("fsync %s: %w", l.Dir, err)
	}

	l.segments = segments
	return nil
}

// TruncateSuffix removes every record with offset >= from.
//
// Implementation notes (the observable contract is on logStoreBackend):
//   - Segments whose baseOffset >= from are removed whole. The segment that
//     contains `from` is rewritten into a temporary file holding only
//     [baseOffset, from) and swapped in, so that a crash leaves either the
//     old or the new segment, never a half-written one.
func (l *Log) TruncateSuffix(from uint64) error {
	panic("uninplemented")
}

// NOTE:
// https://github.com/travisjeffery/proglog/blob/ed8f516b128e4a95b2b48c5bc17d998a97b31a88/WriteALogPackage/internal/log/log.go#L144
func (l *Log) Remove() error {
	if err := l.Close(); err != nil {
		return err
	}
	if err := os.RemoveAll(l.Dir); err != nil {
		return fmt.Errorf("removeAll %s: %w", l.Dir, err)
	}
	return nil
}

// Deprecated: Reset is intended only for tests. Prefer creating a new log.
// Reset removes the log and then create a new log to replace it
// https://github.com/travisjeffery/proglog/blob/ed8f516b128e4a95b2b48c5bc17d998a97b31a88/WriteALogPackage/internal/log/log.go#L151
func (l *Log) Reset() error {
	if err := l.Remove(); err != nil {
		return err
	}
	return l.setup()
}

// Reader returns an io.Reader over the whole log as of this call.
//
// Each store is bounded by its size at call time, so records appended
// after Reader returns (e.g. raft calls Persist concurrently with Apply) are
// never part of the snapshot.
func (l *Log) Reader() io.Reader {
	l.mu.RLock()
	defer l.mu.RUnlock()
	readers := make([]io.Reader, len(l.segments))
	for i, segment := range l.segments {
		readers[i] = io.NewSectionReader(segment.store, 0, int64(segment.store.size))
	}
	return io.MultiReader(readers...)
}

// LowestOffset returns lowest offset of current Segment.
//
// You will need this information to know
//   - what node has oldest and newest data
//   - what node are falling behind and need to repliate
func (l *Log) LowestOffset() (uint64, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()

	return l.segments[0].baseOffset, nil
}

func (l *Log) HighestOffset() (uint64, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()

	off := l.segments[len(l.segments)-1].nextOffset
	if off == 0 {
		return 0, nil
	}
	return off - 1, nil
}
