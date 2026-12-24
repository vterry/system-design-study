package crdt

import (
	"fmt"
	"maps"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"pgregory.net/rapid"
)

func makeEnv(actor ActorID, seq uint64, payload string, deps map[ActorID]uint64) OperationEnvelope {
	return OperationEnvelope{
		OpID:          Dot{ActorID: actor, Sequence: seq},
		BoardID:       "board-1",
		EntityID:      "card-1",
		OpType:        "comment.add",
		Payload:       []byte(payload),
		CausalContext: CreateVector(deps),
	}
}

func opIDs(ops []OperationEnvelope) []Dot {
	ids := make([]Dot, len(ops))
	for i, op := range ops {
		ids[i] = op.OpID
	}
	return ids
}

func TestCausalBuffer(t *testing.T) {
	t.Run("new buffer isolates initial version vector", func(t *testing.T) {
		initial := CreateVector(map[ActorID]uint64{"us": 2})
		buf := NewCausalBuffer(initial)

		initial["us"] = 99
		assert.Equal(t, uint64(2), buf.Delivered["us"])
		assert.Equal(t, 0, buf.PendingCount())
		assert.Empty(t, buf.PendingOps())

		empty := NewCausalBuffer(nil)
		assert.NotNil(t, empty.Delivered)
		assert.NotNil(t, empty.Pending)
		assert.Equal(t, 0, empty.PendingCount())
	})

	t.Run("envelope clone isolates payload and causal context", func(t *testing.T) {
		orig := makeEnv("us", 1, "hello", map[ActorID]uint64{"eu": 1})
		cloned := orig.Clone()

		orig.Payload[0] = 'X'
		orig.CausalContext["eu"] = 99

		assert.Equal(t, []byte("hello"), cloned.Payload)
		assert.Equal(t, uint64(1), cloned.CausalContext["eu"])
	})

	t.Run("submit", func(t *testing.T) {
		cases := []struct {
			name string
			run  func(t *testing.T)
		}{
			{
				name: "delivers operation immediately when dependencies are satisfied",
				run: func(t *testing.T) {
					buf := NewCausalBuffer(nil)
					opA := makeEnv("us", 1, "question", nil)

					ready := buf.Submit(opA)
					assert.Equal(t, []Dot{opA.OpID}, opIDs(ready))
					assert.Equal(t, 0, buf.PendingCount())
					assert.True(t, buf.Delivered.Contains(opA.OpID))
				},
			},
			{
				name: "write overtaking buffers reply until question arrives (A then B)",
				run: func(t *testing.T) {
					buf := NewCausalBuffer(nil)
					opA := makeEnv("us", 1, "question", nil)
					opB := makeEnv("eu", 1, "reply", map[ActorID]uint64{"us": 1})

					// Reply arrives before question (write overtaking between regions).
					ready := buf.Submit(opB)
					assert.Empty(t, ready)
					assert.Equal(t, 1, buf.PendingCount())
					assert.False(t, buf.Delivered.Contains(opB.OpID))

					// Question arrives -> unlocks reply in strict causal order [A, B].
					ready = buf.Submit(opA)
					assert.Equal(t, []Dot{opA.OpID, opB.OpID}, opIDs(ready))
					assert.Equal(t, 0, buf.PendingCount())
					assert.True(t, buf.Delivered.Contains(opA.OpID))
					assert.True(t, buf.Delivered.Contains(opB.OpID))
				},
			},
			{
				name: "multi-hop cascade release (C, B arrive before A)",
				run: func(t *testing.T) {
					buf := NewCausalBuffer(nil)
					opA := makeEnv("us", 1, "msg-1", nil)
					opB := makeEnv("eu", 1, "msg-2", map[ActorID]uint64{"us": 1})
					opC := makeEnv("ap", 1, "msg-3", map[ActorID]uint64{"us": 1, "eu": 1})

					assert.Empty(t, buf.Submit(opC))
					assert.Empty(t, buf.Submit(opB))
					assert.Equal(t, 2, buf.PendingCount())

					ready := buf.Submit(opA)
					assert.Equal(t, []Dot{opA.OpID, opB.OpID, opC.OpID}, opIDs(ready))
					assert.Equal(t, 0, buf.PendingCount())
				},
			},
			{
				name: "concurrent operations with no cross dependency deliver immediately",
				run: func(t *testing.T) {
					buf := NewCausalBuffer(nil)
					opUS := makeEnv("us", 1, "from-us", nil)
					opEU := makeEnv("eu", 1, "from-eu", nil)

					assert.Equal(t, []Dot{opUS.OpID}, opIDs(buf.Submit(opUS)))
					assert.Equal(t, []Dot{opEU.OpID}, opIDs(buf.Submit(opEU)))
					assert.Equal(t, 0, buf.PendingCount())
				},
			},
			{
				name: "duplicate delivered and duplicate pending operations are ignored",
				run: func(t *testing.T) {
					buf := NewCausalBuffer(nil)
					opA := makeEnv("us", 1, "A", nil)
					opB := makeEnv("eu", 1, "B", map[ActorID]uint64{"us": 2})

					require.Equal(t, []Dot{opA.OpID}, opIDs(buf.Submit(opA)))
					assert.Empty(t, buf.Submit(opA), "already-delivered duplicate must be ignored")

					assert.Empty(t, buf.Submit(opB))
					assert.Empty(t, buf.Submit(opB))
					assert.Equal(t, 1, buf.PendingCount(), "pending duplicate must not inflate buffer")
				},
			},
			{
				name: "invalid zero-sequence dot is ignored safely",
				run: func(t *testing.T) {
					buf := NewCausalBuffer(nil)
					invalid := makeEnv("us", 0, "bad", nil)

					assert.Empty(t, buf.Submit(invalid))
					assert.Equal(t, 0, buf.PendingCount())
					assert.Empty(t, buf.Delivered)
				},
			},
			{
				name: "operation with dependency already in initial vector delivers immediately",
				run: func(t *testing.T) {
					buf := NewCausalBuffer(CreateVector(map[ActorID]uint64{"us": 3}))
					op := makeEnv("eu", 1, "after-us-3", map[ActorID]uint64{"us": 3})

					ready := buf.Submit(op)
					assert.Equal(t, []Dot{op.OpID}, opIDs(ready))
					assert.Equal(t, 0, buf.PendingCount())
				},
			},
			{
				name: "pending ops snapshot isolates buffer internals",
				run: func(t *testing.T) {
					buf := NewCausalBuffer(nil)
					opB := makeEnv("eu", 1, "reply", map[ActorID]uint64{"us": 1})
					assert.Empty(t, buf.Submit(opB))

					snapshot := buf.PendingOps()
					require.Len(t, snapshot, 1)
					snapshot[0].Payload[0] = 'Z'
					snapshot[0].CausalContext["us"] = 99

					fresh := buf.PendingOps()
					require.Len(t, fresh, 1)
					assert.Equal(t, []byte("reply"), fresh[0].Payload)
					assert.Equal(t, uint64(1), fresh[0].CausalContext["us"])
				},
			},
			{
				name: "mutating caller envelope after submit does not corrupt buffered copy",
				run: func(t *testing.T) {
					buf := NewCausalBuffer(nil)
					opB := makeEnv("eu", 1, "reply", map[ActorID]uint64{"us": 1})
					assert.Empty(t, buf.Submit(opB))

					opB.Payload[0] = 'X'
					opB.CausalContext["us"] = 99

					opA := makeEnv("us", 1, "question", nil)
					ready := buf.Submit(opA)
					require.Len(t, ready, 2)
					assert.Equal(t, []byte("reply"), ready[1].Payload)
					assert.True(t, maps.Equal(
						CreateVector(map[ActorID]uint64{"us": 1}),
						ready[1].CausalContext,
					))
				},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, tc.run)
		}
	})

	t.Run("consistent prefix invariant under arbitrary delivery order (rapid)", func(t *testing.T) {
		rapid.Check(t, func(r *rapid.T) {
			ops := genCausalDAG(r)

			// Fisher-Yates shuffle driven by rapid for reproducible shrinking.
			shuffled := make([]OperationEnvelope, len(ops))
			copy(shuffled, ops)
			for i := len(shuffled) - 1; i > 0; i-- {
				j := rapid.IntRange(0, i).Draw(r, fmt.Sprintf("swap.%d", i))
				shuffled[i], shuffled[j] = shuffled[j], shuffled[i]
			}

			// Optionally duplicate one operation to simulate network retries.
			if len(shuffled) > 0 && rapid.Bool().Draw(r, "addDuplicate") {
				dupIdx := rapid.IntRange(0, len(shuffled)-1).Draw(r, "dupIdx")
				shuffled = append(shuffled, shuffled[dupIdx].Clone())
			}

			buf := NewCausalBuffer(nil)
			delivered := make([]OperationEnvelope, 0, len(ops))
			for _, op := range shuffled {
				delivered = append(delivered, buf.Submit(op)...)
			}

			// 1. Liveness: no valid operation remains stuck in the buffer.
			assert.Equal(r, 0, buf.PendingCount())
			// 2. Exact-once delivery: every operation is delivered exactly once.
			assert.Len(r, delivered, len(ops))

			// 3. Consistent Prefix Reads: every causal dependency is delivered before the op.
			seen := CreateVector(nil)
			for _, op := range delivered {
				for depActor, depSeq := range op.CausalContext {
					assert.True(
						r,
						seen.Contains(Dot{ActorID: depActor, Sequence: depSeq}),
						"op %v delivered before dependency %s:%d (seen=%v)",
						op.OpID, depActor, depSeq, seen,
					)
				}
				assert.False(r, seen.Contains(op.OpID), "op %v delivered more than once", op.OpID)
				if op.OpID.Sequence > seen[op.OpID.ActorID] {
					seen[op.OpID.ActorID] = op.OpID.Sequence
				}
			}
		})
	})
}

func genCausalDAG(r *rapid.T) []OperationEnvelope {
	actors := []ActorID{"us", "eu", "ap"}
	count := rapid.IntRange(1, 10).Draw(r, "opCount")

	actorSeq := make(map[ActorID]uint64, len(actors))
	ops := make([]OperationEnvelope, 0, count)

	for i := 0; i < count; i++ {
		actor := rapid.SampledFrom(actors).Draw(r, fmt.Sprintf("op.%d.actor", i))
		prevSeq := actorSeq[actor]
		nextSeq := prevSeq + 1
		actorSeq[actor] = nextSeq

		deps := make(map[ActorID]uint64)
		if prevSeq > 0 {
			// Each actor's own operations are causally ordered sequentially.
			deps[actor] = prevSeq
		}
		for _, other := range actors {
			if other == actor || actorSeq[other] == 0 {
				continue
			}
			depSeq := rapid.Uint64Range(0, actorSeq[other]).Draw(r, fmt.Sprintf("op.%d.dep.%s", i, other))
			if depSeq > 0 {
				deps[other] = depSeq
			}
		}

		ops = append(ops, makeEnv(actor, nextSeq, fmt.Sprintf("msg-%d", i), deps))
	}
	return ops
}
