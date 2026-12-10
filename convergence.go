package bubblelint

import "go/constant"

// valueWidening makes cyclic value flow finite. The first value stays exact;
// after a numeric/string component changes, that component stays unknown for
// the rest of this cycle. Booleans, callable identities and T ownership already
// have finite domains and remain path sensitive. Both CFG interpreters and
// recursive calls use this same rule, rather than enumerating loop iterations.
type valueWidening[K comparable] struct {
	cells map[K]*wideningCell
}

type wideningCell struct {
	scalar, length, capacity             scalar
	collection                           byte
	scalarLost, lengthLost, capacityLost bool
}

func (w *valueWidening[K]) apply(values map[K]argumentValue) map[K]argumentValue {
	if w.cells == nil {
		w.cells = make(map[K]*wideningCell)
	}
	result := make(map[K]argumentValue, len(values))
	for key, value := range values {
		cell, seen := w.cells[key]
		if !seen {
			cell = &wideningCell{scalar: value.scalar}
			if value.collection != nil {
				cell.collection = value.collection.Kind
				cell.length, cell.capacity = value.collection.Length, value.collection.Capacity
			}
			w.cells[key] = cell
		} else {
			cell.scalarLost = cell.scalarLost || value.scalar != cell.scalar
			if value.collection != nil {
				cell.lengthLost = cell.lengthLost || cell.collection != value.collection.Kind || cell.length != value.collection.Length
				cell.capacityLost = cell.capacityLost || cell.collection != value.collection.Kind || cell.capacity != value.collection.Capacity
			}
		}
		if cell.scalarLost && value.scalar.Kind != constant.Bool {
			value.scalar = scalar{}
		}
		if value.collection != nil {
			header := *value.collection
			if cell.lengthLost {
				header.Length = scalar{}
			}
			if cell.capacityLost {
				header.Capacity = scalar{}
			}
			value.collection = &header
		}
		result[key] = value
	}
	return result
}

// cycleHeaders selects DFS backedge targets. Every reachable directed cycle
// crosses a selected header, including irreducible goto cycles. Keeping this
// graph operation independent of AST and fact types gives both engines the
// same convergence points.
func cycleHeaders(successors [][]int) []bool {
	headers := make([]bool, len(successors))
	if len(successors) == 0 {
		return headers
	}
	type cursor struct{ block, next int }
	color := make([]byte, len(successors))
	stack := []cursor{{block: 0}}
	color[0] = 1
	for len(stack) > 0 {
		top := &stack[len(stack)-1]
		if top.next == len(successors[top.block]) {
			color[top.block] = 2
			stack = stack[:len(stack)-1]
			continue
		}
		next := successors[top.block][top.next]
		top.next++
		if color[next] == 1 {
			headers[next] = true
		} else if color[next] == 0 {
			color[next] = 1
			stack = append(stack, cursor{block: next})
		}
	}
	return headers
}
