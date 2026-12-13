package crdt

import (
	"maps"
	"testing"

	"github.com/stretchr/testify/assert"
	"pgregory.net/rapid"
)

func TestVersionVector(t *testing.T) {
	t.Run("create a new vector", func(t *testing.T) {
		initial := map[ActorID]uint64{
			"leader-01": 1,
			"leader-02": 2,
		}
		got := CreateVector(initial)
		assert.True(t, maps.Equal(initial, got))
	})

	t.Run("create ignoring zeros", func(t *testing.T) {
		initial := map[ActorID]uint64{
			"leader-01": 0,
			"leader-02": 2,
		}
		got := CreateVector(initial)
		assert.False(t, maps.Equal(initial, got))
	})

	t.Run("check maps isolations", func(t *testing.T) {
		initial := map[ActorID]uint64{
			"leader-01": 1,
		}

		got := CreateVector(initial)
		initial["leader-01"] = 99

		assert.True(t, got["leader-01"] == 1)
		assert.NotEqual(t, got["leader-01"], initial["leader-01"])
		assert.True(t, got["leader-01"] != 99)
	})

	t.Run("check not initialized entries", func(t *testing.T) {
		cases := []struct {
			name  string
			input map[ActorID]uint64
		}{
			{
				name:  "nil map",
				input: nil,
			},
			{
				name:  "empty map",
				input: map[ActorID]uint64{},
			},
		}

		for _, c := range cases {
			t.Run(c.name, func(*testing.T) {
				got := CreateVector(c.input)
				assert.NotNil(t, got)
				assert.True(t, len(got) == 0)
				got["new-leader"] = 1
			})
		}
	})

	t.Run("clone a vector", func(t *testing.T) {
		initial := map[ActorID]uint64{
			"leader-01": 1,
			"leader02":  2,
		}

		vector := CreateVector(initial)
		got := vector.Clone()
		assert.True(t, maps.Equal(vector, got))
	})

	t.Run("check isolation between vectors", func(t *testing.T) {
		initial := map[ActorID]uint64{
			"leader-01": 1,
			"leader02":  2,
		}

		vector := CreateVector(initial)
		got := vector.Clone()
		vector["leader-01"] = 4

		assert.True(t, vector["leader-01"] == 4)
		assert.NotEqual(t, got["leader-01"], vector["leader-01"])
		assert.True(t, got["leader-01"] != 4)
	})

	t.Run("check monotonic sequence", func(t *testing.T) {

		expectedMap := map[ActorID]uint64{
			"leader-01": 2,
			"leader-02": 1,
		}

		vector := CreateVector(nil)
		nVector := VersionVector(nil)
		dot1, err := vector.Increment("leader-01")
		assert.NoError(t, err)
		assert.Equal(t, Dot{ActorID: "leader-01", Sequence: 1}, dot1)

		dot2, err := vector.Increment("leader-01")
		assert.NoError(t, err)
		assert.Equal(t, Dot{ActorID: "leader-01", Sequence: 2}, dot2)

		dot3, err := vector.Increment("leader-02")
		assert.NoError(t, err)
		assert.Equal(t, Dot{ActorID: "leader-02", Sequence: 1}, dot3)
		assert.True(t, maps.Equal(expectedMap, vector))

		_, err = nVector.Increment("leader-01")
		assert.Error(t, err)
	})

	t.Run("check contains observed dots", func(t *testing.T) {
		cases := []struct {
			name           string
			reference      Dot
			vector         VersionVector
			expectedResult bool
		}{
			{
				name: "past dot checked",
				reference: Dot{
					ActorID:  "leader-01",
					Sequence: 1,
				},
				vector:         CreateVector(map[ActorID]uint64{"leader-01": 2}),
				expectedResult: true,
			},
			{
				name: "current position",
				reference: Dot{
					ActorID:  "leader-01",
					Sequence: 2,
				},
				vector:         CreateVector(map[ActorID]uint64{"leader-01": 2}),
				expectedResult: true,
			},
			{
				name: "event not observed",
				reference: Dot{
					ActorID:  "leader-01",
					Sequence: 3,
				},
				vector:         CreateVector(map[ActorID]uint64{"leader-01": 2}),
				expectedResult: false,
			},
			{
				name: "unkown event",
				reference: Dot{
					ActorID:  "leader-02",
					Sequence: 3,
				},
				vector:         CreateVector(map[ActorID]uint64{"leader-01": 2}),
				expectedResult: false,
			},
			{
				name: "zero sequence",
				reference: Dot{
					ActorID:  "leader-01",
					Sequence: 0,
				},
				vector:         CreateVector(map[ActorID]uint64{"leader-01": 0}),
				expectedResult: false,
			},
			{
				name:           "not initialized dot",
				reference:      Dot{},
				vector:         CreateVector(map[ActorID]uint64{"leader-01": 0}),
				expectedResult: false,
			},
		}

		for _, c := range cases {
			t.Run(c.name, func(*testing.T) {
				assert.Equal(t, c.expectedResult, c.vector.Contains(c.reference))
			})
		}
	})

	t.Run("merge max value per actor", func(t *testing.T) {
		v1 := CreateVector(map[ActorID]uint64{"us": 3, "eu": 1})
		v2 := CreateVector(map[ActorID]uint64{"us": 1, "eu": 4, "ap": 2})
		expected := CreateVector(map[ActorID]uint64{"us": 3, "eu": 4, "ap": 2})

		got := v1.Merge(v2)
		assert.True(t, maps.Equal(expected, got))
	})

	t.Run("merge max value ensure simetry", func(t *testing.T) {
		v1 := CreateVector(map[ActorID]uint64{"us": 3, "eu": 1})
		v2 := CreateVector(map[ActorID]uint64{"us": 1, "eu": 4, "ap": 2})
		expected := CreateVector(map[ActorID]uint64{"us": 3, "eu": 4, "ap": 2})

		got := v2.Merge(v1)
		assert.True(t, maps.Equal(expected, got))
	})

	t.Run("merge with emptyy value", func(t *testing.T) {
		v1 := CreateVector(map[ActorID]uint64{"us": 3, "eu": 1})
		v2 := CreateVector(map[ActorID]uint64{})
		expected := CreateVector(map[ActorID]uint64{"us": 3, "eu": 1})

		got := v1.Merge(v2)
		assert.True(t, maps.Equal(expected, got))
	})

	t.Run("ensure isolation during merge", func(t *testing.T) {
		v1 := CreateVector(map[ActorID]uint64{"us": 3, "eu": 1})
		v2 := CreateVector(map[ActorID]uint64{"us": 1, "eu": 4, "ap": 2})
		expected := CreateVector(map[ActorID]uint64{"us": 3, "eu": 4, "ap": 2})

		got := v1.Merge(v2)
		assert.True(t, maps.Equal(expected, got))
		assert.True(t, v1["us"] == 3)
		assert.Equal(t, uint64(0), v1["ap"])
		assert.True(t, v2["us"] == 1)
		assert.True(t, v2["eu"] == 4)
	})

	rapid.Check(t, func(r *rapid.T) {
		v1 := genVersionVector(r, "v1")
		v2 := genVersionVector(r, "v2")
		v3 := genVersionVector(r, "v3")

		left := v1.Merge(v2).Merge(v3)
		right := v1.Merge(v2.Merge(v3))

		assert.True(t, maps.Equal(left, right))
		assert.True(t, maps.Equal(v1.Merge(v2), v2.Merge(v1)))
		assert.True(t, maps.Equal(v1.Merge(v1), v1))
	})

	t.Run("test vector comparison", func(t *testing.T) {
		cases := []struct {
			name           string
			reference      VersionVector
			compareTo      VersionVector
			expectedResult Order
		}{
			{
				name:           "Equal",
				reference:      CreateVector(map[ActorID]uint64{"us": 3, "eu": 1}),
				compareTo:      CreateVector(map[ActorID]uint64{"us": 3, "eu": 1}),
				expectedResult: EQUAL,
			},
			{
				name:           "Before",
				reference:      CreateVector(map[ActorID]uint64{"us": 1}),
				compareTo:      CreateVector(map[ActorID]uint64{"us": 1, "eu": 1}),
				expectedResult: BEFORE,
			},
			{
				name:           "After",
				reference:      CreateVector(map[ActorID]uint64{"us": 3, "eu": 1}),
				compareTo:      CreateVector(map[ActorID]uint64{"us": 1, "eu": 1}),
				expectedResult: AFTER,
			},
			{
				name:           "Concurrent",
				reference:      CreateVector(map[ActorID]uint64{"us": 3, "eu": 1}),
				compareTo:      CreateVector(map[ActorID]uint64{"us": 3, "pt": 1}),
				expectedResult: CONCURRENT,
			},
			{
				name:           "Empty vectors",
				reference:      CreateVector(nil),
				compareTo:      CreateVector(map[ActorID]uint64{"us": 3, "pt": 1}),
				expectedResult: BEFORE,
			},
			{
				name:           "Concurrency on same key",
				reference:      CreateVector(map[ActorID]uint64{"us": 2, "eu": 1}),
				compareTo:      CreateVector(map[ActorID]uint64{"us": 1, "eu": 2}),
				expectedResult: CONCURRENT,
			},
		}

		for _, c := range cases {
			t.Run(c.name, func(*testing.T) {
				assert.Equal(t, c.expectedResult, c.reference.Compare(c.compareTo))
			})
		}
	})
}

func genVersionVector(t *rapid.T, label string) VersionVector {
	possible_leaders := []ActorID{"us", "eu", "ap", "mobile"}

	key := rapid.SampledFrom(possible_leaders)
	value := rapid.Uint64Range(0, 20)
	gotMap := rapid.MapOf(key, value)

	selectedMap := gotMap.Draw(t, label)
	return CreateVector(selectedMap)
}
