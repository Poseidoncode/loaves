// SPDX-License-Identifier: Unlicense OR MIT

//go:build darwin && !ios && gioa11ymac

#import <AppKit/AppKit.h>
#import <objc/runtime.h>

#include "_cgo_export.h"

// gio_a11yNode and its flags come from the Go file's preamble, through
// _cgo_export.h.

// GioA11yElement is one node of a Gio window's semantic tree.
@interface GioA11yElement : NSAccessibilityElement
@property uintptr_t handle;
@property uint64_t nodeID;
@property int gioRole;
@property BOOL gioFocusable;
@end

@implementation GioA11yElement
- (BOOL)accessibilityPerformPress {
	gio_a11yPress(self.handle, self.nodeID);
	return YES;
}
// VoiceOver's cursor moves without taking the keyboard focus; the
// keyboard focus moves with Tab, as for everyone else.
@end

static const void *gioA11yKey = &gioA11yKey;

// elementsOf returns the view's elements by node ID.
static NSMutableDictionary<NSNumber *, GioA11yElement *> *elementsOf(NSView *view) {
	NSMutableDictionary *m = objc_getAssociatedObject(view, gioA11yKey);
	if (m == nil) {
		m = [NSMutableDictionary dictionary];
		objc_setAssociatedObject(view, gioA11yKey, m, OBJC_ASSOCIATION_RETAIN_NONATOMIC);
	}
	return m;
}

static NSAccessibilityRole roleFor(int role) {
	switch (role) {
	case 1: return NSAccessibilityStaticTextRole;
	case 2: return NSAccessibilityButtonRole;
	case 3: return NSAccessibilityCheckBoxRole;
	case 4: return NSAccessibilityTextFieldRole;
	case 5: return NSAccessibilityRadioButtonRole;
	case 6: return NSAccessibilityCheckBoxRole;
	case 7: return NSAccessibilitySliderRole;
	case 8: return NSAccessibilityImageRole;
	}
	return NSAccessibilityGroupRole;
}

static NSString *str(const char *s) {
	return [NSString stringWithUTF8String:s];
}

void gio_a11yClear(CFTypeRef viewRef) {
	NSView *view = (__bridge NSView *)viewRef;
	[view setAccessibilityChildren:nil];
	objc_setAssociatedObject(view, gioA11yKey, nil, OBJC_ASSOCIATION_RETAIN_NONATOMIC);
}

int gio_a11yVoiceOverOn(void) {
	return [[NSWorkspace sharedWorkspace] isVoiceOverEnabled] ? 1 : 0;
}

void gio_a11yUpdate(CFTypeRef viewRef, uintptr_t handle, gio_a11yNode *nodes, int n, uint64_t root, uint64_t focus, int focusChanged) {
	NSView *view = (__bridge NSView *)viewRef;
	if (view.window == nil) {
		return;
	}
	NSMutableDictionary<NSNumber *, GioA11yElement *> *old = elementsOf(view);
	NSMutableDictionary<NSNumber *, GioA11yElement *> *now = [NSMutableDictionary dictionaryWithCapacity:n];
	NSMutableDictionary<NSNumber *, NSMutableArray *> *children = [NSMutableDictionary dictionary];
	BOOL layoutChanged = NO;
	CGFloat height = view.bounds.size.height;
	for (int i = 0; i < n; i++) {
		gio_a11yNode *nd = &nodes[i];
		if (nd->id == root) {
			continue; // the view itself stands for the root
		}
		NSNumber *key = @(nd->id);
		GioA11yElement *e = old[key];
		if (e == nil) {
			e = [[GioA11yElement alloc] init];
			e.handle = handle;
			e.nodeID = nd->id;
			layoutChanged = YES;
		}
		now[key] = e;
		e.gioRole = nd->role;
		e.gioFocusable = (nd->flags & GIO_A11Y_FOCUSABLE) != 0;
		NSString *label = str(nd->label);
		NSString *value = str(nd->value);
		BOOL valueChanged = e.accessibilityValue != nil && ![e.accessibilityValue isEqual:value];
		[e setAccessibilityRole:roleFor(nd->role)];
		if (nd->role == 6) {
			[e setAccessibilitySubrole:NSAccessibilitySwitchSubrole];
		}
		[e setAccessibilityLabel:label];
		switch (nd->role) {
		case 3: case 5: case 6:
			[e setAccessibilityValue:@((nd->flags & GIO_A11Y_SELECTED) != 0 ? 1 : 0)];
			break;
		case 4: case 7:
			[e setAccessibilityValue:value];
			break;
		default:
			[e setAccessibilityHelp:value];
		}
		[e setAccessibilityEnabled:(nd->flags & GIO_A11Y_DISABLED) == 0];
		// Gio measures from the top left in pixels; the view from the
		// bottom left in points.
		NSRect r = NSMakeRect(nd->x, height - nd->y - nd->h, nd->w, nd->h);
		NSRect inWindow = [view convertRect:r toView:nil];
		[e setAccessibilityFrame:[view.window convertRectToScreen:inWindow]];
		NSNumber *parent = @(nd->parent == root ? 0 : nd->parent);
		NSMutableArray *list = children[parent];
		if (list == nil) {
			list = [NSMutableArray array];
			children[parent] = list;
		}
		[list addObject:e];
		if (valueChanged) {
			NSAccessibilityPostNotification(e, NSAccessibilityValueChangedNotification);
		}
	}
	for (NSNumber *key in now) {
		GioA11yElement *e = now[key];
		NSNumber *parentKey = nil;
		for (int i = 0; i < n; i++) {
			if (nodes[i].id == e.nodeID) {
				parentKey = @(nodes[i].parent);
				break;
			}
		}
		id parent = (parentKey == nil || parentKey.unsignedLongLongValue == root) ? view : now[parentKey];
		[e setAccessibilityParent:parent != nil ? parent : view];
		[e setAccessibilityChildren:children[key]];
		[e setAccessibilityFocused:NO];
	}
	if (old.count != now.count) {
		layoutChanged = YES;
	}
	[old setDictionary:now];
	[view setAccessibilityChildren:children[@0]];
	GioA11yElement *f = now[@(focus)];
	if (f != nil) {
		[f setAccessibilityFocused:YES];
	}
	if (layoutChanged) {
		NSAccessibilityPostNotification(view, NSAccessibilityLayoutChangedNotification);
	}
	if (focusChanged && f != nil) {
		NSAccessibilityPostNotification(f, NSAccessibilityFocusedUIElementChangedNotification);
	}
}
