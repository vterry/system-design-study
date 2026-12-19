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

func NewORSet[T comparable]() ORSet[T] {
	initVector := make(map[ActorID]uint64)
	return ORSet[T]{
		Elements:      make(map[T]map[Dot]struct{}),
		VersionVector: CreateVector(initVector),
	}
}

func (s *ORSet[T]) Add(actor ActorID, elem T) error {
	newDot, err := s.VersionVector.Increment(actor)
	if err != nil {
		return fmt.Errorf("cannot increment due to error: %w", err)
	}

	if s.Elements == nil {
		s.Elements = make(map[T]map[Dot]struct{})
	}

	dots, ok := s.Elements[elem]
	if !ok || dots == nil {
		dots = make(map[Dot]struct{})
		s.Elements[elem] = dots
	}

	dots[newDot] = struct{}{}

	return nil
}

func (s *ORSet[T]) Remove(elem T) {
	delete(s.Elements, elem)
}

func (s ORSet[T]) Contains(elem T) bool {
	if _, ok := s.Elements[elem]; ok && len(s.Elements[elem]) > 0 {
		return true
	}
	return false
}

func (s ORSet[T]) Values() []T {
	values := make([]T, 0, len(s.Elements))
	for elem, dots := range s.Elements {
		if len(dots) > 0 {
			values = append(values, elem)
		}
	}
	return values
}

func (s ORSet[T]) Clone() ORSet[T] {
	values := make(map[T]map[Dot]struct{}, len(s.Elements))
	for elem, dots := range s.Elements {
		values[elem] = maps.Clone(dots)
	}
	return ORSet[T]{
		Elements:      values,
		VersionVector: s.VersionVector.Clone(),
	}
}

func (s ORSet[T]) Merge(other ORSet[T]) ORSet[T] {
	merged := make(map[T]map[Dot]struct{})

	for elem, dots := range s.Elements {
		for dot := range dots {
			if _, ok := other.Elements[elem][dot]; ok || !other.VersionVector.Contains(dot) {
				if merged[elem] == nil {
					merged[elem] = make(map[Dot]struct{})
				}
				merged[elem][dot] = struct{}{}
			}
		}
	}

	for elem, dots := range other.Elements {
		for dot := range dots {
			if !s.VersionVector.Contains(dot) {
				if merged[elem] == nil {
					merged[elem] = make(map[Dot]struct{})
				}
				merged[elem][dot] = struct{}{}
			}
		}
	}

	return ORSet[T]{
		Elements:      merged,
		VersionVector: s.VersionVector.Merge(other.VersionVector),
	}
}
