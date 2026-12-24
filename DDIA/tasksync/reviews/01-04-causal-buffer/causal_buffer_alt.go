//go:build ignore

package crdt

import (
	"bytes"
	"cmp"
	"slices"
)

// OperationEnvelope is the causal unit exchanged between SyncEngine and regional Replicators.
type OperationEnvelope struct {
	OpID          Dot           `json:"op_id"`
	BoardID       string        `json:"board_id"`
	EntityID      string        `json:"entity_id"`
	OpType        string        `json:"op_type"`
	Payload       []byte        `json:"payload"`
	CausalContext VersionVector `json:"causal_context"`
}

// Clone returns an isolated copy of the envelope (Payload slice and CausalContext map).
func (e OperationEnvelope) Clone() OperationEnvelope {
	return OperationEnvelope{
		OpID:          e.OpID,
		BoardID:       e.BoardID,
		EntityID:      e.EntityID,
		OpType:        e.OpType,
		Payload:       bytes.Clone(e.Payload),
		CausalContext: e.CausalContext.Clone(),
	}
}

// CausalBuffer retains out-of-order operations whose CausalContext is not yet dominated by
// Delivered, and releases blocked operations in cascade once their dependencies arrive.
type CausalBuffer struct {
	Delivered VersionVector             `json:"delivered"`
	Pending   map[Dot]OperationEnvelope `json:"pending"`
}

// NewCausalBuffer creates a CausalBuffer initialized with an isolated copy of initial.
func NewCausalBuffer(initial VersionVector) *CausalBuffer {
	return &CausalBuffer{
		Delivered: initial.Clone(),
		Pending:   make(map[Dot]OperationEnvelope),
	}
}

// Submit ingests an incoming OperationEnvelope and returns all newly deliverable operations
// in valid, deterministic causal order.
//
// Differences compared to pkg/crdt/causal_buffer.go:
//  1. Extracts isReady helper (also ignoring raw zero-sequence entries in CausalContext).
//  2. Avoids cloning duplicate pending envelopes when op.OpID is already buffered.
//  3. Uses a shared deliver helper that guards monotonic advancement of Delivered.
//  4. Releases newly unblocked pending ops in deterministic (ActorID, Sequence) order per round.
func (b *CausalBuffer) Submit(op OperationEnvelope) []OperationEnvelope {
	if op.OpID.Sequence == 0 || b.Delivered.Contains(op.OpID) {
		return nil
	}

	if !b.isReady(op) {
		if _, exists := b.Pending[op.OpID]; !exists {
			b.Pending[op.OpID] = op.Clone()
		}
		return nil
	}

	ready := []OperationEnvelope{b.deliver(op)}

	for {
		var unblocked []Dot
		for id, pendingOp := range b.Pending {
			if b.isReady(pendingOp) {
				unblocked = append(unblocked, id)
			}
		}
		if len(unblocked) == 0 {
			break
		}

		// Canonical ordering makes cascade replay deterministic regardless of Go map iteration order.
		slices.SortFunc(unblocked, func(a, b Dot) int {
			if c := cmp.Compare(a.ActorID, b.ActorID); c != 0 {
				return c
			}
			return cmp.Compare(a.Sequence, b.Sequence)
		})

		for _, id := range unblocked {
			pendingOp := b.Pending[id]
			ready = append(ready, b.deliver(pendingOp))
		}
	}

	return ready
}

// PendingCount returns the number of operations currently waiting for missing causal dependencies.
func (b *CausalBuffer) PendingCount() int {
	return len(b.Pending)
}

// PendingOps returns an isolated snapshot of all currently buffered operations.
func (b *CausalBuffer) PendingOps() []OperationEnvelope {
	ops := make([]OperationEnvelope, 0, len(b.Pending))
	for _, op := range b.Pending {
		ops = append(ops, op.Clone())
	}
	return ops
}

func (b *CausalBuffer) isReady(op OperationEnvelope) bool {
	for actor, seq := range op.CausalContext {
		if seq == 0 {
			continue
		}
		if !b.Delivered.Contains(Dot{ActorID: actor, Sequence: seq}) {
			return false
		}
	}
	return true
}

func (b *CausalBuffer) deliver(op OperationEnvelope) OperationEnvelope {
	if op.OpID.Sequence > b.Delivered[op.OpID.ActorID] {
		b.Delivered[op.OpID.ActorID] = op.OpID.Sequence
	}
	delete(b.Pending, op.OpID)
	return op.Clone()
}
