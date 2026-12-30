// SPDX-License-Identifier: Unlicense OR MIT

package app

import (
	"image"
	"strings"
	"time"

	"github.com/Poseidoncode/loaves/io/input"
	"github.com/Poseidoncode/loaves/io/semantic"
)

// This file connects a window's semantic tree to the desktop platforms'
// accessibility interfaces (AT-SPI on Linux, UI Automation on Windows,
// NSAccessibility on macOS), so that screen readers such as Orca,
// Narrator, NVDA and VoiceOver can read and operate Gio programs. Android
// has its own bridge in os_android.go.
//
// The window builds a snapshot of the tree after each frame, only while
// an assistive technology listens, and hands it to the platform's bridge.
// Bridges answer the assistive technology from their own threads using
// the latest snapshot, and act on the window (focus, click) by running a
// function on the window's goroutine.

// a11yBridge is a platform's accessibility bridge for one window.
type a11yBridge interface {
	// active reports whether an assistive technology may be listening,
	// so that the window keeps snapshots up to date.
	active() bool
	// update receives a new snapshot on the window's goroutine.
	update(t *a11yTree)
	// close disconnects the bridge.
	close()
}

// a11yTree is an immutable snapshot of a window's semantic tree.
type a11yTree struct {
	Root  input.SemanticID
	Focus input.SemanticID
	Nodes map[input.SemanticID]*a11yNode
	// Order lists the nodes depth first, the root first.
	Order []input.SemanticID
	// Title, Focused and Size come from the window's configuration.
	Title   string
	Focused bool
	Size    image.Point
	// Origin is the window's position on the screen, if HasOrigin.
	Origin    image.Point
	HasOrigin bool
}

// a11yNode is one node of a snapshot.
type a11yNode struct {
	ID, Parent input.SemanticID
	Children   []input.SemanticID
	Desc       input.SemanticDesc
	// Focusable reports whether the node can take the keyboard focus.
	Focusable bool
	// Text and Caret are the text around the caret and its offset in
	// runes, for an editor with the focus.
	Text  string
	Caret int

	name, description string
}

// Role is the kind of control a node is, for the bridges.
func (n *a11yNode) Role() a11yRole {
	switch n.Desc.Class {
	case semantic.Button:
		return roleButton
	case semantic.CheckBox:
		return roleCheckBox
	case semantic.Editor:
		return roleEditor
	case semantic.RadioButton:
		return roleRadioButton
	case semantic.Switch:
		return roleSwitch
	}
	switch {
	case n.Desc.Gestures&input.ClickGesture != 0 && n.Desc.Label != "" && n.Desc.Description != "":
		// A named control that shows a value, such as a slider or a
		// number field that is dragged; or, when it can't take the
		// focus, a picture that describes itself, such as a chart.
		if n.Focusable {
			return roleSlider
		}
		return roleChart
	case n.Desc.Gestures&input.ClickGesture != 0 && n.Desc.Label != "":
		return roleButton
	case len(n.Children) == 0 && (n.Desc.Label != "" || n.Desc.Description != ""):
		return roleLabel
	}
	return roleGroup
}

type a11yRole uint8

const (
	roleGroup a11yRole = iota
	roleLabel
	roleButton
	roleCheckBox
	roleEditor
	roleRadioButton
	roleSwitch
	roleSlider
	roleChart
)

// Name is what a screen reader reads first: the label; for a control
// without one, the text of the labels inside it, as a web browser names
// a button from its content; or for a node with only a description, the
// description.
func (n *a11yNode) Name() string { return n.name }

// Description is read after the name and the role.
func (n *a11yNode) Description() string { return n.description }

// interactive reports whether the role is a control a user operates.
func (r a11yRole) interactive() bool {
	switch r {
	case roleButton, roleCheckBox, roleRadioButton, roleSwitch, roleEditor, roleSlider:
		return true
	}
	return false
}

// nameNodes fills in the names and descriptions of a snapshot's nodes.
func (t *a11yTree) nameNodes() {
	var content func(id input.SemanticID, b *strings.Builder)
	content = func(id input.SemanticID, b *strings.Builder) {
		n := t.Nodes[id]
		if n == nil {
			return
		}
		if l := n.Desc.Label; l != "" {
			if b.Len() > 0 {
				b.WriteByte(' ')
			}
			b.WriteString(l)
			return
		}
		for _, c := range n.Children {
			content(c, b)
		}
	}
	for _, n := range t.Nodes {
		n.name, n.description = n.Desc.Label, n.Desc.Description
		if n.name != "" {
			continue
		}
		role := n.Role()
		switch {
		case role.interactive():
			var b strings.Builder
			for _, c := range n.Children {
				content(c, &b)
			}
			n.name = b.String()
			if n.name == "" {
				n.name, n.description = n.description, ""
			}
		case role != roleGroup:
			n.name, n.description = n.description, ""
		}
	}
	// A control without a name inside a group whose label names only it,
	// as a text field's label around Gio's editor, takes the label; the
	// group then has none, so it isn't read twice.
	for _, n := range t.Nodes {
		if n.name != "" || !n.Role().interactive() {
			continue
		}
		p := t.Nodes[n.Parent]
		if p == nil || p.ID == t.Root || p.Desc.Label == "" || len(p.Children) != 1 || p.Role() != roleGroup {
			continue
		}
		n.name, p.name = p.Desc.Label, ""
		if n.description == "" {
			n.description, p.description = p.description, ""
		}
	}
}

// Checkable reports whether the node has a checked state.
func (n *a11yNode) Checkable() bool {
	switch n.Role() {
	case roleCheckBox, roleRadioButton, roleSwitch:
		return true
	}
	return false
}

// updateA11y hands a snapshot to the platform's bridge, starting the
// bridge the first time. It runs on the window's goroutine after each
// frame.
func (w *Window) updateA11y() {
	if !w.a11y.started {
		w.a11y.started = true
		w.a11y.bridge = newA11yBridge(w)
	}
	b := w.a11y.bridge
	if b == nil || !b.active() {
		return
	}
	b.update(w.a11ySnapshot())
}

// a11ySnapshot builds a snapshot of the current tree.
func (w *Window) a11ySnapshot() *a11yTree {
	w.updateSemantics()
	cnf := w.effectiveConfig()
	t := &a11yTree{
		Root:    w.semantic.root,
		Focus:   w.queue.SemanticFocus(),
		Nodes:   make(map[input.SemanticID]*a11yNode, len(w.semantic.tree)),
		Title:   cnf.Title,
		Focused: cnf.Focused,
		Size:    cnf.Size,
	}
	if o, ok := w.driver.(interface{ screenOrigin() (image.Point, bool) }); ok {
		t.Origin, t.HasOrigin = o.screenOrigin()
	}
	var add func(n input.SemanticNode)
	window := image.Rectangle{Max: cnf.Size}
	add = func(n input.SemanticNode) {
		an := &a11yNode{ID: n.ID, Parent: n.ParentID, Desc: n.Desc}
		// Text measures itself against the constraints, which can be
		// huge; nothing shows outside the window.
		an.Desc.Bounds = an.Desc.Bounds.Intersect(window)
		for _, c := range n.Children {
			an.Children = append(an.Children, c.ID)
		}
		t.Nodes[n.ID] = an
		t.Order = append(t.Order, n.ID)
		for _, c := range n.Children {
			add(c)
		}
	}
	if len(w.semantic.tree) > 0 {
		add(w.semantic.tree[0])
	}
	for _, id := range w.queue.AppendSemanticFocusable(nil) {
		if n := t.Nodes[id]; n != nil {
			n.Focusable = true
		}
	}
	t.nameNodes()
	if n := t.Nodes[t.Focus]; n != nil && n.Desc.Class == semantic.Editor {
		st := w.queue.EditorState()
		n.Text = st.Snippet.Text
		n.Caret = st.Selection.End - st.Snippet.Start
		if n.Caret < 0 || n.Caret > len([]rune(n.Text)) {
			n.Caret = 0
		}
	}
	return t
}

// a11yRun runs f on the window's goroutine, without waiting: bridges call
// it from their own threads, which must not block the window.
func (w *Window) a11yRun(f func()) {
	w.invMu.Lock()
	d := w.driver
	w.invMu.Unlock()
	if d == nil {
		return
	}
	go d.Run(func() {
		if w.driver == nil {
			return
		}
		f()
		w.setNextFrame(time.Time{})
		w.updateAnimation()
	})
}

// a11yClick clicks a node for an assistive technology.
func (w *Window) a11yClick(id input.SemanticID) {
	w.a11yRun(func() { w.queue.ClickSemantic(id) })
}

// a11yFocus moves the keyboard focus to a node.
func (w *Window) a11yFocus(id input.SemanticID) {
	w.a11yRun(func() { w.queue.FocusSemantic(id) })
}

// a11yClose stops the bridge when the window is destroyed.
func (w *Window) a11yClose() {
	if w.a11y.bridge != nil {
		w.a11y.bridge.close()
		w.a11y.bridge = nil
	}
}

func sameIDs(a, b []input.SemanticID) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
