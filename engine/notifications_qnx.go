//go:build qnx

package main

/*
#cgo LDFLAGS: -lbps
#include <time.h>
#include <bps/bps.h>
#include <bps/notification.h>

// Delete only this application's generic BPS alerts from older builds.
static int clear_legacy_alerts(void) {
    if (bps_initialize() != BPS_SUCCESS)
        return BPS_FAILURE;
    notification_message_t *msg = NULL;
    int rc = notification_message_create(&msg);
    if (rc == BPS_SUCCESS) {
        rc = notification_delete(msg);
        notification_message_destroy(&msg);
    }
    bps_shutdown();
    return rc;
}
*/
import "C"

import "runtime"

func clearLegacyAlerts() bool {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	return C.clear_legacy_alerts() == C.BPS_SUCCESS
}
