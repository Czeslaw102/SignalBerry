#ifndef SIGNALBERRY_VIDEO_OPENMAX_H
#define SIGNALBERRY_VIDEO_OPENMAX_H

#include <pthread.h>
#include <OMX_Component.h>

typedef OMX_ERRORTYPE (*GetHandleFn)(OMX_HANDLETYPE *, OMX_STRING, OMX_PTR, OMX_CALLBACKTYPE *);
typedef OMX_ERRORTYPE (*FreeHandleFn)(OMX_HANDLETYPE);

#define INIT_OMX(value) do { \
    memset(&(value), 0, sizeof(value)); \
    (value).nSize = sizeof(value); \
    (value).nVersion.s.nVersionMajor = 1; \
    (value).nVersion.s.nVersionMinor = 1; \
    (value).nVersion.s.nRevision = 2; \
} while (0)

enum { OMX_VIDEO_INPUT, OMX_VIDEO_OUTPUT, OMX_VIDEO_PORTS, OMX_VIDEO_MAX_BUFFERS = 32 };
#define OMX_QCOM_TILED_NV12 ((OMX_COLOR_FORMATTYPE)0x7f000004)

typedef struct {
    OMX_BUFFERHEADERTYPE *header;
    int pending;
} VideoBuffer;

typedef struct {
    OMX_HANDLETYPE handle;
    const char *name;
    pthread_mutex_t lock;
    pthread_cond_t changed;
    OMX_STATETYPE state;
    OMX_ERRORTYPE error;
    OMX_PARAM_PORTDEFINITIONTYPE ports[OMX_VIDEO_PORTS];
    VideoBuffer buffers[OMX_VIDEO_PORTS][OMX_VIDEO_MAX_BUFFERS];
    VideoBuffer *ready[OMX_VIDEO_MAX_BUFFERS];
    unsigned head, ready_count;
    int output_changed, output_disabled, output_enabled;
} VideoCodec;

int video_codec_open(VideoCodec *, GetHandleFn, int width, int height, unsigned fps_q16, int bitrate);
int video_codec_stop(VideoCodec *, FreeHandleFn);
int video_codec_refresh_output(VideoCodec *);
int video_codec_fill(VideoCodec *);
VideoBuffer *video_codec_input(VideoCodec *);
VideoBuffer *video_codec_output(VideoCodec *);
void video_codec_release(VideoCodec *, VideoBuffer *);
int video_codec_submit(VideoCodec *, VideoBuffer *, const void *, size_t, OMX_U32, OMX_TICKS);
int video_codec_healthy(VideoCodec *);
int transcode_openmax(GetHandleFn, FreeHandleFn, const char *source, const char *target, int budget_ms);

#endif
