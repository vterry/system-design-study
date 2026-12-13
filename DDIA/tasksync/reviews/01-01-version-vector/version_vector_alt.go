//go:build ignore

package crdt

import "errors"

// ErrNilVersionVector is returned when attempting to increment a nil VersionVector.
// Using a sentinel error allows callers to check failure modes with errors.Is.
var ErrNilVersionVector = errors.New("cannot increment a nil version vector")

// Order represents the causal relationship between two VersionVectors.
type Order string

// ActorID identifies a logical writer (device or regional leader) without using physical clocks.
type ActorID string

const (
	EQUAL      Order = "EQUAL"
	BEFORE     Order = "BEFORE"
	AFTER      Order = "AFTER"
	CONCURRENT Order = "CONCURRENT"
)

// Dot uniquely identifies a single causal write event by an actor.
type Dot struct {
	ActorID  ActorID `json:"actor"`
	Sequence uint64  `json:"seq"`
}

// VersionVector tracks the highest contiguous sequence observed per actor.
type VersionVector map[ActorID]uint64

// CreateVector returns an isolated VersionVector containing only positive sequence entries.
// Zero-valued keys are omitted so structural equality (maps.Equal) matches causal equality (EQUAL).
func CreateVector(initial map[ActorID]uint64) VersionVector {
	vv := make(VersionVector, len(initial))
	for actorID, seq := range initial {
		// Compare the loop value directly instead of doing a redundant map lookup + type cast.
		if seq > 0 {
			vv[actorID] = seq
		}
	}
	return vv
}

// Clone returns an isolated copy of the VersionVector so mutations do not leak across callers.
func (v VersionVector) Clone() VersionVector {
	return CreateVector(v)
}

// Increment advances the causal counter for actorID and returns the newly created Dot.
// Parameter uses Go's standard acronym casing (actorID).
func (v VersionVector) Increment(actorID ActorID) (Dot, error) {
	if v == nil {
		return Dot{}, ErrNilVersionVector
	}

	v[actorID]++
	return Dot{
		ActorID:  actorID,
		Sequence: v[actorID],
	}, nil
}

// Contains reports whether dot has already been observed by this VersionVector.
func (v VersionVector) Contains(dot Dot) bool {
	// Sequence 0 represents an uninitialized/invalid Dot and must never match.
	if dot.Sequence == 0 {
		return false
	}
	return v[dot.ActorID] >= dot.Sequence
}

// Merge returns a new VersionVector with the pointwise maximum sequence per actor.
func (v VersionVector) Merge(other VersionVector) VersionVector {
	merged := v.Clone()
	for actorID, otherSeq := range other {
		if otherSeq > merged[actorID] {
			merged[actorID] = otherSeq
		}
	}
	return merged
}

// Compare determines whether v happens-before, happens-after, equals, or is concurrent with other.
func (v VersionVector) Compare(other VersionVector) Order {
	srcIsGreater := false
	dstIsGreater := false

	for actorID, srcSeq := range v {
		dstSeq := other[actorID]
		if srcSeq > dstSeq {
			srcIsGreater = true
		} else if dstSeq > srcSeq {
			dstIsGreater = true
		}
		// Early exit: once both sides have strictly greater entries, the vectors are concurrent.
		if srcIsGreater && dstIsGreater {
			return CONCURRENT
		}
	}

	for actorID, dstSeq := range other {
		if _, ok := v[actorID]; !ok && dstSeq > 0 {
			dstIsGreater = true
			if srcIsGreater {
				return CONCURRENT
			}
		}
	}

	switch {
	case srcIsGreater:
		return AFTER
	case dstIsGreater:
		return BEFORE
	default:
		return EQUAL
	}
}
