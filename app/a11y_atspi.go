// SPDX-License-Identifier: Unlicense OR MIT

//go:build linux && !android

package app

import (
	"fmt"
	"image"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"github.com/godbus/dbus/v5"

	"github.com/Poseidoncode/loaves/internal/env"
	"github.com/Poseidoncode/loaves/io/input"
)

// The AT-SPI bridge serves a window's semantic tree on the accessibility
// bus, where Orca and other assistive technologies on Linux read it.
// See https://gitlab.gnome.org/GNOME/at-spi2-core for the protocol.
//
// It connects only when the desktop says accessibility is on
// (org.a11y.Status, as with Orca running), or when LOAVES_ACCESSIBILITY=1.

const (
	atspiPrefix   = "/org/a11y/atspi/accessible"
	atspiRootPath = atspiPrefix + "/root"
	atspiNullPath = "/org/a11y/atspi/null"
)

// AT-SPI roles (AtspiRole).
const (
	atspiRoleCheckBox    = 7
	atspiRoleFrame       = 23
	atspiRoleLabel       = 29
	atspiRolePanel       = 39
	atspiRolePushButton  = 43
	atspiRoleRadioButton = 44
	atspiRoleSlider      = 51
	atspiRoleToggleBtn   = 62
	atspiRoleApplication = 75
	atspiRoleEntry       = 79
	atspiRoleChart       = 80
)

// AT-SPI states (AtspiStateType), as bit numbers.
const (
	atspiStateActive    = 1
	atspiStateChecked   = 4
	atspiStateEditable  = 7
	atspiStateEnabled   = 8
	atspiStateFocusable = 11
	atspiStateFocused   = 12
	atspiStatePressed   = 20
	atspiStateSensitive = 24
	atspiStateShowing   = 25
	atspiStateSingle    = 26
	atspiStateVisible   = 30
	atspiStateCheckable = 41
)

// atspiRef is an object reference: a bus name and a path, (so).
type atspiRef struct {
	Name string
	Path dbus.ObjectPath
}

type atspiBridge struct {
	w       *Window
	enabled atomic.Bool
	tree    atomic.Pointer[a11yTree]
	// uname is the bridge's unique name on the bus, set once.
	uname atomic.Value

	mu     sync.Mutex
	conn   *dbus.Conn
	parent atspiRef // the registry's desktop, our root's parent
	appID  int32
	prev   *a11yTree
	closed bool
}

func newA11yBridge(w *Window) a11yBridge {
	b := &atspiBridge{w: w}
	go b.connect()
	return b
}

func (b *atspiBridge) active() bool { return b.enabled.Load() }

func (b *atspiBridge) close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	b.enabled.Store(false)
	if b.conn != nil {
		b.conn.Close()
		b.conn = nil
	}
}

// connect waits for accessibility to be on, then joins the bus.
func (b *atspiBridge) connect() {
	session, err := dbus.ConnectSessionBus()
	if err != nil {
		return
	}
	defer session.Close()
	bus := session.Object("org.a11y.Bus", "/org/a11y/bus")
	isOn := func() bool {
		if env.Get("ACCESSIBILITY") == "1" {
			return true
		}
		for _, p := range []string{"IsEnabled", "ScreenReaderEnabled"} {
			if v, err := bus.GetProperty("org.a11y.Status." + p); err == nil {
				if on, ok := v.Value().(bool); ok && on {
					return true
				}
			}
		}
		return false
	}
	if !isOn() {
		// Wait for a screen reader to start.
		ch := make(chan *dbus.Signal, 4)
		session.Signal(ch)
		if err := session.AddMatchSignal(dbus.WithMatchObjectPath("/org/a11y/bus"), dbus.WithMatchInterface("org.freedesktop.DBus.Properties")); err != nil {
			return
		}
		for range ch {
			if isOn() {
				break
			}
		}
	}
	var addr string
	if err := bus.Call("org.a11y.Bus.GetAddress", 0).Store(&addr); err != nil {
		return
	}
	conn, err := dbus.Connect(addr)
	if err != nil {
		return
	}
	if err := b.export(conn); err != nil {
		conn.Close()
		return
	}
	var parent atspiRef
	reg := conn.Object("org.a11y.atspi.Registry", atspiRootPath)
	if err := reg.Call("org.a11y.atspi.Socket.Embed", 0, atspiRef{conn.Names()[0], atspiRootPath}).Store(&parent); err != nil {
		conn.Close()
		return
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		conn.Close()
		return
	}
	b.conn, b.parent = conn, parent
	b.uname.Store(conn.Names()[0])
	b.mu.Unlock()
	b.enabled.Store(true)
	// Ask for a frame, which brings the first snapshot.
	b.w.a11yRun(func() {})
}

func (b *atspiBridge) export(conn *dbus.Conn) error {
	exports := []struct {
		v     any
		iface string
	}{
		{&atspiAccessible{b}, "org.a11y.atspi.Accessible"},
		{&atspiComponent{b}, "org.a11y.atspi.Component"},
		{&atspiAction{b}, "org.a11y.atspi.Action"},
		{&atspiText{b}, "org.a11y.atspi.Text"},
		{&atspiApplication{b}, "org.a11y.atspi.Application"},
		{&atspiProps{b}, "org.freedesktop.DBus.Properties"},
	}
	for _, e := range exports {
		if err := conn.ExportSubtree(e.v, atspiPrefix, e.iface); err != nil {
			return err
		}
	}
	// Clients ask the cache for every object at once; an empty answer
	// makes them ask each object instead.
	return conn.Export(atspiCache{}, "/org/a11y/atspi/cache", "org.a11y.atspi.Cache")
}

// atspiCacheItem is an entry of the cache: the object, its application
// and parent, its index and child count, interfaces, name, role,
// description and states.
type atspiCacheItem struct {
	Obj, App, Parent atspiRef
	Index, Children  int32
	Interfaces       []string
	Name             string
	Role             uint32
	Description      string
	States           []uint32
}

type atspiCache struct{}

func (atspiCache) GetItems() ([]atspiCacheItem, *dbus.Error) { return []atspiCacheItem{}, nil }

// update receives a snapshot and tells the bus what changed.
func (b *atspiBridge) update(t *a11yTree) {
	b.tree.Store(t)
	b.mu.Lock()
	defer b.mu.Unlock()
	prev := b.prev
	b.prev = t
	if b.conn == nil {
		return
	}
	if prev == nil || prev.Focused != t.Focused {
		ev := "Deactivate"
		if t.Focused {
			ev = "Activate"
		}
		b.emit(b.pathOf(t, t.Root), "org.a11y.atspi.Event.Window."+ev, "", 0, 0, dbus.MakeVariant(t.Title))
		b.emit(b.pathOf(t, t.Root), "org.a11y.atspi.Event.Object.StateChanged", "active", boolInt(t.Focused), 0, dbus.MakeVariant(int32(0)))
	}
	if prev == nil {
		return
	}
	// Children that came or went, and changes of state.
	for _, id := range t.Order {
		n := t.Nodes[id]
		old := prev.Nodes[id]
		if old == nil {
			continue
		}
		path := b.pathOf(t, id)
		if n.Desc.Selected != old.Desc.Selected && n.Checkable() {
			b.emit(path, "org.a11y.atspi.Event.Object.StateChanged", "checked", boolInt(n.Desc.Selected), 0, dbus.MakeVariant(int32(0)))
		}
		if n.Desc.Disabled != old.Desc.Disabled {
			for _, st := range []string{"enabled", "sensitive"} {
				b.emit(path, "org.a11y.atspi.Event.Object.StateChanged", st, boolInt(!n.Desc.Disabled), 0, dbus.MakeVariant(int32(0)))
			}
		}
		if id != t.Root && n.Name() != old.Name() {
			b.emit(path, "org.a11y.atspi.Event.Object.PropertyChange", "accessible-name", 0, 0, dbus.MakeVariant(n.Name()))
		}
		if id != t.Root && n.Description() != old.Description() {
			b.emit(path, "org.a11y.atspi.Event.Object.PropertyChange", "accessible-description", 0, 0, dbus.MakeVariant(n.Description()))
		}
		if sameIDs(old.Children, n.Children) {
			continue
		}
		for i, c := range n.Children {
			if prev.Nodes[c] == nil {
				b.emit(b.pathOf(t, id), "org.a11y.atspi.Event.Object.ChildrenChanged", "add", int32(i), 0, dbus.MakeVariant(b.ref(t, c)))
			}
		}
		for i, c := range old.Children {
			if t.Nodes[c] == nil {
				b.emit(b.pathOf(t, id), "org.a11y.atspi.Event.Object.ChildrenChanged", "remove", int32(i), 0, dbus.MakeVariant(b.ref(prev, c)))
			}
		}
	}
	if t.Focus != prev.Focus {
		if prev.Focus != 0 && t.Nodes[prev.Focus] != nil {
			b.emit(b.pathOf(t, prev.Focus), "org.a11y.atspi.Event.Object.StateChanged", "focused", 0, 0, dbus.MakeVariant(int32(0)))
		}
		if t.Focus != 0 {
			b.emit(b.pathOf(t, t.Focus), "org.a11y.atspi.Event.Object.StateChanged", "focused", 1, 0, dbus.MakeVariant(int32(0)))
		}
	} else if n, o := t.Nodes[t.Focus], prev.Nodes[prev.Focus]; n != nil && o != nil {
		if n.Text != o.Text {
			b.emit(b.pathOf(t, t.Focus), "org.a11y.atspi.Event.Object.TextChanged", "insert", 0, int32(utf8.RuneCountInString(n.Text)), dbus.MakeVariant(n.Text))
		}
		if n.Caret != o.Caret || n.Text != o.Text {
			b.emit(b.pathOf(t, t.Focus), "org.a11y.atspi.Event.Object.TextCaretMoved", "", int32(n.Caret), 0, dbus.MakeVariant(int32(0)))
		}
	}
}

func boolInt(v bool) int32 {
	if v {
		return 1
	}
	return 0
}

// emit sends an event in the form AT-SPI 2 uses: a detail, two numbers,
// a value and an empty map of properties.
func (b *atspiBridge) emit(path dbus.ObjectPath, name, detail string, d1, d2 int32, v dbus.Variant) {
	b.conn.Emit(path, name, detail, d1, d2, v, map[string]dbus.Variant{})
}

// pathOf returns the path of a node; the tree's root is the window's
// frame.
func (b *atspiBridge) pathOf(t *a11yTree, id input.SemanticID) dbus.ObjectPath {
	if id == t.Root {
		return atspiPrefix + "/frame"
	}
	return dbus.ObjectPath(atspiPrefix + "/" + strconv.FormatUint(uint64(id), 10))
}

func (b *atspiBridge) ref(t *a11yTree, id input.SemanticID) atspiRef {
	return atspiRef{b.name(), b.pathOf(t, id)}
}

// name returns the bridge's unique bus name. It takes no lock, as
// update calls it while holding b.mu.
func (b *atspiBridge) name() string {
	n, _ := b.uname.Load().(string)
	return n
}

// node is the object a call is for: the application root (nil, true),
// or a node of the latest snapshot.
type atspiObject struct {
	t    *a11yTree
	n    *a11yNode // nil for the application root
	root bool
}

var errAtspiUnknown = dbus.NewError("org.freedesktop.DBus.Error.UnknownObject", []any{"no such object"})

func (b *atspiBridge) object(msg dbus.Message) (atspiObject, *dbus.Error) {
	t := b.tree.Load()
	path := string(msg.Headers[dbus.FieldPath].Value().(dbus.ObjectPath))
	if path == atspiRootPath {
		return atspiObject{t: t, root: true}, nil
	}
	if t == nil {
		return atspiObject{}, errAtspiUnknown
	}
	rest := strings.TrimPrefix(path, atspiPrefix+"/")
	if rest == "frame" {
		return atspiObject{t: t, n: t.Nodes[t.Root]}, nil
	}
	id, err := strconv.ParseUint(rest, 10, 64)
	if err != nil {
		return atspiObject{}, errAtspiUnknown
	}
	n := t.Nodes[input.SemanticID(id)]
	if n == nil {
		return atspiObject{}, errAtspiUnknown
	}
	return atspiObject{t: t, n: n}, nil
}

func (b *atspiBridge) children(o atspiObject) []atspiRef {
	if o.root {
		if o.t == nil {
			return nil
		}
		return []atspiRef{b.ref(o.t, o.t.Root)}
	}
	var refs []atspiRef
	for _, c := range o.n.Children {
		refs = append(refs, b.ref(o.t, c))
	}
	return refs
}

func (b *atspiBridge) parentOf(o atspiObject) atspiRef {
	switch {
	case o.root:
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.parent
	case o.n.ID == o.t.Root:
		return atspiRef{b.name(), atspiRootPath}
	}
	return b.ref(o.t, o.n.Parent)
}

func (b *atspiBridge) role(o atspiObject) uint32 {
	switch {
	case o.root:
		return atspiRoleApplication
	case o.n.ID == o.t.Root:
		return atspiRoleFrame
	}
	switch o.n.Role() {
	case roleButton:
		return atspiRolePushButton
	case roleCheckBox:
		return atspiRoleCheckBox
	case roleEditor:
		return atspiRoleEntry
	case roleRadioButton:
		return atspiRoleRadioButton
	case roleSwitch:
		return atspiRoleToggleBtn
	case roleLabel:
		return atspiRoleLabel
	case roleSlider:
		return atspiRoleSlider
	case roleChart:
		return atspiRoleChart
	}
	return atspiRolePanel
}

var atspiRoleNames = map[uint32]string{
	atspiRoleApplication: "application", atspiRoleFrame: "frame", atspiRolePushButton: "push button",
	atspiRoleCheckBox: "check box", atspiRoleEntry: "entry", atspiRoleRadioButton: "radio button",
	atspiRoleToggleBtn: "toggle button", atspiRoleLabel: "label", atspiRolePanel: "panel",
	atspiRoleSlider: "slider", atspiRoleChart: "chart",
}

func (b *atspiBridge) nameOf(o atspiObject) string {
	switch {
	case o.root:
		if o.t != nil {
			return o.t.Title
		}
		return ""
	case o.n.ID == o.t.Root:
		return o.t.Title
	}
	return o.n.Name()
}

func (b *atspiBridge) states(o atspiObject) []uint32 {
	var s uint64
	set := func(bit uint) { s |= 1 << bit }
	set(atspiStateEnabled)
	set(atspiStateSensitive)
	set(atspiStateVisible)
	set(atspiStateShowing)
	if o.root {
		return []uint32{uint32(s), uint32(s >> 32)}
	}
	n := o.n
	if n.ID == o.t.Root && o.t.Focused {
		set(atspiStateActive)
	}
	if n.Desc.Disabled {
		s &^= 1<<atspiStateEnabled | 1<<atspiStateSensitive
	}
	if n.Focusable {
		set(atspiStateFocusable)
	}
	if n.ID == o.t.Focus {
		set(atspiStateFocused)
	}
	if n.Checkable() {
		set(atspiStateCheckable)
		if n.Desc.Selected {
			set(atspiStateChecked)
			if n.Role() == roleSwitch {
				set(atspiStatePressed)
			}
		}
	}
	if n.Role() == roleEditor {
		set(atspiStateEditable)
		set(atspiStateSingle)
	}
	return []uint32{uint32(s), uint32(s >> 32)}
}

func (b *atspiBridge) interfaces(o atspiObject) []string {
	ifs := []string{"org.a11y.atspi.Accessible"}
	if o.root {
		return append(ifs, "org.a11y.atspi.Application")
	}
	ifs = append(ifs, "org.a11y.atspi.Component")
	switch o.n.Role() {
	case roleButton, roleCheckBox, roleRadioButton, roleSwitch:
		ifs = append(ifs, "org.a11y.atspi.Action")
	case roleEditor:
		ifs = append(ifs, "org.a11y.atspi.Text")
	}
	return ifs
}

// extents returns the bounds of a node in the coordinates AT-SPI asks
// for: the screen (0), the window (1) or the parent (2).
func (b *atspiBridge) extents(o atspiObject, coord uint32) image.Rectangle {
	if o.root || o.n == nil {
		return image.Rectangle{}
	}
	r := o.n.Desc.Bounds
	if o.n.ID == o.t.Root {
		r = image.Rectangle{Max: o.t.Size}
	}
	switch coord {
	case 0:
		if o.t.HasOrigin {
			r = r.Add(o.t.Origin)
		}
	case 2:
		if p := o.t.Nodes[o.n.Parent]; p != nil && o.n.ID != o.t.Root {
			r = r.Sub(p.Desc.Bounds.Min)
		}
	}
	return r
}

type atspiAccessible struct{ b *atspiBridge }

func (a *atspiAccessible) GetChildAtIndex(msg dbus.Message, i int32) (atspiRef, *dbus.Error) {
	o, err := a.b.object(msg)
	if err != nil {
		return atspiRef{}, err
	}
	cs := a.b.children(o)
	if i < 0 || int(i) >= len(cs) {
		return atspiRef{a.b.name(), atspiNullPath}, nil
	}
	return cs[i], nil
}

func (a *atspiAccessible) GetChildren(msg dbus.Message) ([]atspiRef, *dbus.Error) {
	o, err := a.b.object(msg)
	if err != nil {
		return nil, err
	}
	return a.b.children(o), nil
}

func (a *atspiAccessible) GetIndexInParent(msg dbus.Message) (int32, *dbus.Error) {
	o, err := a.b.object(msg)
	if err != nil {
		return -1, err
	}
	if o.root || o.n.ID == o.t.Root {
		return 0, nil
	}
	if p := o.t.Nodes[o.n.Parent]; p != nil {
		for i, c := range p.Children {
			if c == o.n.ID {
				return int32(i), nil
			}
		}
	}
	return -1, nil
}

type atspiRelation struct {
	Type    uint32
	Targets []atspiRef
}

func (a *atspiAccessible) GetRelationSet(msg dbus.Message) ([]atspiRelation, *dbus.Error) {
	if _, err := a.b.object(msg); err != nil {
		return nil, err
	}
	return []atspiRelation{}, nil
}

func (a *atspiAccessible) GetRole(msg dbus.Message) (uint32, *dbus.Error) {
	o, err := a.b.object(msg)
	if err != nil {
		return 0, err
	}
	return a.b.role(o), nil
}

func (a *atspiAccessible) GetRoleName(msg dbus.Message) (string, *dbus.Error) {
	o, err := a.b.object(msg)
	if err != nil {
		return "", err
	}
	return atspiRoleNames[a.b.role(o)], nil
}

func (a *atspiAccessible) GetLocalizedRoleName(msg dbus.Message) (string, *dbus.Error) {
	return a.GetRoleName(msg)
}

func (a *atspiAccessible) GetState(msg dbus.Message) ([]uint32, *dbus.Error) {
	o, err := a.b.object(msg)
	if err != nil {
		return nil, err
	}
	return a.b.states(o), nil
}

func (a *atspiAccessible) GetAttributes(msg dbus.Message) (map[string]string, *dbus.Error) {
	if _, err := a.b.object(msg); err != nil {
		return nil, err
	}
	return map[string]string{"toolkit": "Gio"}, nil
}

func (a *atspiAccessible) GetApplication(msg dbus.Message) (atspiRef, *dbus.Error) {
	return atspiRef{a.b.name(), atspiRootPath}, nil
}

func (a *atspiAccessible) GetInterfaces(msg dbus.Message) ([]string, *dbus.Error) {
	o, err := a.b.object(msg)
	if err != nil {
		return nil, err
	}
	return a.b.interfaces(o), nil
}

type atspiExtents struct{ X, Y, W, H int32 }

type atspiComponent struct{ b *atspiBridge }

func (c *atspiComponent) Contains(msg dbus.Message, x, y int32, coord uint32) (bool, *dbus.Error) {
	o, err := c.b.object(msg)
	if err != nil {
		return false, err
	}
	return image.Pt(int(x), int(y)).In(c.b.extents(o, coord)), nil
}

func (c *atspiComponent) GetAccessibleAtPoint(msg dbus.Message, x, y int32, coord uint32) (atspiRef, *dbus.Error) {
	o, err := c.b.object(msg)
	if err != nil {
		return atspiRef{}, err
	}
	p := image.Pt(int(x), int(y))
	// The deepest node under the point, among this node's descendants.
	var best input.SemanticID
	var walk func(id input.SemanticID)
	walk = func(id input.SemanticID) {
		n := o.t.Nodes[id]
		if n == nil || !p.In(c.b.extents(atspiObject{t: o.t, n: n}, coord)) {
			return
		}
		if id != o.n.ID {
			best = id
		}
		for _, ch := range n.Children {
			walk(ch)
		}
	}
	if !o.root {
		walk(o.n.ID)
	}
	if best == 0 {
		return atspiRef{c.b.name(), atspiNullPath}, nil
	}
	return c.b.ref(o.t, best), nil
}

func (c *atspiComponent) GetExtents(msg dbus.Message, coord uint32) (atspiExtents, *dbus.Error) {
	o, err := c.b.object(msg)
	if err != nil {
		return atspiExtents{}, err
	}
	r := c.b.extents(o, coord)
	return atspiExtents{int32(r.Min.X), int32(r.Min.Y), int32(r.Dx()), int32(r.Dy())}, nil
}

func (c *atspiComponent) GetPosition(msg dbus.Message, coord uint32) (int32, int32, *dbus.Error) {
	e, err := c.GetExtents(msg, coord)
	return e.X, e.Y, err
}

func (c *atspiComponent) GetSize(msg dbus.Message) (int32, int32, *dbus.Error) {
	e, err := c.GetExtents(msg, 1)
	return e.W, e.H, err
}

func (c *atspiComponent) GetLayer(msg dbus.Message) (uint32, *dbus.Error) {
	o, err := c.b.object(msg)
	if err != nil {
		return 0, err
	}
	if !o.root && o.n.ID == o.t.Root {
		return 7, nil // ATSPI_LAYER_WINDOW
	}
	return 3, nil // ATSPI_LAYER_WIDGET
}

func (c *atspiComponent) GetMDIZOrder(msg dbus.Message) (int16, *dbus.Error) { return -1, nil }

func (c *atspiComponent) GetAlpha(msg dbus.Message) (float64, *dbus.Error) { return 1, nil }

func (c *atspiComponent) GrabFocus(msg dbus.Message) (bool, *dbus.Error) {
	o, err := c.b.object(msg)
	if err != nil {
		return false, err
	}
	if o.root || !o.n.Focusable {
		return false, nil
	}
	c.b.w.a11yFocus(o.n.ID)
	return true, nil
}

func (c *atspiComponent) ScrollTo(msg dbus.Message, how uint32) (bool, *dbus.Error) {
	return false, nil
}

func (c *atspiComponent) ScrollToPoint(msg dbus.Message, coord uint32, x, y int32) (bool, *dbus.Error) {
	return false, nil
}

func (c *atspiComponent) SetExtents(msg dbus.Message, x, y, w, h int32, coord uint32) (bool, *dbus.Error) {
	return false, nil
}

func (c *atspiComponent) SetPosition(msg dbus.Message, x, y int32, coord uint32) (bool, *dbus.Error) {
	return false, nil
}

func (c *atspiComponent) SetSize(msg dbus.Message, w, h int32) (bool, *dbus.Error) { return false, nil }

type atspiActionInfo struct{ Name, Description, KeyBinding string }

type atspiAction struct{ b *atspiBridge }

// actions are a node's actions: "click" for anything that can be
// clicked.
func (a *atspiAction) actions(o atspiObject) []atspiActionInfo {
	if o.root || o.n == nil {
		return nil
	}
	switch o.n.Role() {
	case roleButton, roleCheckBox, roleRadioButton, roleSwitch:
		return []atspiActionInfo{{"click", "", ""}}
	}
	return nil
}

func (a *atspiAction) GetActions(msg dbus.Message) ([]atspiActionInfo, *dbus.Error) {
	o, err := a.b.object(msg)
	if err != nil {
		return nil, err
	}
	return a.actions(o), nil
}

func (a *atspiAction) action(msg dbus.Message, i int32) (atspiActionInfo, *dbus.Error) {
	o, err := a.b.object(msg)
	if err != nil {
		return atspiActionInfo{}, err
	}
	acts := a.actions(o)
	if i < 0 || int(i) >= len(acts) {
		return atspiActionInfo{}, nil
	}
	return acts[i], nil
}

func (a *atspiAction) GetName(msg dbus.Message, i int32) (string, *dbus.Error) {
	act, err := a.action(msg, i)
	return act.Name, err
}

func (a *atspiAction) GetLocalizedName(msg dbus.Message, i int32) (string, *dbus.Error) {
	return a.GetName(msg, i)
}

func (a *atspiAction) GetDescription(msg dbus.Message, i int32) (string, *dbus.Error) {
	act, err := a.action(msg, i)
	return act.Description, err
}

func (a *atspiAction) GetKeyBinding(msg dbus.Message, i int32) (string, *dbus.Error) {
	act, err := a.action(msg, i)
	return act.KeyBinding, err
}

func (a *atspiAction) DoAction(msg dbus.Message, i int32) (bool, *dbus.Error) {
	o, err := a.b.object(msg)
	if err != nil {
		return false, err
	}
	if i != 0 || len(a.actions(o)) == 0 {
		return false, nil
	}
	a.b.w.a11yClick(o.n.ID)
	return true, nil
}

// atspiText serves the text of an editor. Gio shares the text around the
// caret of the focused editor only; other editors have none.
type atspiText struct{ b *atspiBridge }

func (x *atspiText) text(msg dbus.Message) ([]rune, int, *dbus.Error) {
	o, err := x.b.object(msg)
	if err != nil {
		return nil, 0, err
	}
	if o.root || o.n == nil {
		return nil, 0, nil
	}
	return []rune(o.n.Text), o.n.Caret, nil
}

func clampRange(start, end int32, n int) (int, int) {
	s, e := int(start), int(end)
	if e < 0 || e > n {
		e = n
	}
	if s < 0 {
		s = 0
	}
	if s > e {
		s = e
	}
	return s, e
}

func (x *atspiText) GetText(msg dbus.Message, start, end int32) (string, *dbus.Error) {
	r, _, err := x.text(msg)
	s, e := clampRange(start, end, len(r))
	return string(r[s:e]), err
}

func (x *atspiText) GetCharacterAtOffset(msg dbus.Message, off int32) (int32, *dbus.Error) {
	r, _, err := x.text(msg)
	if err != nil || off < 0 || int(off) >= len(r) {
		return 0, err
	}
	return r[off], nil
}

// textAt returns the whole text for any boundary but a character: the
// snippet is short, and a line of a single-line field is all of it.
func (x *atspiText) textAt(msg dbus.Message, off int32, kind uint32) (string, int32, int32, *dbus.Error) {
	r, _, err := x.text(msg)
	if err != nil {
		return "", 0, 0, err
	}
	if kind == 0 { // a character
		if off < 0 || int(off) >= len(r) {
			return "", off, off, nil
		}
		return string(r[off]), off, off + 1, nil
	}
	return string(r), 0, int32(len(r)), nil
}

func (x *atspiText) GetTextAtOffset(msg dbus.Message, off int32, kind uint32) (string, int32, int32, *dbus.Error) {
	return x.textAt(msg, off, kind)
}

func (x *atspiText) GetStringAtOffset(msg dbus.Message, off int32, granularity uint32) (string, int32, int32, *dbus.Error) {
	return x.textAt(msg, off, granularity)
}

func (x *atspiText) GetTextBeforeOffset(msg dbus.Message, off int32, kind uint32) (string, int32, int32, *dbus.Error) {
	return "", 0, 0, nil
}

func (x *atspiText) GetTextAfterOffset(msg dbus.Message, off int32, kind uint32) (string, int32, int32, *dbus.Error) {
	return "", 0, 0, nil
}

func (x *atspiText) GetNSelections(msg dbus.Message) (int32, *dbus.Error) { return 0, nil }

func (x *atspiText) GetSelection(msg dbus.Message, i int32) (int32, int32, *dbus.Error) {
	return 0, 0, nil
}

func (x *atspiText) SetCaretOffset(msg dbus.Message, off int32) (bool, *dbus.Error) {
	return false, nil
}

func (x *atspiText) GetDefaultAttributes(msg dbus.Message) (map[string]string, *dbus.Error) {
	return map[string]string{}, nil
}

func (x *atspiText) GetDefaultAttributeSet(msg dbus.Message) (map[string]string, *dbus.Error) {
	return map[string]string{}, nil
}

func (x *atspiText) GetAttributes(msg dbus.Message, off int32) (map[string]string, int32, int32, *dbus.Error) {
	r, _, err := x.text(msg)
	return map[string]string{}, 0, int32(len(r)), err
}

func (x *atspiText) GetAttributeRun(msg dbus.Message, off int32, includeDefaults bool) (map[string]string, int32, int32, *dbus.Error) {
	return x.GetAttributes(msg, off)
}

func (x *atspiText) GetCharacterExtents(msg dbus.Message, off int32, coord uint32) (int32, int32, int32, int32, *dbus.Error) {
	return 0, 0, 0, 0, nil
}

func (x *atspiText) GetRangeExtents(msg dbus.Message, start, end int32, coord uint32) (int32, int32, int32, int32, *dbus.Error) {
	return 0, 0, 0, 0, nil
}

func (x *atspiText) GetOffsetAtPoint(msg dbus.Message, px, py int32, coord uint32) (int32, *dbus.Error) {
	return -1, nil
}

type atspiApplication struct{ b *atspiBridge }

func (a *atspiApplication) GetLocale(msg dbus.Message, lctype uint32) (string, *dbus.Error) {
	for _, v := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if l := os.Getenv(v); l != "" {
			return l, nil
		}
	}
	return "C", nil
}

func (a *atspiApplication) RegisterEventListener(msg dbus.Message, event string) *dbus.Error {
	return nil
}

func (a *atspiApplication) DeregisterEventListener(msg dbus.Message, event string) *dbus.Error {
	return nil
}

// atspiProps serves the properties of every interface.
type atspiProps struct{ b *atspiBridge }

func (p *atspiProps) GetAll(msg dbus.Message, iface string) (map[string]dbus.Variant, *dbus.Error) {
	o, err := p.b.object(msg)
	if err != nil {
		return nil, err
	}
	props := map[string]dbus.Variant{}
	switch iface {
	case "org.a11y.atspi.Accessible":
		desc := ""
		if !o.root && o.n.ID != o.t.Root {
			desc = o.n.Description()
		}
		props["Name"] = dbus.MakeVariant(p.b.nameOf(o))
		props["Description"] = dbus.MakeVariant(desc)
		props["Parent"] = dbus.MakeVariant(p.b.parentOf(o))
		props["ChildCount"] = dbus.MakeVariant(int32(len(p.b.children(o))))
		props["Locale"] = dbus.MakeVariant("")
		props["AccessibleId"] = dbus.MakeVariant("")
		props["HelpText"] = dbus.MakeVariant("")
	case "org.a11y.atspi.Application":
		p.b.mu.Lock()
		id := p.b.appID
		p.b.mu.Unlock()
		props["ToolkitName"] = dbus.MakeVariant("Gio")
		props["Version"] = dbus.MakeVariant("0.10")
		props["AtspiVersion"] = dbus.MakeVariant("2.1")
		props["Id"] = dbus.MakeVariant(id)
	case "org.a11y.atspi.Action":
		props["NActions"] = dbus.MakeVariant(int32(len((&atspiAction{p.b}).actions(o))))
	case "org.a11y.atspi.Text":
		n := 0
		caret := 0
		if !o.root && o.n != nil {
			n = utf8.RuneCountInString(o.n.Text)
			caret = o.n.Caret
		}
		props["CharacterCount"] = dbus.MakeVariant(int32(n))
		props["CaretOffset"] = dbus.MakeVariant(int32(caret))
	case "org.a11y.atspi.Component", "org.a11y.atspi.Cache":
	default:
		return nil, dbus.NewError("org.freedesktop.DBus.Error.UnknownInterface", []any{iface})
	}
	return props, nil
}

func (p *atspiProps) Get(msg dbus.Message, iface, prop string) (dbus.Variant, *dbus.Error) {
	all, err := p.GetAll(msg, iface)
	if err != nil {
		return dbus.Variant{}, err
	}
	v, ok := all[prop]
	if !ok {
		return dbus.Variant{}, dbus.NewError("org.freedesktop.DBus.Error.UnknownProperty", []any{fmt.Sprintf("%s.%s", iface, prop)})
	}
	return v, nil
}

func (p *atspiProps) Set(msg dbus.Message, iface, prop string, v dbus.Variant) *dbus.Error {
	if iface == "org.a11y.atspi.Application" && prop == "Id" {
		if id, ok := v.Value().(int32); ok {
			p.b.mu.Lock()
			p.b.appID = id
			p.b.mu.Unlock()
			return nil
		}
	}
	return dbus.NewError("org.freedesktop.DBus.Error.PropertyReadOnly", []any{prop})
}
