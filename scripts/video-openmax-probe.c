/* Query the OpenMAX IL components available to the BB10 attachment process. */
#include <dlfcn.h>
#include <stdio.h>
#include <string.h>
#include <OMX_Core.h>
#include <OMX_Component.h>

#include "video-openmax.h"
#include "video-trace.h"

typedef OMX_ERRORTYPE (*CoreEntry)(void);

typedef struct {
    char *name;
    OMX_HANDLETYPE component;
} ProbeContext;

static OMX_ERRORTYPE on_event(OMX_HANDLETYPE component, OMX_PTR app, OMX_EVENTTYPE event,
                             OMX_U32 first, OMX_U32 second, OMX_PTR data)
{
    (void)component;
    (void)data;
    const ProbeContext *probe = app;
    VIDEO_TRACE("openmax-event name=%s event=%u first=0x%08lx second=0x%08lx\n",
                probe ? probe->name : "unknown", (unsigned)event, (unsigned long)first, (unsigned long)second);
    return OMX_ErrorNone;
}

static OMX_ERRORTYPE on_buffer(OMX_HANDLETYPE component, OMX_PTR app, OMX_BUFFERHEADERTYPE *buffer)
{
    (void)component;
    (void)app;
    (void)buffer;
    return OMX_ErrorNone;
}

static int probe_component(GetHandleFn get_handle, FreeHandleFn free_handle, char *name)
{
    static OMX_CALLBACKTYPE callbacks = { on_event, on_buffer, on_buffer };
    // Keep the callback context alive through OMX_Deinit, including if FreeHandle fails.
    static ProbeContext probe;
    probe.name = name;
    probe.component = NULL;
    VIDEO_TRACE("openmax-operation name=%s operation=get-handle\n", name);
    OMX_ERRORTYPE result = get_handle(&probe.component, name, &probe, &callbacks);
    VIDEO_TRACE("openmax-handle name=%s status=0x%08x\n", name, (unsigned)result);
    OMX_HANDLETYPE component = probe.component;
    if (result != OMX_ErrorNone || !component)
        return 3;

    OMX_PORT_PARAM_TYPE ports;
    INIT_OMX(ports);
    VIDEO_TRACE("openmax-operation name=%s operation=query-video-ports\n", name);
    result = OMX_GetParameter(component, OMX_IndexParamVideoInit, &ports);
    VIDEO_TRACE("openmax-ports name=%s status=0x%08x count=%lu first_port=%lu\n",
                name, (unsigned)result, (unsigned long)ports.nPorts, (unsigned long)ports.nStartPortNumber);
    if (result == OMX_ErrorNone && ports.nPorts <= 16) {
        for (OMX_U32 i = 0; i < ports.nPorts; ++i) {
            OMX_PARAM_PORTDEFINITIONTYPE port;
            INIT_OMX(port);
            port.nPortIndex = ports.nStartPortNumber + i;
            result = OMX_GetParameter(component, OMX_IndexParamPortDefinition, &port);
            VIDEO_TRACE("openmax-port name=%s index=%lu status=0x%08x direction=%u codec=%u color=0x%08x width=%lu height=%lu stride=%ld slice_height=%lu buffer_bytes=%lu buffer_count=%lu\n",
                        name, (unsigned long)port.nPortIndex, (unsigned)result, (unsigned)port.eDir,
                        (unsigned)port.format.video.eCompressionFormat, (unsigned)port.format.video.eColorFormat,
                        (unsigned long)port.format.video.nFrameWidth, (unsigned long)port.format.video.nFrameHeight,
                        (long)port.format.video.nStride, (unsigned long)port.format.video.nSliceHeight,
                        (unsigned long)port.nBufferSize, (unsigned long)port.nBufferCountActual);
            if (result != OMX_ErrorNone || port.eDomain != OMX_PortDomainVideo)
                continue;
            for (OMX_U32 j = 0; j < 16; ++j) {
                OMX_VIDEO_PARAM_PORTFORMATTYPE format;
                INIT_OMX(format);
                format.nPortIndex = port.nPortIndex;
                format.nIndex = j;
                result = OMX_GetParameter(component, OMX_IndexParamVideoPortFormat, &format);
                if (result != OMX_ErrorNone) {
                    VIDEO_TRACE("openmax-formats-end name=%s port=%lu count=%lu status=0x%08x\n",
                                name, (unsigned long)port.nPortIndex, (unsigned long)j, (unsigned)result);
                    break;
                }
                VIDEO_TRACE("openmax-format name=%s port=%lu index=%lu codec=%u color=0x%08x\n",
                            name, (unsigned long)port.nPortIndex, (unsigned long)j,
                            (unsigned)format.eCompressionFormat, (unsigned)format.eColorFormat);
            }
        }
    }
    VIDEO_TRACE("openmax-operation name=%s operation=free-handle\n", name);
    result = free_handle(component);
    VIDEO_TRACE("openmax-release name=%s status=0x%08x\n", name, (unsigned)result);
    return result == OMX_ErrorNone ? 0 : 3;
}

int run_openmax(const char *kind, const char *source, const char *target, int budget_ms)
{
    static char decoder[] = "OMX.qcom.video.decoder.avc";
    static char encoder[] = "OMX.qcom.video.encoder.avc";
    char *name;
    if (source || !strcmp(kind, "encoder"))
        name = encoder;
    else if (!strcmp(kind, "decoder"))
        name = decoder;
    else
        return 1;

    void *core = dlopen("/base/lib/libOmxCore.so", RTLD_NOW);
    if (!core)
        core = dlopen("libOmxCore.so", RTLD_NOW);
    if (!core) {
        VIDEO_TRACE("openmax-core result=library-unavailable\n");
        return 2;
    }
    CoreEntry init = (CoreEntry)dlsym(core, "OMX_Init");
    CoreEntry deinit = (CoreEntry)dlsym(core, "OMX_Deinit");
    GetHandleFn get_handle = (GetHandleFn)dlsym(core, "OMX_GetHandle");
    FreeHandleFn free_handle = (FreeHandleFn)dlsym(core, "OMX_FreeHandle");
    if (!init || !deinit || !get_handle || !free_handle) {
        VIDEO_TRACE("openmax-core result=missing-api\n");
        dlclose(core);
        return 2;
    }
    VIDEO_TRACE("openmax-operation name=%s operation=init\n", name);
    OMX_ERRORTYPE result = init();
    VIDEO_TRACE("openmax-init status=0x%08x\n", (unsigned)result);
    if (result != OMX_ErrorNone) {
        dlclose(core);
        return 2;
    }

    int status = source ? transcode_openmax(get_handle, free_handle, source, target, budget_ms) :
        probe_component(get_handle, free_handle, name);
    if (source && status == 4)
        return status;
    VIDEO_TRACE("openmax-operation name=%s operation=deinit\n", name);
    result = deinit();
    VIDEO_TRACE("openmax-deinit status=0x%08x\n", (unsigned)result);
    dlclose(core);
    return status;
}
