// SPDX-License-Identifier: Unlicense OR MIT

//go:build darwin && !ios

package app

/*
#include <stdint.h>
#include <stdlib.h>
#include <CoreFoundation/CoreFoundation.h>

typedef struct {
	int id, role, on, selected, disabled, focused;
	double x, y, w, h;
	char *name, *help, *value;
} gio_access_item;

__attribute__ ((visibility ("hidden"))) int gio_watchAccess(void);
__attribute__ ((visibility ("hidden"))) void gio_setAccess(CFTypeRef view, gio_access_item *items, int n);
__attribute__ ((visibility ("hidden"))) void gio_clearAccess(CFTypeRef view);
__attribute__ ((visibility ("hidden"))) void gio_announceAccess(char *text);
*/
import "C"

import (
	"image"
	"slices"
	"unsafe"

	"gioui.org/f32"
	"gioui.org/io/pointer"
)

// accessOn: a screen reader is at work. Main thread, as all of this.
var accessOn, accessWatched bool

// accessed is what each view has told the system.
var accessed = map[C.CFTypeRef]*accessView{}

type accessView struct {
	items []AccessItem
	ids   []int
	next  int
}

func init() { accessFrame, force, announce = macAccessFrame, forceAccess, macAnnounce }

func macAnnounce(text string) {
	runOnMain(func() {
		if accessOn {
			s := C.CString(text)
			defer C.free(unsafe.Pointer(s))
			C.gio_announceAccess(s)
		}
	})
}

// accessVoice is VoiceOver's state, accessForced ForceAccess's.
var accessVoice, accessForced bool

// watchAccess starts to follow VoiceOver, as the first window opens.
func watchAccess() {
	if accessWatched || Access == nil {
		return
	}
	accessWatched = true
	accessVoice = C.gio_watchAccess() != 0
	setAccessOn()
}

//export gio_onAccessChanged
func gio_onAccessChanged(on C.int) {
	accessVoice = on != 0
	setAccessOn()
}

func forceAccess(on bool) {
	runOnMain(func() {
		accessForced = on
		setAccessOn()
	})
}

func setAccessOn() {
	on := accessVoice || accessForced
	if on == accessOn {
		return
	}
	accessOn = on
	if AccessChanged != nil {
		AccessChanged(on)
	}
	if !on {
		for view := range accessed {
			C.gio_clearAccess(view)
		}
		clear(accessed)
	}
}

// forgetAccess: view is gone.
func forgetAccess(view C.CFTypeRef) { delete(accessed, view) }

func macAccessFrame(w *Window, size image.Point) {
	if !accessOn || Access == nil {
		return
	}
	d, ok := w.driver.(*window)
	if !ok || d.view == 0 {
		return
	}
	v := accessed[d.view]
	if v == nil {
		v = &accessView{}
		accessed[d.view] = v
	}
	items := Access(&w.queue, size)
	if slices.Equal(items, v.items) {
		return
	}
	v.ids = accessIDs(v.items, v.ids, items, &v.next)
	v.items = items
	if len(items) == 0 {
		C.gio_setAccess(d.view, nil, 0)
		return
	}
	mem := C.calloc(C.size_t(len(items)), C.size_t(unsafe.Sizeof(C.gio_access_item{})))
	defer C.free(mem)
	out := unsafe.Slice((*C.gio_access_item)(mem), len(items))
	scale := float64(d.scale)
	flag := func(b bool) C.int {
		if b {
			return 1
		}
		return 0
	}
	for i, it := range items {
		at := it.Bounds
		out[i] = C.gio_access_item{
			id: C.int(v.ids[i]), role: C.int(it.Role),
			on: flag(it.On), selected: flag(it.Selected), disabled: flag(it.Disabled), focused: flag(it.Focused),
			x: C.double(float64(at.Min.X) / scale), y: C.double(float64(at.Min.Y) / scale),
			w: C.double(float64(at.Dx()) / scale), h: C.double(float64(at.Dy()) / scale),
			name: C.CString(it.Name), help: C.CString(it.Help), value: C.CString(it.Value),
		}
	}
	C.gio_setAccess(d.view, &out[0], C.int(len(items)))
	for i := range out {
		C.free(unsafe.Pointer(out[i].name))
		C.free(unsafe.Pointer(out[i].help))
		C.free(unsafe.Pointer(out[i].value))
	}
}

// gio_onAccessPress clicks the middle of an item, with the second button for its
// menu: what it does is what the pointer does.
//
//export gio_onAccessPress
func gio_onAccessPress(h C.uintptr_t, id, second C.int) C.int {
	w := windowFor(h)
	v := accessed[w.view]
	if v == nil {
		return 0
	}
	i := slices.Index(v.ids, int(id))
	if i < 0 || v.items[i].Disabled || v.items[i].Role == AccessText && second == 0 {
		return 0 // a text has nothing to press: a link in its middle is there by itself
	}
	if v.items[i].Role == AccessSlider && second == 0 {
		return 0 // its middle is a place as any other: it goes by steps
	}
	at := v.items[i].Bounds
	btn := pointer.ButtonPrimary
	if second != 0 {
		btn = pointer.ButtonSecondary
	}
	w.accessClick(f32.Pt(float32(at.Min.X+at.Max.X)/2, float32(at.Min.Y+at.Max.Y)/2), btn)
	return 1
}

// gio_onAccessStep has a slider go a step up or down.
//
//export gio_onAccessStep
func gio_onAccessStep(h C.uintptr_t, id, up C.int) C.int {
	w := windowFor(h)
	v := accessed[w.view]
	if v == nil {
		return 0
	}
	i := slices.Index(v.ids, int(id))
	if i < 0 || v.items[i].Disabled || v.items[i].Role != AccessSlider {
		return 0
	}
	if it := v.items[i]; it.Steps && AccessStep != nil {
		AccessStep(it, up != 0)
		return 1
	}
	at := accessStepAt(v.items[i], up != 0)
	w.accessClick(f32.Pt(float32(at.X), float32(at.Y)), pointer.ButtonPrimary)
	return 1
}

// accessClick is a click of the pointer at p.
func (w *window) accessClick(p f32.Point, btn pointer.Buttons) {
	e := pointer.Event{Source: pointer.Mouse, Position: p, Clicks: 1}
	for _, kind := range []pointer.Kind{pointer.Move, pointer.Press, pointer.Release} {
		e.Kind, e.Buttons = kind, 0
		if kind == pointer.Press {
			e.Buttons = btn
		}
		w.ProcessEvent(e)
	}
}
