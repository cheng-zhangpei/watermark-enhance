//go:build linux && cgo && desktop_x11

package desktop

/*
#cgo pkg-config: x11 xext xrender
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <X11/Xlib.h>
#include <X11/Xutil.h>
#include <X11/extensions/shape.h>
#include <X11/extensions/Xrender.h>

typedef struct {
    Display *display;
    Window root, window;
    Visual *visual;
    Atom compositor;
} Overlay;

static void overlay_close(Overlay *o) {
    if (o->display) XCloseDisplay(o->display);
    free(o);
}

static Overlay *overlay_open(const char **error) {
    Overlay *o = calloc(1, sizeof(Overlay));
    if (!o) { *error = "could not allocate X11 overlay"; return NULL; }
    o->display = XOpenDisplay(NULL);
    if (!o->display) { *error = "could not open the X11 desktop (check DISPLAY and XAUTHORITY)"; goto fail; }
    Display *d = o->display;
    int screen = DefaultScreen(d);
    o->root = RootWindow(d, screen);
    char selection[64];
    snprintf(selection, sizeof(selection), "_NET_WM_CM_S%d", screen);
    o->compositor = XInternAtom(d, selection, False);
    if (!XGetSelectionOwner(d, o->compositor)) { *error = "X11 desktop compositing is inactive"; goto fail; }
    int major, minor;
    if (!XShapeQueryVersion(d, &major, &minor) || major < 1 || (major == 1 && minor < 1)) {
        *error = "X11 ShapeInput support is required"; goto fail;
    }
    XVisualInfo filter = {.screen = screen, .depth = 32, .class = TrueColor};
    int count = 0;
    XVisualInfo *visuals = XGetVisualInfo(d, VisualScreenMask | VisualDepthMask | VisualClassMask, &filter, &count);
    for (int i = 0; i < count; i++) {
        XRenderPictFormat *f = XRenderFindVisualFormat(d, visuals[i].visual);
        if (f && f->type == PictTypeDirect && f->direct.alphaMask == 255 && f->direct.alpha == 24 &&
            visuals[i].red_mask == 0xff0000 && visuals[i].green_mask == 0xff00 && visuals[i].blue_mask == 0xff) {
            o->visual = visuals[i].visual;
            break;
        }
    }
    if (visuals) XFree(visuals);
    if (!o->visual) { *error = "no compatible 32-bit X11 ARGB visual"; goto fail; }

    XSetWindowAttributes attrs = {0};
    attrs.colormap = XCreateColormap(d, o->root, o->visual, AllocNone);
    attrs.override_redirect = True;
    o->window = XCreateWindow(d, o->root, 0, 0, 1, 1, 0, 32, InputOutput, o->visual,
        CWColormap | CWOverrideRedirect | CWBackPixel | CWBorderPixel, &attrs);
    XStoreName(d, o->window, "IDV desktop watermark");
    XShapeCombineRectangles(d, o->window, ShapeInput, 0, 0, NULL, 0, ShapeSet, Unsorted);
    int ordering;
    XRectangle *input = XShapeGetRectangles(d, o->window, ShapeInput, &count, &ordering);
    if (input) XFree(input);
    if (count != 0) { *error = "could not make the watermark window input-transparent"; goto fail; }

    Atom owner = XInternAtom(d, "_IDV_DESKTOP_WATERMARK", False);
    XGrabServer(d);
    Window existing = XGetSelectionOwner(d, owner);
    if (!existing) XSetSelectionOwner(d, owner, o->window, CurrentTime);
    XUngrabServer(d);
    XSelectInput(d, o->root, StructureNotifyMask | SubstructureNotifyMask);
    XSync(d, False);
    if (existing) { *error = "an IDV desktop watermark is already running on this display"; goto fail; }
    return o;

fail:
    overlay_close(o);
    return NULL;
}

static int overlay_size(Overlay *o, int *width, int *height) {
    XWindowAttributes attrs;
    if (!XGetWindowAttributes(o->display, o->root, &attrs)) return 0;
    *width = attrs.width;
    *height = attrs.height;
    return 1;
}

static int overlay_paint(Overlay *o, int width, int height, const char *pixels) {
    Display *d = o->display;
    XImage *image = XCreateImage(d, o->visual, 32, ZPixmap, 0, NULL, width, height, 32, width * 4);
    if (!image) return 0;
    size_t length = (size_t)width * height * 4;
    image->data = malloc(length);
    if (!image->data) { XDestroyImage(image); return 0; }
    image->byte_order = LSBFirst;
    memcpy(image->data, pixels, length);
    Pixmap pixmap = XCreatePixmap(d, o->window, width, height, 32);
    GC gc = XCreateGC(d, pixmap, 0, NULL);
    XPutImage(d, pixmap, gc, image, 0, 0, 0, 0, width, height);
    XSetWindowBackgroundPixmap(d, o->window, pixmap);
    XMoveResizeWindow(d, o->window, 0, 0, width, height);
    XClearWindow(d, o->window);
    XMapRaised(d, o->window);
    XFreeGC(d, gc);
    XFreePixmap(d, pixmap);
    XDestroyImage(image);
    XSync(d, False);
    return 1;
}

static int overlay_dispatch(Overlay *o) {
    Display *d = o->display;
    if (!XGetSelectionOwner(d, o->compositor)) return 0;
    int raise = 0;
    while (XPending(d)) {
        XEvent e;
        XNextEvent(d, &e);
        if ((e.type == MapNotify && e.xmap.window != o->window) ||
            (e.type == CirculateNotify && e.xcirculate.window != o->window) ||
            (e.type == ConfigureNotify && e.xconfigure.window != o->window)) raise = 1;
    }
    if (raise) {
        XRaiseWindow(d, o->window);
        XFlush(d);
    }
    return 1;
}
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"time"
	"unsafe"
)

// Run keeps one alpha-only watermark layer on the current X11 desktop session.
func Run(ctx context.Context, pixels func(context.Context, int, int) ([]byte, error), ready func()) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var message *C.char
	overlay := C.overlay_open(&message)
	if overlay == nil {
		return errors.New(C.GoString(message))
	}
	defer C.overlay_close(overlay)

	var width, height C.int
	refresh := func() error {
		var w, h C.int
		if C.overlay_size(overlay, &w, &h) == 0 {
			return fmt.Errorf("could not read X11 desktop dimensions")
		}
		if w == width && h == height {
			return nil
		}
		data, err := pixels(ctx, int(w), int(h))
		if err != nil {
			return err
		}
		if len(data) != int(w)*int(h)*4 || len(data) == 0 {
			return fmt.Errorf("desktop engine returned the wrong number of pixels")
		}
		if C.overlay_paint(overlay, w, h, (*C.char)(unsafe.Pointer(&data[0]))) == 0 {
			return fmt.Errorf("could not paint X11 watermark")
		}
		width, height = w, h
		return nil
	}
	if err := refresh(); err != nil {
		return err
	}
	ready()
	tick := time.NewTicker(175 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
			if C.overlay_dispatch(overlay) == 0 {
				return fmt.Errorf("X11 desktop compositing stopped")
			}
			if err := refresh(); err != nil {
				return err
			}
		}
	}
}
