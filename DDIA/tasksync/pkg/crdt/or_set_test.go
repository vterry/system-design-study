package crdt

import (
	"fmt"
	"maps"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"pgregory.net/rapid"
)

func TestORSet(t *testing.T) {
	t.Run("local add contains remove and re-add", func(t *testing.T) {
		set := NewORSet[string]()
		assert.False(t, set.Contains("urgent"))
		assert.Empty(t, set.Values())

		require.NoError(t, set.Add("us01", "urgent"))
		require.NoError(t, set.Add("us01", "backend"))
		assert.True(t, set.Contains("urgent"))
		assert.True(t, set.Contains("backend"))
		assert.ElementsMatch(t, []string{"urgent", "backend"}, set.Values())

		set.Remove("urgent")
		assert.False(t, set.Contains("urgent"))
		assert.True(t, set.Contains("backend"))
		assert.ElementsMatch(t, []string{"backend"}, set.Values())
		_, hasEmptyKey := set.Elements["urgent"]
		assert.False(t, hasEmptyKey, "removed element must not leave an empty dot map")

		// Re-adding a previously removed element must succeed (unlike a 2P-Set).
		require.NoError(t, set.Add("us01", "urgent"))
		assert.True(t, set.Contains("urgent"))
		assert.ElementsMatch(t, []string{"urgent", "backend"}, set.Values())

		// Removing a non-existent element must be a safe no-op.
		set.Remove("non-existent")
		assert.ElementsMatch(t, []string{"urgent", "backend"}, set.Values())

		// Zero-value ORSet (nil VersionVector) must return an error on Add.
		var zero ORSet[string]
		assert.Error(t, zero.Add("us01", "x"))
	})

	t.Run("clone isolates outer map inner dot maps and version vector", func(t *testing.T) {
		orig := NewORSet[string]()
		require.NoError(t, orig.Add("us01", "urgent"))

		cloned := orig.Clone()
		require.NoError(t, cloned.Add("eu01", "urgent"))
		require.NoError(t, cloned.Add("eu01", "backend"))

		assert.ElementsMatch(t, []string{"urgent"}, orig.Values())
		assert.True(t, maps.Equal(
			map[Dot]struct{}{{ActorID: "us01", Sequence: 1}: {}},
			orig.Elements["urgent"],
		))
		assert.Equal(t, uint64(0), orig.VersionVector["eu01"])

		cloned.Remove("urgent")
		assert.True(t, orig.Contains("urgent"))
		assert.False(t, cloned.Contains("urgent"))
	})

	t.Run("merge", func(t *testing.T) {
		cases := []struct {
			name string
			run  func(t *testing.T)
		}{
			{
				name: "concurrent add and remove same tag favors add (Add-Wins)",
				run: func(t *testing.T) {
					base := NewORSet[string]()
					require.NoError(t, base.Add("us01", "urgent"))

					r1 := base.Clone()
					r2 := base.Clone()

					r1.Remove("urgent")
					require.NoError(t, r2.Add("eu01", "urgent"))

					expectedVV := CreateVector(map[ActorID]uint64{"us01": 1, "eu01": 1})
					for _, merged := range []ORSet[string]{r1.Merge(r2), r2.Merge(r1)} {
						assert.True(t, merged.Contains("urgent"))
						assert.ElementsMatch(t, []string{"urgent"}, merged.Values())
						assert.True(t, maps.Equal(expectedVV, merged.VersionVector))
					}
				},
			},
			{
				name: "concurrent remove on unseen tag does not cancel add",
				run: func(t *testing.T) {
					r1 := NewORSet[string]()
					r2 := NewORSet[string]()

					r1.Remove("urgent")
					require.NoError(t, r2.Add("eu01", "urgent"))

					for _, merged := range []ORSet[string]{r1.Merge(r2), r2.Merge(r1)} {
						assert.True(t, merged.Contains("urgent"))
						assert.ElementsMatch(t, []string{"urgent"}, merged.Values())
					}
				},
			},
			{
				name: "observed remove propagates across replicas",
				run: func(t *testing.T) {
					r1 := NewORSet[string]()
					require.NoError(t, r1.Add("us01", "urgent"))

					r2 := r1.Clone()
					r2.Remove("urgent")

					expectedVV := CreateVector(map[ActorID]uint64{"us01": 1})
					for _, merged := range []ORSet[string]{r1.Merge(r2), r2.Merge(r1)} {
						assert.False(t, merged.Contains("urgent"))
						assert.Empty(t, merged.Values())
						_, hasEmptyKey := merged.Elements["urgent"]
						assert.False(t, hasEmptyKey, "removed element must not leave an empty dot map")
						assert.True(t, maps.Equal(expectedVV, merged.VersionVector))
					}
				},
			},
			{
				name: "concurrent adds of different tags preserve union",
				run: func(t *testing.T) {
					r1 := NewORSet[string]()
					r2 := NewORSet[string]()
					require.NoError(t, r1.Add("us01", "backend"))
					require.NoError(t, r2.Add("eu01", "frontend"))

					for _, merged := range []ORSet[string]{r1.Merge(r2), r2.Merge(r1)} {
						assert.ElementsMatch(t, []string{"backend", "frontend"}, merged.Values())
					}
				},
			},
			{
				name: "remove then re-add survives merge with stale replica",
				run: func(t *testing.T) {
					r1 := NewORSet[string]()
					require.NoError(t, r1.Add("us01", "urgent"))

					r2 := r1.Clone()
					r2.Remove("urgent")
					require.NoError(t, r2.Add("eu01", "urgent"))

					for _, merged := range []ORSet[string]{r1.Merge(r2), r2.Merge(r1)} {
						assert.True(t, merged.Contains("urgent"))
						assert.ElementsMatch(t, []string{"urgent"}, merged.Values())
					}
				},
			},
			{
				name: "idempotency merge with self",
				run: func(t *testing.T) {
					r := NewORSet[string]()
					require.NoError(t, r.Add("us01", "urgent"))
					require.NoError(t, r.Add("eu01", "backend"))

					assertORSetEqual(t, r, r.Merge(r))
				},
			},
			{
				name: "merge with empty set",
				run: func(t *testing.T) {
					r := NewORSet[string]()
					require.NoError(t, r.Add("us01", "urgent"))
					empty := NewORSet[string]()

					assertORSetEqual(t, r, r.Merge(empty))
					assertORSetEqual(t, r, empty.Merge(r))
				},
			},
			{
				name: "merge isolates memory from inputs",
				run: func(t *testing.T) {
					r1 := NewORSet[string]()
					r2 := NewORSet[string]()
					require.NoError(t, r1.Add("us01", "urgent"))
					require.NoError(t, r2.Add("eu01", "backend"))

					merged := r1.Merge(r2)
					require.NoError(t, merged.Add("ap01", "urgent"))
					merged.Remove("backend")

					assert.ElementsMatch(t, []string{"urgent"}, r1.Values())
					assert.True(t, maps.Equal(
						map[Dot]struct{}{{ActorID: "us01", Sequence: 1}: {}},
						r1.Elements["urgent"],
					))
					assert.Equal(t, uint64(0), r1.VersionVector["ap01"])

					assert.True(t, r2.Contains("backend"))
					assert.Equal(t, uint64(0), r2.VersionVector["ap01"])
				},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, tc.run)
		}
	})

	t.Run("merge algebraic properties (rapid)", func(t *testing.T) {
		rapid.Check(t, func(r *rapid.T) {
			a := genORSet(r, "a")
			b := genORSet(r, "b")
			c := genORSet(r, "c")

			// Commutativity: Merge(a, b) == Merge(b, a)
			assertORSetEqual(r, a.Merge(b), b.Merge(a))

			// Associativity: Merge(Merge(a, b), c) == Merge(a, Merge(b, c))
			assertORSetEqual(r, a.Merge(b).Merge(c), a.Merge(b.Merge(c)))

			// Idempotency: Merge(a, a) == a
			assertORSetEqual(r, a, a.Merge(a))
		})
	})
}

func genORSet(r *rapid.T, label string) ORSet[string] {
	actors := []ActorID{"us", "eu", "ap", "mobile"}
	tags := []string{"urgent", "backend", "frontend", "bug"}

	rawVV := make(map[ActorID]uint64, len(actors))
	elements := make(map[string]map[Dot]struct{})

	for i, actor := range actors {
		maxSeq := rapid.Uint64Range(0, 4).Draw(r, fmt.Sprintf("%s.%s.maxSeq", label, actor))
		if maxSeq == 0 {
			continue
		}
		rawVV[actor] = maxSeq

		for seq := uint64(1); seq <= maxSeq; seq++ {
			active := rapid.Bool().Draw(r, fmt.Sprintf("%s.%s.%d.active", label, actor, seq))
			if !active {
				continue
			}
			// Deterministic (actor, seq) -> tag mapping ensures identical Dots always map to the same tag.
			tag := tags[(i+int(seq))%len(tags)]
			if elements[tag] == nil {
				elements[tag] = make(map[Dot]struct{})
			}
			elements[tag][Dot{ActorID: actor, Sequence: seq}] = struct{}{}
		}
	}

	return ORSet[string]{
		Elements:      elements,
		VersionVector: CreateVector(rawVV),
	}
}

func assertORSetEqual(t assert.TestingT, expected, actual ORSet[string]) {
	assert.ElementsMatch(t, expected.Values(), actual.Values())
	assert.True(t, maps.Equal(expected.VersionVector, actual.VersionVector))
	assert.Equal(t, len(expected.Elements), len(actual.Elements))
	for elem, expDots := range expected.Elements {
		assert.NotEmpty(t, expDots)
		assert.True(t, maps.Equal(expDots, actual.Elements[elem]))
	}
}
