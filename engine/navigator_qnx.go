//go:build qnx

package main

/*
#cgo LDFLAGS: -lbps
#include <bps/bps.h>
#include <bps/navigator.h>
#include <bps/navigator_invoke.h>

static int next_event(const char **action, const char **mime, const char **uri, const void **data, int *size) {
	bps_event_t *ev = NULL;
	if (bps_get_event(&ev, -1) != BPS_SUCCESS) return -1;
	if (!ev || bps_event_get_domain(ev) != navigator_get_domain())
		return 0;
	if (bps_event_get_code(ev) == NAVIGATOR_EXIT)
		return 1;
	if (bps_event_get_code(ev) != NAVIGATOR_INVOKE_TARGET)
		return 0;
	const navigator_invoke_invocation_t *inv = navigator_invoke_event_get_invocation(ev);
	if (!inv)
		return 0;
	*action = navigator_invoke_invocation_get_action(inv);
	*mime = navigator_invoke_invocation_get_type(inv);
	*uri = navigator_invoke_invocation_get_uri(inv);
	*data = navigator_invoke_invocation_get_data(inv);
	*size = navigator_invoke_invocation_get_data_length(inv);
	return *action ? 2 : 0;
}
*/
import "C"
import (
	"context"
	"runtime"
	"unsafe"
)

func startNavigator(ctx context.Context, stop func(), invocations chan<- hubInvocation) {
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if C.bps_initialize() != C.BPS_SUCCESS {
			return
		}
		defer C.bps_shutdown()
		if C.navigator_request_events(0) != C.BPS_SUCCESS {
			return
		}
		for {
			var action, mime, uri *C.char
			var data unsafe.Pointer
			var size C.int
			switch C.next_event(&action, &mime, &uri, &data, &size) {
			case 1:
				stop()
				return
			case -1:
				return
			case 2:
				tag := C.GoString(action)
				if size > 64<<10 {
					continue
				}
				switch tag {
				case hubMarkRead, hubMarkUnread, hubSystemRead, hubSystemUnread, hubMarkPriorRead, hubDelete:
				default:
					continue
				}
				// BPS reports -1 for a URI-only invocation. Its URI can still name the Hub item.
				inv := hubInvocation{action: tag, mime: C.GoString(mime), uri: C.GoString(uri)}
				if data != nil && size > 0 {
					inv.data = string(C.GoBytes(data, size))
				}
				select {
				case invocations <- inv:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
}
