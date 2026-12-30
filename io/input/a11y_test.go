// SPDX-License-Identifier: Unlicense OR MIT

package input

import (
	"image"
	"strconv"
	"testing"

	"github.com/Poseidoncode/loaves/io/event"
	"github.com/Poseidoncode/loaves/io/key"
	"github.com/Poseidoncode/loaves/io/pointer"
	"github.com/Poseidoncode/loaves/io/semantic"
	"github.com/Poseidoncode/loaves/op"
	"github.com/Poseidoncode/loaves/op/clip"
)

func TestSemanticFocusAndClick(t *testing.T) {
	var (
		ops op.Ops
		r   Router
	)
	a, b := new(int), new(int)
	filters := func(tag event.Tag) []event.Filter {
		return []event.Filter{
			key.FocusFilter{Target: tag},
			pointer.Filter{Target: tag, Kinds: pointer.Press | pointer.Release},
		}
	}
	frame := func() {
		ops.Reset()
		for i, tag := range []*int{a, b} {
			st := clip.Rect(image.Rect(0, i*50, 100, i*50+40)).Push(&ops)
			event.Op(&ops, tag)
			semantic.Button.Add(&ops)
			semantic.LabelOp(string(rune('A' + i))).Add(&ops)
			st.Pop()
		}
		r.Frame(&ops)
	}
	events(&r, -1, append(filters(a), filters(b)...)...)
	frame()
	ids := map[string]SemanticID{}
	for _, n := range r.AppendSemantics(nil) {
		ids[n.Desc.Label] = n.ID
	}
	if ids["A"] == 0 || ids["B"] == 0 {
		t.Fatalf("semantic tree lacks the buttons: %v", ids)
	}
	if f := r.SemanticFocus(); f != 0 {
		t.Errorf("focus before any is set: %d", f)
	}
	if got := r.AppendSemanticFocusable(nil); len(got) != 2 || got[0] != ids["A"] || got[1] != ids["B"] {
		t.Errorf("focusable nodes = %v, want A then B (%v)", got, ids)
	}

	if !r.FocusSemantic(ids["B"]) {
		t.Fatal("FocusSemantic(B) found no handler")
	}
	assertEventSequence(t, events(&r, -1, key.FocusFilter{Target: b}), key.FocusEvent{Focus: true})
	// Programs ask for their events again every frame.
	events(&r, -1, append(filters(a), filters(b)...)...)
	frame()
	if f := r.SemanticFocus(); f != ids["B"] {
		t.Errorf("SemanticFocus = %d, want B (%d)", f, ids["B"])
	}

	if !r.ClickSemantic(ids["A"]) {
		t.Fatal("ClickSemantic(A) found no node")
	}
	got := events(&r, -1, pointer.Filter{Target: a, Kinds: pointer.Press | pointer.Release})
	if len(got) != 2 || got[0].(pointer.Event).Kind != pointer.Press || got[1].(pointer.Event).Kind != pointer.Release {
		t.Errorf("A got %v, want a press and a release", got)
	}
	if r.ClickSemantic(12345) {
		t.Error("ClickSemantic of a missing node reported success")
	}
}

// TestSemanticIDKeepsAcrossState checks that a node keeps its ID when
// only its state changes, so that a screen reader hears "checked"
// rather than a new check box.
func TestSemanticIDKeepsAcrossState(t *testing.T) {
	var (
		ops op.Ops
		r   Router
	)
	id := func(checked bool, desc string) SemanticID {
		ops.Reset()
		st := clip.Rect(image.Rect(0, 0, 100, 40)).Push(&ops)
		semantic.CheckBox.Add(&ops)
		semantic.LabelOp("Agree").Add(&ops)
		semantic.SelectedOp(checked).Add(&ops)
		semantic.DescriptionOp(desc).Add(&ops)
		st.Pop()
		r.Frame(&ops)
		for _, n := range r.AppendSemantics(nil) {
			if n.Desc.Label == "Agree" {
				return n.ID
			}
		}
		t.Fatal("no check box in the tree")
		return 0
	}
	first := id(false, "")
	if second := id(true, "now checked"); second != first {
		t.Errorf("checking the box changed its ID from %d to %d", first, second)
	}
}

// BenchmarkSemanticFocusable lists the focusable nodes of 1,000 and
// 10,000 buttons, as the accessibility bridges do after each frame while
// a screen reader runs. The time should grow with the buttons, not with
// their square.
func BenchmarkSemanticFocusable(b *testing.B) {
	for _, n := range []int{1_000, 10_000} {
		b.Run(strconv.Itoa(n), func(b *testing.B) {
			var (
				ops op.Ops
				r   Router
			)
			tags := make([]int, n)
			for i := range tags {
				events(&r, -1, key.FocusFilter{Target: &tags[i]})
			}
			for i := range tags {
				st := clip.Rect(image.Rect(0, i*10, 100, i*10+8)).Push(&ops)
				event.Op(&ops, &tags[i])
				semantic.Button.Add(&ops)
				st.Pop()
			}
			r.Frame(&ops)
			if got := len(r.AppendSemanticFocusable(nil)); got != n {
				b.Fatalf("%d focusable nodes, want %d", got, n)
			}
			for b.Loop() {
				r.AppendSemanticFocusable(nil)
			}
		})
	}
}
