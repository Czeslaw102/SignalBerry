//go:build qnx

package main

/*
#cgo LDFLAGS: -lbps
#include <bps/bps.h>
#include <bps/netstatus.h>

static int is_default_wifi(void) {
	netstatus_interface_details_t *details = NULL;
	int wifi = 0;

	if (bps_initialize() != BPS_SUCCESS)
		return 0;
	if (netstatus_get_interface_details(NULL, &details) == BPS_SUCCESS && details) {
		wifi = netstatus_interface_get_type(details) == NETSTATUS_INTERFACE_TYPE_WIFI;
		netstatus_free_interface_details(&details);
	}
	bps_shutdown();
	return wifi;
}
*/
import "C"

import "runtime"

func onWiFi() bool {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	return C.is_default_wifi() != 0
}
