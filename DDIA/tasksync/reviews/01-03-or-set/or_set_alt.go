//go:build ignore

package crdt

import (
	"fmt"
	"maps"
)

// ORSet implements an Observed-Remove (Add-Wins) Set without unbounded tombstones.
// Elements maps each present value to the non-empty set of active causal Dots justifying its presence.
// VersionVector tracks all Dots observed by this replica (both active and previously removed).
type ORSet[T comparable] struct {
	Elements      map[T]map[Dot]struct{} `json:"elements"`
	VersionVector VersionVector          `json:"versions"`
}

// NewORSet initializes an empty ORSet with a non-nil VersionVector.
// Passing nil to CreateVector matches NewMVRegister and avoids an extra throwaway map allocation.
func NewORSet[T comparable]() ORSet[T] {
	return ORSet[T]{
		Elements:      make(map[T]map[Dot]struct{}),
		VersionVector: CreateVector(nil),
	}
}

// Add records a new element observed under actor's next causal Dot.
func (s *ORSet[T]) Add(actor ActorID, elem T) error {
	newDot, err := s.VersionVector.Increment(actor)
	if err != nil {
		return fmt.Errorf("cannot increment version vector: %w", err)
	}

	if s.Elements == nil {
		s.Elements = make(map[T]map[Dot]struct{})
	}
	addDot(s.Elements, elem, newDot)
	return nil
}

// Remove deletes all locally observed Dots for elem without keeping tombstones.
// The VersionVector retains those Dots as observed, allowing removals to propagate on Merge.
func (s *ORSet[T]) Remove(elem T) {
	delete(s.Elements, elem)
}

// Contains reports whether elem has at least one active causal Dot.
// In Go, len(nil) == 0, so a single expression handles missing keys and nil maps safely.
func (s ORSet[T]) Contains(elem T) bool {
	return len(s.Elements[elem]) > 0
}

// Values returns a fresh slice containing all currently present elements.
func (s ORSet[T]) Values() []T {
	values := make([]T, 0, len(s.Elements))
	for elem, dots := range s.Elements {
		if len(dots) > 0 {
			values = append(values, elem)
		}
	}
	return values
}

// Clone returns a deep-isolated copy of Elements (outer + inner maps) and VersionVector.
// Skipping empty inner maps prevents malformed deserialized inputs from leaking empty keys.
func (s ORSet[T]) Clone() ORSet[T] {
	cloned := make(map[T]map[Dot]struct{}, len(s.Elements))
	for elem, dots := range s.Elements {
		if len(dots) == 0 {
			continue
		}
		cloned[elem] = maps.Clone(dots)
	}
	return ORSet[T]{
		Elements:      cloned,
		VersionVector: s.VersionVector.Clone(),
	}
}

// Merge reconciles two ORSets using causal context (ORSWOT) with Add-Wins semantics.
// Differences compared to pkg/crdt/or_set.go:
//  1. Uses a shared addDot helper to eliminate duplicated lazy inner-map initialization.
//  2. Pre-allocates the outer map using max(len(s.Elements), len(other.Elements)).
func (s ORSet[T]) Merge(other ORSet[T]) ORSet[T] {
	merged := make(map[T]map[Dot]struct{}, max(len(s.Elements), len(other.Elements)))

	for elem, dots := range s.Elements {
		for dot := range dots {
			if _, ok := other.Elements[elem][dot]; ok || !other.VersionVector.Contains(dot) {
				addDot(merged, elem, dot)
			}
		}
	}

	for elem, dots := range other.Elements {
		for dot := range dots {
			if !s.VersionVector.Contains(dot) {
				addDot(merged, elem, dot)
			}
		}
	}

	return ORSet[T]{
		Elements:      merged,
		VersionVector: s.VersionVector.Merge(other.VersionVector),
	}
}

func addDot[T comparable](target map[T]map[Dot]struct{}, elem T, dot Dot) {
	dots := target[elem]
	if dots == nil {
		dots = make(map[Dot]struct{})
		target[elem] = dots
	}
	dots[dot] = struct{}{}
}
