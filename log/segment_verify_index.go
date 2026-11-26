package log

import (
	"errors"
	"fmt"
)

type recoveryAction int

const (
	// recoveryNone means the index already covers every record in the store.
	recoveryNone recoveryAction = iota
	// recoveryRebuild means the index must be rebuilt from the store.
	recoveryRebuild
)

// planRecovery decides what verifyIndex has to do. It only reads the store;
// it never modifies any file, so it can be tested with plain files.
//
// indexLastPos and indexErr are the results of segment.lastIndex():
// the store position of the last index entry, or an error such as errIndexEmpty.
//
// Policy decisions (pinned by tests):
//   - The index refers to records missing from the store -> rebuild.
//     The index may be persisted before the store buffer is flushed, so this
//     is a normal crash state, not corruption.
//   - The store ends with a partial record (errStoreBroken) -> error.
//     TODO: truncate the partial tail and continue instead.
func planRecovery(st *store, indexLastPos uint64, indexErr error) (recoveryAction, error) {
	empty := errors.Is(indexErr, errIndexEmpty)
	if indexErr != nil && !empty {
		return recoveryNone, fmt.Errorf("read last index: %w", indexErr)
	}

	if st.size == 0 {
		if empty {
			return recoveryNone, nil
		}
		// The index has entries but the store has nothing.
		return recoveryRebuild, nil
	}

	if empty {
		// The store has data but nothing is indexed yet.
		// BuildIndexFromStore must cope with a partial tail by itself.
		return recoveryRebuild, nil
	}

	lastPos, found, err := st.LastPositionAbove(indexLastPos)
	if err != nil {
		return recoveryNone, fmt.Errorf("verify store: %w", err)
	}
	if !found {
		// The last indexed record is not in the store.
		return recoveryRebuild, nil
	}

	// found implies lastPos >= indexLastPos. Equal means the index already
	// covers the last record of the store.
	if lastPos == indexLastPos {
		return recoveryNone, nil
	}
	return recoveryRebuild, nil
}

// verifyIndex makes sure the index covers every record in the store,
// rebuilding it when it is behind or ahead (e.g. after a crash).
func (s *segment) verifyIndex() error {
	_, pos, err := s.lastIndex()

	action, err := planRecovery(s.store, pos, err)
	fmt.Printf("DEBUG verify: pos=%d action=%d err=%v\n", pos, action, err)
	if err != nil {
		return err
	}
	if action == recoveryRebuild {
		if err := s.BuildIndexFromStore(); err != nil {
			return fmt.Errorf("rebuild incomplete index: %w", err)
		}
		_, p, e := s.lastIndex()
		fmt.Printf("DEBUG after rebuild: pos=%d err=%v\n", p, e)
	}
	return nil
}
