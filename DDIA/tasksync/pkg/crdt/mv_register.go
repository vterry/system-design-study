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
	panic("not implemented")
}
