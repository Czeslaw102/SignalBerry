#include <dlfcn.h>
#include <stddef.h>
#include <stdint.h>

/* ARM EHABI exposes VRS_Get. Read PC (core register 15) as a uint32_t. */
struct _Unwind_Context;
extern int _Unwind_VRS_Get(struct _Unwind_Context *, int, uint32_t, int, void *);

uintptr_t _Unwind_GetIP(struct _Unwind_Context *context) {
    uint32_t ip = 0;
    if (_Unwind_VRS_Get(context, 0, 15, 0, &ip) != 0) return 0;
    return ip & ~(uint32_t)1;
}

/* Backtrace symbolization can keep the instruction address for local symbols. */
void *_Unwind_FindEnclosingFunction(void *pc) {
    Dl_info info;
    if (pc && dladdr(pc, &info) != 0 && info.dli_saddr) return info.dli_saddr;
    return pc;
}
