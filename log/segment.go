package log

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"

	api "github.com/k20ku/epilog/gen/go/log/v1"
	"google.golang.org/protobuf/proto"
)

var errSegmentMaxed = errors.New("segment is maxed")

// The segment wraps the index and store to coordinate operations across the two.
// When Log appends a record to the active segment, the segment write the data to its store
// and a new entry in the index.
type segment struct {
	store      *store
	index      *index
	baseOffset uint64
	nextOffset uint64 // prepare for the next appended record under
	config     Config
	dir        string
}

type indexEntry struct {
	Offset   RelativeOffset
	Position uint64
}

func (s *segment) LastIndex() (*indexEntry, error) {
	off, pos, err := s.index.Read(-1)
	if err != nil {
		return nil, err
	}

	return &indexEntry{
		Offset:   off,
		Position: pos,
	}, nil
}

// The log call newSegment when it needs to add a new segment,
// such as when the current active segment hits its max size.
//   - If the index has no entry, the next record appended to the segment is the first record and its offset is segment's base offset.
//   - If the index has at least one entry, the next record appended under and its offset is at the end of the segment.
func newSegment(dir string, baseOffset uint64, cfg Config) (*segment, error) {
	s := &segment{
		baseOffset: baseOffset,
		config:     cfg,
		dir:        dir,
	}

	if err := s.loadStore(dir); err != nil {
		return nil, err
	}

	if err := s.loadIndex(); err != nil {
		return nil, err
	}

	if err := s.initNextOffset(); err != nil {
		return nil, err
	}

	return s, nil
}

func (s *segment) loadStore(dir string) error {
	storePath := path.Join(dir, fmt.Sprintf("%d%s", s.baseOffset, ".store"))
	storeFile, err := os.OpenFile(
		storePath,
		os.O_CREATE|os.O_RDWR|os.O_APPEND,
		0o644,
	)
	if err != nil {
		return fmt.Errorf("segment failed to open %s: %w", storePath, err)
	}
	_store, err := newStore(storeFile)
	if err != nil {
		return fmt.Errorf("segment failed to load store: %w", err)
	}

	s.store = _store
	return nil
}

func (s *segment) loadIndex() error {
	indexPath := path.Join(
		s.dir, fmt.Sprintf("%d%s", s.baseOffset, ".index"),
	)
	indexFile, err := os.OpenFile(
		indexPath,
		os.O_CREATE|os.O_RDWR|os.O_APPEND,
		0o644,
	)
	if err != nil {
		return fmt.Errorf("segment failed to open %s: %w", indexPath, err)
	}
	_index, err := newIndex(indexFile, s.config)
	if err != nil {
		return fmt.Errorf("segment failed to loadIndex : %w", err)
	}

	s.index = _index
	return nil
}

func (s *segment) initNextOffset() error {
	if s.store.size == 0 {
		s.nextOffset = s.baseOffset
		return nil
	}

	off, _, err := s.lastIndex()
	if err != nil {
		return fmt.Errorf("read last index: %w", err)
	}

	s.nextOffset = s.baseOffset + uint64(off) + 1

	return nil
}

// returns a following errors.
//
//   - errIndexEmpty if index is empty,
//   - errIndexOutOfRange if given relative offset is not in this index
func (s *segment) lastIndex() (RelativeOffset, uint64, error) {
	return s.index.Read(-1)
}

// Appends the record to the segment and returns the newly appended record's offset.
// It returns errSegmentMaxed error with offset 0
// if there is no index storage space to write the entry under.
func (s *segment) Append(record *api.Record) (offset uint64, err error) {
	cur := s.nextOffset
	record.Offset = cur

	// if index cannot be writable, we do nothing then returning err
	if s.index.IsFull() {
		return 0, errSegmentMaxed
	}

	p, err := proto.Marshal(record)
	if err != nil {
		return 0, fmt.Errorf("segment marshal record: %v", err)
	}
	// appends an entry to the store file
	_, pos, err := s.store.Append(p)
	if err != nil {
		return 0, fmt.Errorf("segement append to store: %v", err)
	}
	// after append to the store, then write the entry to the index file
	// WARNING: If this index write failed while appending store is successful,
	// waste data that does not have entry remains in the store
	if err := s.index.Write(
		// index offsets are relative to the base offset
		relativeOffset(s.baseOffset, s.nextOffset),
		pos,
	); err != nil {
		if errors.Is(err, errIndexFulled) {
			return 0, errSegmentMaxed
		}
		return 0, fmt.Errorf("segment writes to the index file: %w", err)
	}

	s.nextOffset++
	return cur, nil
}

// returns the record for the given offset.
// Read and Append satisfy the following invariant
//
//	off, err := s.Append(r1)
//	r2, err := s.Read(off)
//	assert.Equal(r1, r2)
func (s *segment) Read(off uint64) (*api.Record, error) {
	// reads the position from the entry
	// TODO: relative offset
	_, pos, err := s.index.Read(int64(off - s.baseOffset))
	if err != nil {
		return nil, fmt.Errorf(
			"segment failed to read the position from the entry: %w",
			err,
		)
	}
	// reads the data from the position
	// this returns IO err
	p, err := s.store.Read(pos)
	if err != nil {
		return nil, fmt.Errorf(
			"segment failed to read the data at offset: %w",
			err,
		)
	}
	record := &api.Record{}
	if err := proto.Unmarshal(p, record); err != nil {
		return nil, fmt.Errorf("unmarshal failed: %w", err)
	}
	return record, nil
}

// validate if the segment has reached its max size, or writing too much to the store or index
func (s *segment) IsMaxed() bool {
	return s.index.IsFull() ||
		s.store.size >= s.config.Segment.MaxStoreBytes
}

func (s *segment) Remove() error {
	if err := s.Close(); err != nil {
		return fmt.Errorf("segment remove failed: %v", err)
	}
	if err := os.Remove(s.index.Name()); err != nil {
		return fmt.Errorf("segment failed to remove the index: %w", err)
	}
	if err := os.Remove(s.store.Name()); err != nil {
		return fmt.Errorf("segment failed to remove the store: %w", err)
	}
	return nil
}

// close this segment.
func (s *segment) Close() error {
	if err := s.store.Close(); err != nil {
		return fmt.Errorf("segment failed to close the store: %w", err)
	}
	if err := s.index.Close(); err != nil {
		return fmt.Errorf("segment failed to close the index: %w", err)
	}
	return nil
}

func (s *segment) Sync() error {
	if err := s.store.Sync(); err != nil {
		return fmt.Errorf("segment failed to sync store: %w", err)
	}
	if err := s.index.Sync(); err != nil {
		return fmt.Errorf("segment failed to sync store: %w", err)
	}
	return nil
}

// returns max( x in ( x < j && x % k == 0 ) ).
// it is used to make sure we stay under the use's disk capacity.
// For example, nearestMultiples(j=9, k=4) == 8,
// because 8 is multiples of 4 and 8 is the maximum greatest one that is <= 9
func nearestMultiples(j, k uint64) uint64 {
	return (j / k) * k
}

// The log call newSegment when it needs to add a new segment,
// such as when the current active segment hits its max size.
//   - If the index has no entry, the next record appended to the segment is the first record and its offset is segment's base offset.
//   - If the index has at least one entry, the next record appended under and its offset is at the end of the segment.
func newSegmentChecked(dir string, baseOffset uint64, cfg Config) (*segment, error) {
	s := &segment{
		baseOffset: baseOffset,
		config:     cfg,
		dir:        dir,
	}

	if err := s.loadStore(dir); err != nil {
		return nil, err
	}

	if err := s.loadIndex(); err != nil {
		return nil, err
	}

	if err := s.Repair(); err != nil {
		return nil, err
	}

	if err := s.initNextOffset(); err != nil {
		return nil, err
	}

	return s, nil
}

func (s *segment) Repair() error {
	if err := s.repairIndex(); err != nil {
		return err
	}

	if err := s.verifyIndex(); err != nil {
		return err
	}

	return nil
}

func (s *segment) repairIndex() error {
	if s.store.size == 0 {
		return nil
	}

	if _, _, err := s.lastIndex(); err == nil {
		return nil
	} else {
		var eIndexOutOfRange errIndexOutOfRange
		switch {
		case errors.Is(err, errIndexEmpty),
			errors.As(err, &eIndexOutOfRange):
			// recover below
		default:
			return fmt.Errorf("read last index: %w", err)
		}
	}

	if err := s.BuildIndexFromStore(); err != nil {
		return fmt.Errorf("rebuild index: %w", err)
	}

	return nil
}

func (s *segment) verifyIndex() error {
	if s.store.size == 0 {
		return nil
	}

	_, pos, err := s.lastIndex()
	if err != nil {
		return fmt.Errorf("read last index: %w", err)
	}

	lastPos, err := s.store.LastPositionAbove(pos)
	if err != nil {
		return fmt.Errorf("verify store: %w", err)
	}

	if pos == lastPos {
		return nil
	}

	if err := s.BuildIndexFromStore(); err != nil {
		return fmt.Errorf("rebuild incomplete index: %w", err)
	}

	return nil
}

func (s *segment) BuildIndexFromStore() (err error) {
	// e.g. 80.index
	indexName := s.index.Name()
	dir := filepath.Dir(indexName)

	// prepare tmp index file.
	// <baseOffset>.index.*.tmp
	var tmpf *os.File
	tmpf, err = os.CreateTemp(
		dir,
		filepath.Base(indexName)+".*.tmp",
	)
	if err != nil {
		return fmt.Errorf(
			"create tmp file %s: %w",
			path.Join(dir, filepath.Base(indexName+".*.tmp")), err,
		)
	}
	// avoid closing tmpf after tmpIndex.Close() closes tmpf
	tmpfIsClosed := false
	defer func() {
		if !tmpfIsClosed {
			_ = tmpf.Close()
		}
		if err != nil {
			_ = os.Remove(tmpf.Name())
		}
	}()

	if err = os.Chmod(tmpf.Name(), 0o644); err != nil {
		return fmt.Errorf("chmod tmp file %s: %w", tmpf.Name(), err)
	}

	// tmp index to write entries to tempf from the store
	var tmpIndex *index
	tmpIndex, err = newIndex(tmpf, s.config)
	if err != nil {
		return fmt.Errorf("init tempolary index: %w", err)
	}

	// rebuilding
	// nextOffset to segment write to next
	var nextOff uint64
	nextOff, err = s.buildIndexFromStore(tmpIndex)
	if err != nil {
		return fmt.Errorf("rebuilding index: %w", err)
	}

	if err = tmpIndex.Close(); err != nil {
		return fmt.Errorf("close tmp index: %w", err)
	}
	// tmp close is successful
	tmpfIsClosed = true
	// gofail: var beforeRename struct{}
	if err = os.Rename(tmpf.Name(), indexName); err != nil {
		return fmt.Errorf("rename tmp file %s: %w", tmpf.Name(), err)
	}

	// sync the result of rename
	if err = dirSync(dir); err != nil {
		return fmt.Errorf("sync dir %s: %w", dir, err)
	}

	// swap index
	old := s.index
	// new index
	if err = s.loadIndex(); err != nil {
		return fmt.Errorf("reload index: %w", err)
	}
	// release the old (now-unlinked) index first so
	// its fd/mmap don't leak.
	_ = old.Close()
	s.nextOffset = nextOff
	return nil
}

func (s *segment) buildIndexFromStore(tmpIndex *index) (uint64, error) {
	off := s.baseOffset
	pos := uint64(0)
	for {
		// appends an entry to the store file
		p, err := s.store.Read(pos)
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return 0, fmt.Errorf("read store: %w", err)
		}

		// write to relative off
		err = tmpIndex.Write(relativeOffset(s.baseOffset, off), pos)
		if err != nil {
			return 0, fmt.Errorf("write index offset=%d pos=%d: %w",
				relativeOffset(s.baseOffset, off), pos, err)
		}

		pos += lenWidth + uint64(len(p))
		off++
	}
	return off, nil
}

func relativeOffset(base, off uint64) RelativeOffset {
	return RelativeOffset(off - base)
}
