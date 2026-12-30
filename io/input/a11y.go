// SPDX-License-Identifier: Unlicense OR MIT

package input

import (
	"github.com/Poseidoncode/loaves/f32"
	"github.com/Poseidoncode/loaves/io/pointer"
)

// This file holds what the desktop accessibility bridges (AT-SPI, UI
// Automation, NSAccessibility) need beyond the semantic tree: which node
// has the keyboard focus, which nodes can take it, and ways to focus and
// click a node for an assistive technology.

func (q *Router) ensureSemanticIDs() {
	q.pointer.collector.q = &q.pointer.queue
	q.pointer.collector.ensureRoot()
	q.pointer.queue.assignSemIDs()
}

// semanticAncestor returns the semantic ID of the area or of its nearest
// ancestor that has one.
func (q *pointerQueue) semanticAncestor(area int) SemanticID {
	for area >= 0 && area < len(q.areas) {
		if id := q.areas[area].semantic.id; id != 0 {
			return id
		}
		area = q.areas[area].parent
	}
	return 0
}

// semanticArea returns the area of a semantic node, or -1.
func (q *pointerQueue) semanticArea(id SemanticID) int {
	for i := range q.areas {
		if q.areas[i].semantic.id == id {
			return i
		}
	}
	return -1
}

// SemanticFocus returns the semantic node that holds the keyboard focus,
// or zero if nothing has it.
func (q *Router) SemanticFocus() SemanticID {
	focus := q.lastState().focus
	if focus == nil {
		return 0
	}
	q.ensureSemanticIDs()
	for _, e := range q.key.queue.dirOrder {
		if e.tag == focus {
			return q.pointer.queue.semanticAncestor(e.area)
		}
	}
	return 0
}

// AppendSemanticFocusable appends the semantic nodes that can take the
// keyboard focus, in Tab order, and returns the result. A node is listed
// once even if it holds several focusable handlers.
func (q *Router) AppendSemanticFocusable(ids []SemanticID) []SemanticID {
	q.ensureSemanticIDs()
	// A set of the nodes listed: looking through the list for each
	// handler would take time growing with the square of the controls.
	seen := make(map[SemanticID]struct{}, len(q.key.queue.dirOrder))
	for _, e := range q.key.queue.dirOrder {
		id := q.pointer.queue.semanticAncestor(e.area)
		if id == 0 {
			continue
		}
		if _, dup := seen[id]; !dup {
			seen[id] = struct{}{}
			ids = append(ids, id)
		}
	}
	return ids
}

// FocusSemantic moves the keyboard focus to the first focusable handler
// of a semantic node, and reports whether it found one.
func (q *Router) FocusSemantic(id SemanticID) bool {
	q.ensureSemanticIDs()
	for _, e := range q.key.queue.dirOrder {
		if q.pointer.queue.semanticAncestor(e.area) != id {
			continue
		}
		state := q.lastState()
		kstate, evts := q.key.queue.Focus(q.handlers, state.keyState, e.tag)
		state.keyState = kstate
		q.changeState(nil, state, evts)
		return true
	}
	return false
}

// ClickSemantic clicks the middle of a semantic node, as a tap would,
// and reports whether the node exists.
func (q *Router) ClickSemantic(id SemanticID) bool {
	q.ensureSemanticIDs()
	area := q.pointer.queue.semanticArea(id)
	if area < 0 {
		return false
	}
	b := q.pointer.queue.areas[area].bounds()
	center := b.Max.Add(b.Min).Div(2)
	e := pointer.Event{
		Position: f32.Pt(float32(center.X), float32(center.Y)),
		Source:   pointer.Touch,
	}
	state := q.lastState()
	e.Kind = pointer.Press
	q.changeState(nil, state, q.pointer.queue.Deliver(q.handlers, area, e))
	e.Kind = pointer.Release
	q.changeState(nil, state, q.pointer.queue.Deliver(q.handlers, area, e))
	return true
}
