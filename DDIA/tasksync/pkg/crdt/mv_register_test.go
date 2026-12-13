package crdt

import (
	"fmt"
	"maps"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"pgregory.net/rapid"
)

func TestMVRegister(t *testing.T) {
	t.Run("local write and overwrite", func(t *testing.T) {
		reg := NewMVRegister[string]()
		assert.NoError(t, reg.Set("us01", "Title 1"))
		assert.Equal(t, []string{"Title 1"}, reg.Values())

		assert.NoError(t, reg.Set("us01", "Title 2"))
		assert.Equal(t, []string{"Title 2"}, reg.Values())
	})

	t.Run("clone isolates entries and version vector", func(t *testing.T) {
		orig := NewMVRegister[string]()
		require.NoError(t, orig.Set("us01", "Initial"))

		cloned := orig.Clone()
		require.NoError(t, cloned.Set("us01", "Mutated"))

		assert.Equal(t, []string{"Initial"}, orig.Values())
		assert.Equal(t, uint64(1), orig.VersionVector["us01"])
		assert.Equal(t, []string{"Mutated"}, cloned.Values())
		assert.Equal(t, uint64(2), cloned.VersionVector["us01"])
	})

	t.Run("merge", func(t *testing.T) {
		cases := []struct {
			name string
			run  func(t *testing.T)
		}{
			{
				name: "concurrent writes preserve both siblings",
				run: func(t *testing.T) {
					r1 := NewMVRegister[string]()
					r2 := NewMVRegister[string]()

					require.NoError(t, r1.Set("us01", "Draft US"))
					require.NoError(t, r2.Set("eu01", "Draft EU"))

					merged := r1.Merge(r2)
					assert.ElementsMatch(t, []string{"Draft US", "Draft EU"}, merged.Values())
					assert.True(t, maps.Equal(
						CreateVector(map[ActorID]uint64{"us01": 1, "eu01": 1}),
						merged.VersionVector,
					))
				},
			},
			{
				name: "causal dominance keeps only newer value",
				run: func(t *testing.T) {
					r1 := NewMVRegister[string]()
					require.NoError(t, r1.Set("us01", "v1"))

					r2 := r1.Clone()
					require.NoError(t, r2.Set("us01", "v2"))

					m12 := r1.Merge(r2)
					m21 := r2.Merge(r1)

					assert.Equal(t, []string{"v2"}, m12.Values())
					assert.Equal(t, []string{"v2"}, m21.Values())
					assert.True(t, maps.Equal(
						CreateVector(map[ActorID]uint64{"us01": 2}),
						m12.VersionVector,
					))
				},
			},
			{
				name: "causal overwrite after merge collapses siblings",
				run: func(t *testing.T) {
					r1 := NewMVRegister[string]()
					r2 := NewMVRegister[string]()

					require.NoError(t, r1.Set("us01", "Option A"))
					require.NoError(t, r2.Set("eu01", "Option B"))

					merged := r1.Merge(r2)
					require.Len(t, merged.Values(), 2)

					require.NoError(t, merged.Set("us01", "Resolved"))
					assert.Equal(t, []string{"Resolved"}, merged.Values())

					// Re-merging resolved state with stale replicas must keep only "Resolved".
					backIntoR1 := r1.Merge(merged)
					backIntoR2 := merged.Merge(r2)
					assert.Equal(t, []string{"Resolved"}, backIntoR1.Values())
					assert.Equal(t, []string{"Resolved"}, backIntoR2.Values())
				},
			},
			{
				name: "idempotency merge with self does not duplicate siblings",
				run: func(t *testing.T) {
					r1 := NewMVRegister[string]()
					r2 := NewMVRegister[string]()
					require.NoError(t, r1.Set("us01", "A"))
					require.NoError(t, r2.Set("eu01", "B"))

					concurrent := r1.Merge(r2)
					selfMerged := concurrent.Merge(concurrent)

					assert.Len(t, selfMerged.Entries, 2)
					assert.ElementsMatch(t, []string{"A", "B"}, selfMerged.Values())
					assert.True(t, maps.Equal(concurrent.VersionVector, selfMerged.VersionVector))
				},
			},
			{
				name: "merge with empty register",
				run: func(t *testing.T) {
					r := NewMVRegister[string]()
					require.NoError(t, r.Set("us01", "Only Value"))
					empty := NewMVRegister[string]()

					left := r.Merge(empty)
					right := empty.Merge(r)

					assert.Equal(t, []string{"Only Value"}, left.Values())
					assert.Equal(t, []string{"Only Value"}, right.Values())
					assert.True(t, maps.Equal(r.VersionVector, left.VersionVector))
					assert.True(t, maps.Equal(r.VersionVector, right.VersionVector))
				},
			},
			{
				name: "merge isolates memory from inputs",
				run: func(t *testing.T) {
					r1 := NewMVRegister[string]()
					r2 := NewMVRegister[string]()
					require.NoError(t, r1.Set("us01", "US"))
					require.NoError(t, r2.Set("eu01", "EU"))

					merged := r1.Merge(r2)
					require.NoError(t, merged.Set("ap01", "Winner"))

					assert.Equal(t, []string{"US"}, r1.Values())
					assert.Equal(t, []string{"EU"}, r2.Values())
					assert.Equal(t, uint64(0), r1.VersionVector["ap01"])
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
			a := genMVRegister(r, "a")
			b := genMVRegister(r, "b")
			c := genMVRegister(r, "c")

			// Commutativity: Merge(a, b) == Merge(b, a)
			ab := a.Merge(b)
			ba := b.Merge(a)
			assert.ElementsMatch(r, ab.Entries, ba.Entries)
			assert.True(r, maps.Equal(ab.VersionVector, ba.VersionVector))

			// Associativity: Merge(Merge(a, b), c) == Merge(a, Merge(b, c))
			left := ab.Merge(c)
			bc := b.Merge(c)
			right := a.Merge(bc)
			assert.ElementsMatch(r, left.Entries, right.Entries)
			assert.True(r, maps.Equal(left.VersionVector, right.VersionVector))

			// Idempotency: Merge(a, a) == a
			aa := a.Merge(a)
			assert.ElementsMatch(r, a.Entries, aa.Entries)
			assert.True(r, maps.Equal(a.VersionVector, aa.VersionVector))
		})
	})
}

func genMVRegister(r *rapid.T, label string) MVRegister[string] {
	actors := []ActorID{"us", "eu", "ap", "mobile"}
	raw := make(map[ActorID]uint64, len(actors))
	entries := make([]Sibling[string], 0, len(actors))

	for _, actor := range actors {
		seq := rapid.Uint64Range(0, 5).Draw(r, fmt.Sprintf("%s.%s.seq", label, actor))
		if seq == 0 {
			continue
		}
		raw[actor] = seq
		include := rapid.Bool().Draw(r, fmt.Sprintf("%s.%s.active", label, actor))
		if include {
			entries = append(entries, Sibling[string]{
				Value: fmt.Sprintf("%s:%d", actor, seq),
				Dot:   Dot{ActorID: actor, Sequence: seq},
			})
		}
	}

	return MVRegister[string]{
		Entries:       entries,
		VersionVector: CreateVector(raw),
	}
}
