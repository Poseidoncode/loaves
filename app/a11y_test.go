// SPDX-License-Identifier: Unlicense OR MIT

package app

import (
	"testing"

	"github.com/Poseidoncode/loaves/io/input"
	"github.com/Poseidoncode/loaves/io/semantic"
)

// tree builds a snapshot from nodes given as parent, desc pairs; IDs are
// the positions plus one, and the first node is the root.
func a11yTestTree(parents []input.SemanticID, descs []input.SemanticDesc, focusable ...input.SemanticID) *a11yTree {
	t := &a11yTree{Root: 1, Nodes: map[input.SemanticID]*a11yNode{}}
	for i, d := range descs {
		id := input.SemanticID(i + 1)
		t.Nodes[id] = &a11yNode{ID: id, Parent: parents[i], Desc: d}
		t.Order = append(t.Order, id)
		if p := t.Nodes[parents[i]]; p != nil {
			p.Children = append(p.Children, id)
		}
	}
	for _, id := range focusable {
		t.Nodes[id].Focusable = true
	}
	t.nameNodes()
	return t
}

func TestA11yNames(t *testing.T) {
	click := input.ClickGesture
	tr := a11yTestTree(
		[]input.SemanticID{0, 1, 2, 1, 4, 1, 1, 1},
		[]input.SemanticDesc{
			{},                       // 1 root
			{Class: semantic.Button}, // 2 a button named by its content
			{Label: "Save"},          // 3 its label
			{Label: "Email"},         // 4 a text field's label around
			{Class: semantic.Editor}, // 5 Gio's editor
			{Label: "Volume", Description: "65%", Gestures: click},                   // 6 a slider
			{Label: "Temperature", Description: "74.0 (66.8–74.0)", Gestures: click}, // 7 a chart
			{Class: semantic.CheckBox, Label: "Agree", Selected: true},               // 8
		},
		6,
	)
	for _, c := range []struct {
		id         input.SemanticID
		role       a11yRole
		name, desc string
	}{
		{2, roleButton, "Save", ""},
		{3, roleLabel, "Save", ""},
		{4, roleGroup, "", ""},
		{5, roleEditor, "Email", ""},
		{6, roleSlider, "Volume", "65%"},
		{7, roleChart, "Temperature", "74.0 (66.8–74.0)"},
		{8, roleCheckBox, "Agree", ""},
	} {
		n := tr.Nodes[c.id]
		if n.Role() != c.role || n.Name() != c.name || n.Description() != c.desc {
			t.Errorf("node %d: role %d name %q description %q; want %d %q %q", c.id, n.Role(), n.Name(), n.Description(), c.role, c.name, c.desc)
		}
	}
	if !tr.Nodes[8].Checkable() || tr.Nodes[2].Checkable() {
		t.Error("only the check box is checkable")
	}
}
