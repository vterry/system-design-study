//go:build ignore

package crdt

import (
	"cmp"
	"slices"
)

// Sibling represents a concurrent value paired with the causal Dot that wrote it.
type Sibling[T any] struct {
	Value T   `json:"value"`
	Dot   Dot `json:"dot"`
}

// MVRegister preserves concurrent writes as siblings until a causally superior write resolves them.
type MVRegister[T any] struct {
	Entries       []Sibling[T]  `json:"entries"`
	VersionVector VersionVector `json:"versions"`
}

// NewMVRegister initializes an empty MVRegister with a non-nil VersionVector.
func NewMVRegister[T any]() MVRegister[T] {
	return MVRegister[T]{
		Entries:       make([]Sibling[T], 0),
		VersionVector: CreateVector(nil),
	}
}

// Set records a new causal write from actor, replacing all previously observed siblings.
func (m *MVRegister[T]) Set(actor ActorID, value T) error {
	dot, err := m.VersionVector.Increment(actor)
	if err != nil {
		return err
	}

	m.Entries = []Sibling[T]{{Value: value, Dot: dot}}
	return nil
}

// Values returns a fresh slice containing the current sibling values.
func (m MVRegister[T]) Values() []T {
	values := make([]T, len(m.Entries))
	for i, entry := range m.Entries {
		values[i] = entry.Value
	}
	return values
}

// Clone returns a deep-isolated copy of the MVRegister (slice and VersionVector).
func (m MVRegister[T]) Clone() MVRegister[T] {
	entries := make([]Sibling[T], len(m.Entries))
	copy(entries, m.Entries)
	return MVRegister[T]{
		Entries:       entries,
		VersionVector: m.VersionVector.Clone(),
	}
}

// Merge combines two MVRegisters deterministically, preserving concurrent siblings
// and discarding entries causally dominated by the opposite VersionVector.
//
// Differences compared to pkg/crdt/mv_register.go:
//  1. Pre-allocates maps/slices with capacity hints to reduce heap reallocations.
//  2. Enforces seen-dot deduplication in BOTH loops to stay safe even on malformed
//     or duplicated entries coming from deserialization.
//  3. Sorts survivors deterministically by (Dot.ActorID, Dot.Sequence) so Merge(a, b)
//     and Merge(b, a) produce byte-for-byte identical slices for snapshots and UIs.
//  4. Uses value receivers on read-only/pure methods (Values, Clone, Merge) so callers
//     can chain operations cleanly without intermediate variables.
func (m MVRegister[T]) Merge(other MVRegister[T]) MVRegister[T] {
	activeInOther := make(map[Dot]struct{}, len(other.Entries))
	for _, entry := range other.Entries {
		activeInOther[entry.Dot] = struct{}{}
	}

	seen := make(map[Dot]struct{}, len(m.Entries)+len(other.Entries))
	survivors := make([]Sibling[T], 0, len(m.Entries)+len(other.Entries))

	for _, entry := range m.Entries {
		if _, alreadyAdded := seen[entry.Dot]; alreadyAdded {
			continue
		}
		_, stillActiveInOther := activeInOther[entry.Dot]
		if stillActiveInOther || !other.VersionVector.Contains(entry.Dot) {
			seen[entry.Dot] = struct{}{}
			survivors = append(survivors, entry)
		}
	}

	for _, entry := range other.Entries {
		if _, alreadyAdded := seen[entry.Dot]; alreadyAdded {
			continue
		}
		if !m.VersionVector.Contains(entry.Dot) {
			seen[entry.Dot] = struct{}{}
			survivors = append(survivors, entry)
		}
	}

	// Canonical ordering guarantees structural equality (not just set equality)
	// between a.Merge(b) and b.Merge(a), stabilizing JSON/Protobuf snapshots and UI lists.
	slices.SortFunc(survivors, func(a, b Sibling[T]) int {
		if c := cmp.Compare(a.Dot.ActorID, b.Dot.ActorID); c != 0 {
			return c
		}
		return cmp.Compare(a.Dot.Sequence, b.Dot.Sequence)
	})

	return MVRegister[T]{
		Entries:       survivors,
		VersionVector: m.VersionVector.Merge(other.VersionVector),
	}
}
