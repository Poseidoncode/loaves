// SPDX-License-Identifier: Unlicense OR MIT

package app

import (
	"image"
	"sync"
	"sync/atomic"
	"unicode/utf16"
	"unsafe"

	syscall "golang.org/x/sys/windows"

	"github.com/Poseidoncode/loaves/app/internal/windows"
	"github.com/Poseidoncode/loaves/io/input"
)

// The UI Automation bridge serves a window's semantic tree to Narrator,
// NVDA and other Windows assistive technologies. It answers WM_GETOBJECT
// with a provider for the window, and the providers of the nodes answer
// from the latest snapshot.
//
// The COM objects are plain memory that Go never moves: each interface
// pointer points to a small block holding the address of a vtable and the
// object's key, which finds the Go side in a map. UI Automation calls the
// providers from its own threads.

const (
	_WM_GETOBJECT     = 0x003D
	_UiaRootObjectId  = -25
	_UiaAppendRuntime = 3

	_S_OK           = 0
	_E_NOINTERFACE  = 0x80004002
	_E_INVALIDARG   = 0x80070057
	_E_ELEMENTGONE  = 0x80040201 // UIA_E_ELEMENTNOTAVAILABLE
	_E_NOTSUPPORTED = 0x80040204 // UIA_E_NOTSUPPORTED

	_ProviderOptions_ServerSideProvider = 2

	// Property IDs.
	_UIA_ControlTypePropertyId             = 30003
	_UIA_LocalizedControlTypePropertyId    = 30004
	_UIA_NamePropertyId                    = 30005
	_UIA_HasKeyboardFocusPropertyId        = 30008
	_UIA_IsKeyboardFocusablePropertyId     = 30009
	_UIA_IsEnabledPropertyId               = 30010
	_UIA_AutomationIdPropertyId            = 30011
	_UIA_HelpTextPropertyId                = 30013
	_UIA_IsControlElementPropertyId        = 30016
	_UIA_IsContentElementPropertyId        = 30017
	_UIA_FrameworkIdPropertyId             = 30024
	_UIA_ValueValuePropertyId              = 30045
	_UIA_ToggleToggleStatePropertyId       = 30086
	_UIA_SelectionItemIsSelectedPropertyId = 30079

	// Control types.
	_UIA_ButtonControlTypeId      = 50000
	_UIA_CheckBoxControlTypeId    = 50002
	_UIA_EditControlTypeId        = 50004
	_UIA_ImageControlTypeId       = 50006
	_UIA_RadioButtonControlTypeId = 50013
	_UIA_SliderControlTypeId      = 50015
	_UIA_TextControlTypeId        = 50020
	_UIA_GroupControlTypeId       = 50026
	_UIA_WindowControlTypeId      = 50032
	_UIA_PaneControlTypeId        = 50033

	// Patterns.
	_UIA_InvokePatternId        = 10000
	_UIA_ValuePatternId         = 10002
	_UIA_SelectionItemPatternId = 10010
	_UIA_TogglePatternId        = 10015

	// Events.
	_UIA_AutomationFocusChangedEventId = 20005

	// NavigateDirection.
	_NavigateDirection_Parent          = 0
	_NavigateDirection_NextSibling     = 1
	_NavigateDirection_PreviousSibling = 2
	_NavigateDirection_FirstChild      = 3
	_NavigateDirection_LastChild       = 4

	_StructureChangeType_ChildrenInvalidated = 1

	_VT_EMPTY = 0
	_VT_I4    = 3
	_VT_BSTR  = 8
	_VT_BOOL  = 11
)

var (
	uiautomationcore                   = syscall.NewLazySystemDLL("uiautomationcore.dll")
	_UiaReturnRawElementProvider       = uiautomationcore.NewProc("UiaReturnRawElementProvider")
	_UiaHostProviderFromHwnd           = uiautomationcore.NewProc("UiaHostProviderFromHwnd")
	_UiaRaiseAutomationEvent           = uiautomationcore.NewProc("UiaRaiseAutomationEvent")
	_UiaRaiseAutomationPropertyChanged = uiautomationcore.NewProc("UiaRaiseAutomationPropertyChangedEvent")
	_UiaRaiseStructureChangedEvent     = uiautomationcore.NewProc("UiaRaiseStructureChangedEvent")
	_UiaClientsAreListening            = uiautomationcore.NewProc("UiaClientsAreListening")
	_UiaDisconnectProvider             = uiautomationcore.NewProc("UiaDisconnectProvider")

	oleaut32               = syscall.NewLazySystemDLL("oleaut32.dll")
	_SysAllocString        = oleaut32.NewProc("SysAllocString")
	_SafeArrayCreateVector = oleaut32.NewProc("SafeArrayCreateVector")
	_SafeArrayPutElement   = oleaut32.NewProc("SafeArrayPutElement")

	kernel32a11y = syscall.NewLazySystemDLL("kernel32.dll")
	_LocalAlloc  = kernel32a11y.NewProc("LocalAlloc")
	_LocalFree   = kernel32a11y.NewProc("LocalFree")
)

type guid struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

var (
	iidIUnknown      = guid{0x00000000, 0x0000, 0x0000, [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidSimple        = guid{0xd6dd68d1, 0x86fd, 0x4332, [8]byte{0x86, 0x66, 0x9a, 0xbe, 0xde, 0xa2, 0xd2, 0x4c}}
	iidFragment      = guid{0xf7063da8, 0x8359, 0x439c, [8]byte{0x92, 0x97, 0xbb, 0xc5, 0x29, 0x9a, 0x7d, 0x87}}
	iidFragmentRoot  = guid{0x620ce2a5, 0xab8f, 0x40a9, [8]byte{0x86, 0xcb, 0xde, 0x3c, 0x75, 0x59, 0x9b, 0x58}}
	iidInvoke        = guid{0x54fcb24b, 0xe18e, 0x47a2, [8]byte{0xb4, 0xd3, 0xec, 0xcb, 0xe7, 0x75, 0x99, 0xa2}}
	iidToggle        = guid{0x56d00bd0, 0xc4f4, 0x433c, [8]byte{0xa8, 0x36, 0x1a, 0x52, 0xa5, 0x7e, 0x08, 0x92}}
	iidSelectionItem = guid{0x2acad808, 0xb2d4, 0x452d, [8]byte{0xa4, 0x07, 0x91, 0xff, 0x1a, 0xd1, 0x67, 0xb2}}
	iidValue         = guid{0xc7935180, 0x6fb3, 0x4201, [8]byte{0xb1, 0x74, 0x7d, 0xf7, 0x3a, 0xdb, 0xf6, 0x4a}}
)

// The interfaces a provider object has, in the order of its blocks.
const (
	uiaSimple = iota
	uiaFragment
	uiaRoot
	uiaInvoke
	uiaToggle
	uiaSelectionItem
	uiaValue
	uiaIfaces
)

// uiaBlock is the memory an interface pointer points to.
type uiaBlock struct {
	vtbl  uintptr
	key   uintptr
	iface uintptr
}

// uiaObject is the Go side of a provider: the window (id zero) or one
// node.
type uiaObject struct {
	b      *uiaBridge
	key    uintptr
	id     input.SemanticID
	refs   int32
	blocks [uiaIfaces]uintptr // native memory, one uiaBlock each
}

var (
	uiaObjects sync.Map // key → *uiaObject
	uiaNextKey atomic.Uintptr
	uiaVtbls   [uiaIfaces][]uintptr
	uiaInit    sync.Once
)

type uiaBridge struct {
	w     *Window
	hwnd  syscall.Handle
	tree  atomic.Pointer[a11yTree]
	asked atomic.Bool // a client asked for the window's provider
	root  *uiaObject

	mu   sync.Mutex
	objs map[input.SemanticID]*uiaObject // live node objects
	prev *a11yTree
}

func newA11yBridge(w *Window) a11yBridge {
	d, ok := w.driver.(*window)
	if !ok || uiautomationcore.Load() != nil || oleaut32.Load() != nil {
		return nil
	}
	uiaInit.Do(initUIAVtbls)
	b := &uiaBridge{w: w, hwnd: d.hwnd, objs: map[input.SemanticID]*uiaObject{}}
	b.root = b.newObject(0)
	b.root.refs = 1 // the bridge's own
	d.uia.Store(b)
	return b
}

func (b *uiaBridge) active() bool { return b.asked.Load() }

func (b *uiaBridge) close() {
	if d, ok := b.w.driver.(*window); ok {
		d.uia.Store(nil)
	}
	if b.root != nil {
		_UiaDisconnectProvider.Call(b.root.blocks[uiaSimple])
	}
}

// getObject answers WM_GETOBJECT for UI Automation's root object.
func (b *uiaBridge) getObject(wParam, lParam uintptr) (uintptr, bool) {
	if int32(lParam) != _UiaRootObjectId {
		return 0, false
	}
	if !b.asked.Swap(true) {
		// The first request: start keeping snapshots.
		b.w.a11yRun(func() {})
	}
	r, _, _ := _UiaReturnRawElementProvider.Call(uintptr(b.hwnd), wParam, lParam, b.root.blocks[uiaSimple])
	return r, true
}

func (b *uiaBridge) update(t *a11yTree) {
	b.tree.Store(t)
	b.mu.Lock()
	prev := b.prev
	b.prev = t
	b.mu.Unlock()
	if l, _, _ := _UiaClientsAreListening.Call(); l == 0 {
		return
	}
	if prev == nil {
		return
	}
	if !sameIDs(prev.Order, t.Order) {
		rid := [2]int32{_UiaAppendRuntime, 0}
		_UiaRaiseStructureChangedEvent.Call(b.root.blocks[uiaSimple], _StructureChangeType_ChildrenInvalidated, uintptr(unsafe.Pointer(&rid[0])), 2)
	}
	for _, id := range t.Order {
		n, o := t.Nodes[id], prev.Nodes[id]
		if o == nil || id == t.Root {
			continue
		}
		if n.Desc.Selected != o.Desc.Selected {
			switch n.Role() {
			case roleCheckBox, roleSwitch:
				b.propertyChanged(id, _UIA_ToggleToggleStatePropertyId, variantI4(boolI4(o.Desc.Selected)), variantI4(boolI4(n.Desc.Selected)))
			case roleRadioButton:
				b.propertyChanged(id, _UIA_SelectionItemIsSelectedPropertyId, variantBool(o.Desc.Selected), variantBool(n.Desc.Selected))
			}
		}
		if n.Name() != o.Name() {
			b.propertyChanged(id, _UIA_NamePropertyId, variantString(o.Name()), variantString(n.Name()))
		}
		if n.Role() == roleSlider && n.Description() != o.Description() {
			b.propertyChanged(id, _UIA_ValueValuePropertyId, variantString(o.Description()), variantString(n.Description()))
		}
	}
	if t.Focus != prev.Focus && t.Focus != 0 && t.Focused {
		obj := b.object(t.Focus)
		_UiaRaiseAutomationEvent.Call(obj.blocks[uiaSimple], _UIA_AutomationFocusChangedEventId)
		obj.release()
	}
}

func boolI4(v bool) int32 {
	if v {
		return 1
	}
	return 0
}

func (b *uiaBridge) propertyChanged(id input.SemanticID, prop int32, old, new variant) {
	obj := b.object(id)
	_UiaRaiseAutomationPropertyChanged.Call(obj.blocks[uiaSimple], uintptr(prop), uintptr(unsafe.Pointer(&old)), uintptr(unsafe.Pointer(&new)))
	obj.release()
}

// object returns a new reference to the provider of a node.
func (b *uiaBridge) object(id input.SemanticID) *uiaObject {
	t := b.tree.Load()
	if id == 0 || (t != nil && id == t.Root) {
		b.root.addRef()
		return b.root
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if o := b.objs[id]; o != nil && atomic.AddInt32(&o.refs, 1) > 1 {
		return o
	}
	o := b.newObject(id)
	o.refs = 1
	b.objs[id] = o
	return o
}

func (b *uiaBridge) newObject(id input.SemanticID) *uiaObject {
	o := &uiaObject{b: b, id: id, key: uiaNextKey.Add(1)}
	for i := range o.blocks {
		mem, _, _ := _LocalAlloc.Call(0x40, unsafe.Sizeof(uiaBlock{})) // LPTR: zeroed
		blk := (*uiaBlock)(unsafe.Pointer(mem))
		blk.vtbl = uintptr(unsafe.Pointer(&uiaVtbls[i][0]))
		blk.key = o.key
		blk.iface = uintptr(i)
		o.blocks[i] = mem
	}
	uiaObjects.Store(o.key, o)
	return o
}

func (o *uiaObject) addRef() int32 { return atomic.AddInt32(&o.refs, 1) }

func (o *uiaObject) release() int32 {
	n := atomic.AddInt32(&o.refs, -1)
	if n > 0 || o.id == 0 {
		return n
	}
	b := o.b
	b.mu.Lock()
	if b.objs[o.id] == o {
		delete(b.objs, o.id)
	}
	b.mu.Unlock()
	uiaObjects.Delete(o.key)
	for _, m := range o.blocks {
		_LocalFree.Call(m)
	}
	return 0
}

// node returns the object's node in the latest snapshot.
func (o *uiaObject) node() (*a11yTree, *a11yNode) {
	t := o.b.tree.Load()
	if t == nil {
		return nil, nil
	}
	id := o.id
	if id == 0 {
		id = t.Root
	}
	return t, t.Nodes[id]
}

// objectOf finds the object an interface pointer belongs to.
func objectOf(this uintptr) *uiaObject {
	blk := (*uiaBlock)(unsafe.Pointer(this))
	if v, ok := uiaObjects.Load(blk.key); ok {
		return v.(*uiaObject)
	}
	return nil
}

// variant is a COM VARIANT.
type variant struct {
	vt  uint16
	_   [3]uint16
	val uintptr
	_   uintptr
}

func variantI4(v int32) variant { return variant{vt: _VT_I4, val: uintptr(uint32(v))} }
func variantBool(v bool) variant {
	b := uintptr(0)
	if v {
		b = 0xffff // VARIANT_TRUE
	}
	return variant{vt: _VT_BOOL, val: b}
}
func variantString(s string) variant { return variant{vt: _VT_BSTR, val: bstr(s)} }

func bstr(s string) uintptr {
	u := utf16.Encode([]rune(s + "\x00"))
	r, _, _ := _SysAllocString.Call(uintptr(unsafe.Pointer(&u[0])))
	return r
}

func putPtr(out, v uintptr) {
	if out != 0 {
		*(*uintptr)(unsafe.Pointer(out)) = v
	}
}

func putI32(out uintptr, v int32) {
	if out != 0 {
		*(*int32)(unsafe.Pointer(out)) = v
	}
}

func eqGUID(p uintptr, g *guid) bool {
	return *(*guid)(unsafe.Pointer(p)) == *g
}

// patterns reports which interfaces a node's provider has.
func (o *uiaObject) has(iface int) bool {
	switch iface {
	case uiaSimple, uiaFragment:
		return true
	case uiaRoot:
		return o.id == 0
	}
	_, n := o.node()
	if n == nil || o.id == 0 {
		return false
	}
	switch iface {
	case uiaInvoke:
		return n.Role() == roleButton
	case uiaToggle:
		return n.Role() == roleCheckBox || n.Role() == roleSwitch
	case uiaSelectionItem:
		return n.Role() == roleRadioButton
	case uiaValue:
		return n.Role() == roleEditor || n.Role() == roleSlider
	}
	return false
}

var iidOf = [uiaIfaces]*guid{&iidSimple, &iidFragment, &iidFragmentRoot, &iidInvoke, &iidToggle, &iidSelectionItem, &iidValue}

func uiaQueryInterface(this, riid, ppv uintptr) uintptr {
	o := objectOf(this)
	if o == nil {
		putPtr(ppv, 0)
		return _E_ELEMENTGONE
	}
	if eqGUID(riid, &iidIUnknown) {
		o.addRef()
		putPtr(ppv, o.blocks[uiaSimple])
		return _S_OK
	}
	for i, g := range iidOf {
		if eqGUID(riid, g) && o.has(i) {
			o.addRef()
			putPtr(ppv, o.blocks[i])
			return _S_OK
		}
	}
	putPtr(ppv, 0)
	return _E_NOINTERFACE
}

func uiaAddRef(this uintptr) uintptr {
	if o := objectOf(this); o != nil {
		return uintptr(o.addRef())
	}
	return 0
}

func uiaRelease(this uintptr) uintptr {
	if o := objectOf(this); o != nil {
		return uintptr(o.release())
	}
	return 0
}

func uiaProviderOptions(this, out uintptr) uintptr {
	putI32(out, _ProviderOptions_ServerSideProvider)
	return _S_OK
}

func uiaGetPatternProvider(this, pattern, out uintptr) uintptr {
	o := objectOf(this)
	putPtr(out, 0)
	if o == nil {
		return _E_ELEMENTGONE
	}
	iface := -1
	switch int32(pattern) {
	case _UIA_InvokePatternId:
		iface = uiaInvoke
	case _UIA_TogglePatternId:
		iface = uiaToggle
	case _UIA_SelectionItemPatternId:
		iface = uiaSelectionItem
	case _UIA_ValuePatternId:
		iface = uiaValue
	}
	if iface >= 0 && o.has(iface) {
		o.addRef()
		putPtr(out, o.blocks[iface])
	}
	return _S_OK
}

func uiaGetPropertyValue(this, prop, out uintptr) uintptr {
	v := (*variant)(unsafe.Pointer(out))
	*v = variant{vt: _VT_EMPTY}
	o := objectOf(this)
	if o == nil {
		return _E_ELEMENTGONE
	}
	t, n := o.node()
	if n == nil {
		return _S_OK
	}
	window := o.id == 0
	switch int32(prop) {
	case _UIA_ControlTypePropertyId:
		*v = variantI4(uiaControlType(t, n, window))
	case _UIA_NamePropertyId:
		name := n.Name()
		if window {
			name = t.Title
		}
		*v = variantString(name)
	case _UIA_HelpTextPropertyId:
		if d := n.Description(); d != "" && !window && n.Role() != roleSlider {
			*v = variantString(d)
		}
	case _UIA_HasKeyboardFocusPropertyId:
		*v = variantBool(!window && n.ID == t.Focus)
	case _UIA_IsKeyboardFocusablePropertyId:
		*v = variantBool(!window && n.Focusable)
	case _UIA_IsEnabledPropertyId:
		*v = variantBool(!n.Desc.Disabled)
	case _UIA_IsControlElementPropertyId, _UIA_IsContentElementPropertyId:
		*v = variantBool(window || n.Role() != roleGroup || n.Name() != "")
	case _UIA_FrameworkIdPropertyId:
		*v = variantString("Gio")
	case _UIA_AutomationIdPropertyId:
		if !window {
			*v = variantString(itoa(uint64(n.ID)))
		}
	}
	return _S_OK
}

func itoa(v uint64) string {
	var b [20]byte
	i := len(b)
	for {
		i--
		b[i] = byte('0' + v%10)
		v /= 10
		if v == 0 {
			return string(b[i:])
		}
	}
}

func uiaControlType(t *a11yTree, n *a11yNode, window bool) int32 {
	if window {
		return _UIA_WindowControlTypeId
	}
	switch n.Role() {
	case roleButton:
		return _UIA_ButtonControlTypeId
	case roleCheckBox, roleSwitch:
		return _UIA_CheckBoxControlTypeId
	case roleRadioButton:
		return _UIA_RadioButtonControlTypeId
	case roleEditor:
		return _UIA_EditControlTypeId
	case roleSlider:
		return _UIA_SliderControlTypeId
	case roleChart:
		return _UIA_ImageControlTypeId
	case roleLabel:
		return _UIA_TextControlTypeId
	}
	if n.Name() != "" {
		return _UIA_GroupControlTypeId
	}
	return _UIA_PaneControlTypeId
}

func uiaHostRawElementProvider(this, out uintptr) uintptr {
	putPtr(out, 0)
	o := objectOf(this)
	if o == nil {
		return _E_ELEMENTGONE
	}
	if o.id == 0 {
		_UiaHostProviderFromHwnd.Call(uintptr(o.b.hwnd), out)
	}
	return _S_OK
}

func uiaNavigate(this, dir, out uintptr) uintptr {
	putPtr(out, 0)
	o := objectOf(this)
	if o == nil {
		return _E_ELEMENTGONE
	}
	t, n := o.node()
	if n == nil {
		return _S_OK
	}
	var target input.SemanticID
	siblings := func() ([]input.SemanticID, int) {
		p := t.Nodes[n.Parent]
		if p == nil {
			return nil, -1
		}
		for i, c := range p.Children {
			if c == n.ID {
				return p.Children, i
			}
		}
		return nil, -1
	}
	switch int32(dir) {
	case _NavigateDirection_Parent:
		if o.id != 0 {
			target = n.Parent
			if target == t.Root {
				target = 0
				o.b.root.addRef()
				putPtr(out, o.b.root.blocks[uiaFragment])
				return _S_OK
			}
		}
	case _NavigateDirection_NextSibling:
		if s, i := siblings(); o.id != 0 && i >= 0 && i+1 < len(s) {
			target = s[i+1]
		}
	case _NavigateDirection_PreviousSibling:
		if s, i := siblings(); o.id != 0 && i > 0 {
			target = s[i-1]
		}
	case _NavigateDirection_FirstChild:
		if len(n.Children) > 0 {
			target = n.Children[0]
		}
	case _NavigateDirection_LastChild:
		if len(n.Children) > 0 {
			target = n.Children[len(n.Children)-1]
		}
	}
	if target != 0 {
		c := o.b.object(target)
		putPtr(out, c.blocks[uiaFragment])
	}
	return _S_OK
}

func uiaGetRuntimeID(this, out uintptr) uintptr {
	putPtr(out, 0)
	o := objectOf(this)
	if o == nil {
		return _E_ELEMENTGONE
	}
	if o.id == 0 {
		return _S_OK // the host window's ID stands
	}
	sa, _, _ := _SafeArrayCreateVector.Call(_VT_I4, 0, 2)
	for i, v := range []int32{_UiaAppendRuntime, int32(o.id)} {
		idx, val := int32(i), v
		_SafeArrayPutElement.Call(sa, uintptr(unsafe.Pointer(&idx)), uintptr(unsafe.Pointer(&val)))
	}
	putPtr(out, sa)
	return _S_OK
}

func uiaBoundingRectangle(this, out uintptr) uintptr {
	r := (*[4]float64)(unsafe.Pointer(out))
	*r = [4]float64{}
	o := objectOf(this)
	if o == nil {
		return _E_ELEMENTGONE
	}
	t, n := o.node()
	if n == nil || o.id == 0 {
		return _S_OK // the host window gives its own
	}
	b := n.Desc.Bounds
	if t.HasOrigin {
		b = b.Add(t.Origin)
	}
	*r = [4]float64{float64(b.Min.X), float64(b.Min.Y), float64(b.Dx()), float64(b.Dy())}
	return _S_OK
}

func uiaEmbeddedFragmentRoots(this, out uintptr) uintptr {
	putPtr(out, 0)
	return _S_OK
}

func uiaSetFocus(this uintptr) uintptr {
	o := objectOf(this)
	if o == nil {
		return _E_ELEMENTGONE
	}
	if _, n := o.node(); n != nil && n.Focusable {
		o.b.w.a11yFocus(n.ID)
	}
	return _S_OK
}

func uiaFragmentRoot(this, out uintptr) uintptr {
	o := objectOf(this)
	if o == nil {
		putPtr(out, 0)
		return _E_ELEMENTGONE
	}
	o.b.root.addRef()
	putPtr(out, o.b.root.blocks[uiaRoot])
	return _S_OK
}

// uiaElementFromPoint can't read its point: Go callbacks get no
// floating-point arguments. UI Automation then uses the window.
func uiaElementFromPoint(this, out uintptr) uintptr {
	putPtr(out, 0)
	return _S_OK
}

func uiaGetFocus(this, out uintptr) uintptr {
	putPtr(out, 0)
	o := objectOf(this)
	if o == nil {
		return _E_ELEMENTGONE
	}
	if t := o.b.tree.Load(); t != nil && t.Focus != 0 && t.Focus != t.Root {
		c := o.b.object(t.Focus)
		putPtr(out, c.blocks[uiaFragment])
	}
	return _S_OK
}

func uiaInvokeMethod(this uintptr) uintptr {
	o := objectOf(this)
	if o == nil {
		return _E_ELEMENTGONE
	}
	o.b.w.a11yClick(o.id)
	return _S_OK
}

func uiaToggleState(this, out uintptr) uintptr {
	o := objectOf(this)
	if o == nil {
		return _E_ELEMENTGONE
	}
	_, n := o.node()
	putI32(out, boolI4(n != nil && n.Desc.Selected)) // ToggleState_On is 1
	return _S_OK
}

func uiaIsSelected(this, out uintptr) uintptr {
	o := objectOf(this)
	if o == nil {
		return _E_ELEMENTGONE
	}
	_, n := o.node()
	putI32(out, boolI4(n != nil && n.Desc.Selected))
	return _S_OK
}

func uiaNotSupported(this uintptr) uintptr { return _E_NOTSUPPORTED }

func uiaSelectionContainer(this, out uintptr) uintptr {
	putPtr(out, 0)
	return _S_OK
}

func uiaSetValue(this, val uintptr) uintptr { return _E_NOTSUPPORTED }

func uiaGetValue(this, out uintptr) uintptr {
	o := objectOf(this)
	if o == nil {
		putPtr(out, 0)
		return _E_ELEMENTGONE
	}
	_, n := o.node()
	s := ""
	if n != nil {
		s = n.Text
		if n.Role() == roleSlider {
			s = n.Description()
		}
	}
	putPtr(out, bstr(s))
	return _S_OK
}

func uiaIsReadOnly(this, out uintptr) uintptr {
	o := objectOf(this)
	if o == nil {
		return _E_ELEMENTGONE
	}
	_, n := o.node()
	putI32(out, boolI4(n == nil || n.Role() != roleEditor))
	return _S_OK
}

func initUIAVtbls() {
	cb := syscall.NewCallback
	unknown := []uintptr{cb(uiaQueryInterface), cb(uiaAddRef), cb(uiaRelease)}
	with := func(m ...any) []uintptr {
		v := append([]uintptr(nil), unknown...)
		for _, f := range m {
			v = append(v, cb(f))
		}
		return v
	}
	uiaVtbls[uiaSimple] = with(uiaProviderOptions, uiaGetPatternProvider, uiaGetPropertyValue, uiaHostRawElementProvider)
	uiaVtbls[uiaFragment] = with(uiaNavigate, uiaGetRuntimeID, uiaBoundingRectangle, uiaEmbeddedFragmentRoots, uiaSetFocus, uiaFragmentRoot)
	uiaVtbls[uiaRoot] = with(uiaElementFromPointCallback, uiaGetFocus)
	uiaVtbls[uiaInvoke] = with(uiaInvokeMethod)
	uiaVtbls[uiaToggle] = with(uiaInvokeMethod, uiaToggleState) // Toggle clicks, as a user would
	uiaVtbls[uiaSelectionItem] = with(uiaInvokeMethod, uiaNotSupported, uiaNotSupported, uiaIsSelected, uiaSelectionContainer)
	uiaVtbls[uiaValue] = with(uiaSetValue, uiaGetValue, uiaIsReadOnly)
}

// screenOrigin returns the client area's position on the screen.
func (w *window) screenOrigin() (image.Point, bool) {
	var p windows.Point
	windows.ClientToScreen(w.hwnd, &p)
	return image.Pt(int(p.X), int(p.Y)), true
}
