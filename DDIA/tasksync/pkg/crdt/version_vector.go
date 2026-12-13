package crdt

import "errors"

type Order string
type ActorID string

const (
	EQUAL      Order = "EQUAL"
	BEFORE     Order = "BEFORE"
	AFTER      Order = "AFTER"
	CONCURRENT Order = "CONCURRENT"
)

type Dot struct {
	ActorID  ActorID `json:"actor"`
	Sequence uint64  `json:"seq"`
}

type VersionVector map[ActorID]uint64

func CreateVector(initial map[ActorID]uint64) VersionVector {
	vv := make(VersionVector, len(initial))
	for k, v := range initial {
		if initial[ActorID(k)] > 0 {
			vv[k] = v
		}
	}
	return vv
}

func (v VersionVector) Clone() VersionVector {
	return CreateVector(v)
}

func (v VersionVector) Increment(actorId ActorID) (Dot, error) {

	if v == nil {
		return Dot{}, errors.New("cannot increment a nil vector")
	}

	v[actorId]++

	return Dot{
		ActorID:  actorId,
		Sequence: v[actorId],
	}, nil
}

func (v VersionVector) Contains(dot Dot) bool {

	if dot.Sequence == 0 {
		return false
	}

	if v[dot.ActorID] >= dot.Sequence {
		return true
	}
	return false
}

func (v VersionVector) Merge(with VersionVector) VersionVector {
	merged := v.Clone()
	for vectorKey, withCount := range with {
		if withCount > merged[vectorKey] {
			merged[vectorKey] = withCount
		}
	}
	return merged
}

func (v VersionVector) Compare(other VersionVector) Order {
	srcIsGreater := false
	dstIsGreater := false

	for vectorKey, srcCount := range v {
		dstCount := other[vectorKey]
		if srcCount > dstCount {
			srcIsGreater = true
		} else if dstCount > srcCount {
			dstIsGreater = true
		}
	}

	for vectorKey, dstCount := range other {
		if _, ok := v[vectorKey]; !ok && dstCount > 0 {
			dstIsGreater = true
		}
	}

	switch {
	case !srcIsGreater && !dstIsGreater:
		return EQUAL
	case srcIsGreater && !dstIsGreater:
		return AFTER
	case dstIsGreater && !srcIsGreater:
		return BEFORE
	default:
		return CONCURRENT
	}
}
