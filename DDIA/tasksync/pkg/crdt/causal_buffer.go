package crdt

import (
	"bytes"
)

// OperationEnvelope is the causal unit exchanged between SyncEngine and regional Replicators.
// OpID uniquely identifies this operation; CausalContext holds the happens-before dependencies
// observed by the author at write time.
type OperationEnvelope struct {
	OpID          Dot           `json:"op_id"`
	BoardID       string        `json:"board_id"`
	EntityID      string        `json:"entity_id"`
	OpType        string        `json:"op_type"` // e.g. "card.set_desc", "card.add_tag", "comment.add"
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
// A nil initial vector starts empty.
func NewCausalBuffer(initial VersionVector) *CausalBuffer {
	return &CausalBuffer{
		Delivered: initial.Clone(),
		Pending:   make(map[Dot]OperationEnvelope),
	}
}

// Submit ingests an incoming OperationEnvelope and returns all newly deliverable operations
// in valid causal order (including any pending operations unblocked in cascade).
// Invalid (Sequence == 0) and already-delivered operations are ignored safely.
func (b *CausalBuffer) Submit(op OperationEnvelope) []OperationEnvelope {
	ready := make([]OperationEnvelope, 0)
	if op.OpID.Sequence == 0 || b.Delivered.Contains(op.OpID) {
		return ready
	}

	for actor, seq := range op.CausalContext {
		if !b.Delivered.Contains(Dot{ActorID: actor, Sequence: seq}) {
			b.Pending[op.OpID] = op.Clone()
			return ready
		}
	}

	if op.OpID.Sequence > b.Delivered[op.OpID.ActorID] {
		b.Delivered[op.OpID.ActorID] = op.OpID.Sequence
	}
	opClone := op.Clone()
	ready = append(ready, opClone)
	delete(b.Pending, op.OpID)

	for {
		progressed := false

		for pendingID, pendingOP := range b.Pending {
			canDeliver := true

			for actor, seq := range pendingOP.CausalContext {
				if !b.Delivered.Contains(Dot{ActorID: actor, Sequence: seq}) {
					canDeliver = false
					break
				}
			}

			if canDeliver {
				b.Delivered[pendingID.ActorID] = pendingID.Sequence
				delete(b.Pending, pendingID)
				ready = append(ready, pendingOP.Clone())
				progressed = true

			}
		}

		if !progressed {
			break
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
	operations := make([]OperationEnvelope, 0, len(b.Pending))
	for dot := range b.Pending {
		operations = append(operations, b.Pending[dot].Clone())
	}
	return operations
}
