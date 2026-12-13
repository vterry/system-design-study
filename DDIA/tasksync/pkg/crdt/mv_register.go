package crdt

type Sibling[T any] struct {
	Value T   `json:"value"`
	Dot   Dot `json:"dot"`
}

type MVRegister[T any] struct {
	Entries       []Sibling[T]  `json:"entries"`
	VersionVector VersionVector `json:"versions"`
}

func NewMVRegister[T any]() MVRegister[T] {
	return MVRegister[T]{
		Entries:       make([]Sibling[T], 0),
		VersionVector: CreateVector(nil),
	}
}

func (m *MVRegister[T]) Set(actor ActorID, value T) error {
	dot, err := m.VersionVector.Increment(actor)
	if err != nil {
		return err
	}

	siblings := []Sibling[T]{{Value: value, Dot: dot}}
	m.Entries = siblings

	return nil
}

func (m *MVRegister[T]) Values() []T {
	values := make([]T, len(m.Entries))
	for i, entry := range m.Entries {
		values[i] = entry.Value
	}
	return values
}

func (m *MVRegister[T]) Clone() MVRegister[T] {
	copies := make([]Sibling[T], len(m.Entries))
	copy(copies, m.Entries)
	vCopy := m.VersionVector.Clone()
	return MVRegister[T]{
		Entries:       copies,
		VersionVector: vCopy,
	}
}

func (m *MVRegister[T]) Merge(other MVRegister[T]) MVRegister[T] {
	activeDots := make(map[Dot]struct{})
	seen := make(map[Dot]struct{})

	survivor := make([]Sibling[T], 0)

	for _, entry := range other.Entries {
		activeDots[entry.Dot] = struct{}{}
	}

	for _, entry := range m.Entries {
		if _, exists := activeDots[entry.Dot]; exists || !other.VersionVector.Contains(entry.Dot) {
			seen[entry.Dot] = struct{}{}
			survivor = append(survivor, entry)
		}
	}

	for _, entry := range other.Entries {
		if _, exists := seen[entry.Dot]; !exists && !m.VersionVector.Contains(entry.Dot) {
			survivor = append(survivor, entry)
		}
	}

	mergedVector := m.VersionVector.Merge(other.VersionVector)
	return MVRegister[T]{
		Entries:       survivor,
		VersionVector: mergedVector,
	}
}
