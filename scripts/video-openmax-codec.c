#define _POSIX_C_SOURCE 200809L
#include <string.h>
#include <time.h>

#include "video-openmax.h"
#include "video-trace.h"

static int check(const VideoCodec *codec, const char *step, OMX_ERRORTYPE result)
{
    if (result != OMX_ErrorNone)
        VIDEO_TRACE("openmax-codec-error codec=%s step=%s code=0x%08x\n", codec->name, step, (unsigned)result);
    return result == OMX_ErrorNone;
}

static OMX_ERRORTYPE event(OMX_HANDLETYPE handle, OMX_PTR app, OMX_EVENTTYPE type,
                          OMX_U32 first, OMX_U32 second, OMX_PTR data)
{
    (void)handle;
    (void)data;
    VideoCodec *codec = app;
    pthread_mutex_lock(&codec->lock);
    if (type == OMX_EventError)
        codec->error = (OMX_ERRORTYPE)first;
    else if (type == OMX_EventPortSettingsChanged && first == OMX_VIDEO_OUTPUT &&
             (!second || second == OMX_IndexParamPortDefinition))
        codec->output_changed = 1;
    else if (type == OMX_EventCmdComplete && first == OMX_CommandStateSet)
        codec->state = (OMX_STATETYPE)second;
    else if (type == OMX_EventCmdComplete && second == OMX_VIDEO_OUTPUT) {
        if (first == OMX_CommandPortDisable)
            codec->output_disabled = 1;
        if (first == OMX_CommandPortEnable)
            codec->output_enabled = 1;
    }
    VIDEO_TRACE("openmax-codec-event codec=%s event=%u first=0x%08lx second=0x%08lx\n",
                codec->name, (unsigned)type, (unsigned long)first, (unsigned long)second);
    pthread_cond_signal(&codec->changed);
    pthread_mutex_unlock(&codec->lock);
    return OMX_ErrorNone;
}

void video_codec_release(VideoCodec *codec, VideoBuffer *buffer)
{
    pthread_mutex_lock(&codec->lock);
    buffer->pending = 0;
    pthread_cond_signal(&codec->changed);
    pthread_mutex_unlock(&codec->lock);
}

static OMX_ERRORTYPE emptied(OMX_HANDLETYPE handle, OMX_PTR app, OMX_BUFFERHEADERTYPE *header)
{
    (void)handle;
    video_codec_release(app, header->pAppPrivate);
    return OMX_ErrorNone;
}

static OMX_ERRORTYPE filled(OMX_HANDLETYPE handle, OMX_PTR app, OMX_BUFFERHEADERTYPE *header)
{
    (void)handle;
    VideoCodec *codec = app;
    pthread_mutex_lock(&codec->lock);
    if (codec->ready_count >= OMX_VIDEO_MAX_BUFFERS ||
        header->nOffset > header->nAllocLen || header->nFilledLen > header->nAllocLen - header->nOffset) {
        codec->error = OMX_ErrorOverflow;
    } else {
        codec->ready[(codec->head + codec->ready_count) % OMX_VIDEO_MAX_BUFFERS] = header->pAppPrivate;
        ++codec->ready_count;
    }
    pthread_cond_signal(&codec->changed);
    pthread_mutex_unlock(&codec->lock);
    return OMX_ErrorNone;
}

static int get_port(VideoCodec *codec, OMX_U32 index)
{
    OMX_PARAM_PORTDEFINITIONTYPE *port = &codec->ports[index];
    INIT_OMX(*port);
    port->nPortIndex = index;
    if (!check(codec, "read-port", OMX_GetParameter(codec->handle, OMX_IndexParamPortDefinition, port)))
        return 0;
    const OMX_VIDEO_PORTDEFINITIONTYPE *video = &port->format.video;
    VIDEO_TRACE("openmax-codec-port codec=%s port=%lu width=%lu height=%lu stride=%ld slice=%lu color=0x%08x bitrate=%lu buffers=%lu bytes=%lu\n",
                codec->name, (unsigned long)index, (unsigned long)video->nFrameWidth,
                (unsigned long)video->nFrameHeight, (long)video->nStride, (unsigned long)video->nSliceHeight,
                (unsigned)video->eColorFormat, (unsigned long)video->nBitrate,
                (unsigned long)port->nBufferCountActual, (unsigned long)port->nBufferSize);
    return port->eDomain == OMX_PortDomainVideo && port->nBufferCountActual > 0 &&
        port->nBufferCountActual <= OMX_VIDEO_MAX_BUFFERS && port->nBufferSize && port->nBufferSize <= (16u << 20);
}

static int set_port(VideoCodec *codec, OMX_U32 index)
{
    return check(codec, index == OMX_VIDEO_INPUT ? "configure-input" : "configure-output",
                 OMX_SetParameter(codec->handle, OMX_IndexParamPortDefinition, &codec->ports[index]));
}

static void disable_rate_control_frame_skips(VideoCodec *codec, int bitrate)
{
    OMX_VIDEO_PARAM_BITRATETYPE rate;
    INIT_OMX(rate);
    rate.nPortIndex = OMX_VIDEO_OUTPUT;
    if (OMX_GetParameter(codec->handle, OMX_IndexParamVideoBitrate, &rate) != OMX_ErrorNone)
        return;

    OMX_VIDEO_CONTROLRATETYPE original = rate.eControlRate;
    if (original == OMX_Video_ControlRateVariableSkipFrames)
        rate.eControlRate = OMX_Video_ControlRateVariable;
    else if (original == OMX_Video_ControlRateConstantSkipFrames)
        rate.eControlRate = OMX_Video_ControlRateConstant;
    if (original == rate.eControlRate)
        return;

    rate.nTargetBitrate = bitrate;
    OMX_ERRORTYPE result = OMX_SetParameter(codec->handle, OMX_IndexParamVideoBitrate, &rate);
    VIDEO_TRACE("openmax-rate-control old=%u requested=%u status=0x%08x\n",
                (unsigned)original, (unsigned)rate.eControlRate, (unsigned)result);
}

static int send_command(VideoCodec *codec, OMX_COMMANDTYPE command, OMX_U32 value)
{
    return check(codec, "send-command", OMX_SendCommand(codec->handle, command, value, NULL));
}

static int wait_for(VideoCodec *codec, OMX_STATETYPE state, const int *flag, const char *step)
{
    struct timespec end;
    if (clock_gettime(CLOCK_REALTIME, &end) != 0)
        return 0;
    end.tv_sec += 3;
    pthread_mutex_lock(&codec->lock);
    int wait = 0;
    while (!(flag ? *flag : codec->state == state) && !codec->error && !wait)
        wait = pthread_cond_timedwait(&codec->changed, &codec->lock, &end);
    int ok = !codec->error && (flag ? *flag : codec->state == state);
    VIDEO_TRACE("openmax-codec-wait codec=%s step=%s state=%u error=0x%08x wait=%d\n",
                codec->name, step, (unsigned)codec->state, (unsigned)codec->error, wait);
    pthread_mutex_unlock(&codec->lock);
    return ok;
}

static int allocate_port(VideoCodec *codec, OMX_U32 port)
{
    const OMX_PARAM_PORTDEFINITIONTYPE *definition = &codec->ports[port];
    for (OMX_U32 i = 0; i < definition->nBufferCountActual; ++i) {
        VideoBuffer *buffer = &codec->buffers[port][i];
        if (!check(codec, "allocate", OMX_AllocateBuffer(codec->handle, &buffer->header, port, buffer,
                                                          definition->nBufferSize)) || !buffer->header)
            return 0;
    }
    return 1;
}

static int free_port(VideoCodec *codec, OMX_U32 port)
{
    for (OMX_U32 i = 0; i < codec->ports[port].nBufferCountActual; ++i) {
        VideoBuffer *buffer = &codec->buffers[port][i];
        if (!check(codec, "free-buffer", OMX_FreeBuffer(codec->handle, port, buffer->header)))
            return 0;
        buffer->header = NULL;
        buffer->pending = 0;
    }
    return 1;
}

int video_codec_open(VideoCodec *codec, GetHandleFn get, int width, int height, unsigned fps_q16, int bitrate)
{
    static char encoder[] = "OMX.qcom.video.encoder.avc";
    static char decoder[] = "OMX.qcom.video.decoder.avc";
    static OMX_CALLBACKTYPE callbacks = { event, emptied, filled };
    codec->name = bitrate ? "encoder" : "decoder";
    codec->state = OMX_StateLoaded;
    if (pthread_mutex_init(&codec->lock, NULL) || pthread_cond_init(&codec->changed, NULL))
        return 0;
    if (!check(codec, "get-handle", get(&codec->handle, bitrate ? encoder : decoder, codec, &callbacks)) || !codec->handle)
        return 0;

    OMX_VIDEO_PARAM_PORTFORMATTYPE format;
    INIT_OMX(format);
    format.nPortIndex = OMX_VIDEO_INPUT;
    format.xFramerate = fps_q16;
    format.eColorFormat = bitrate ? OMX_QCOM_TILED_NV12 : OMX_COLOR_FormatUnused;
    format.eCompressionFormat = bitrate ? OMX_VIDEO_CodingUnused : OMX_VIDEO_CodingAVC;
    if (bitrate && !check(codec, "select-tiled", OMX_SetParameter(codec->handle, OMX_IndexParamVideoPortFormat, &format)))
        return 0;
    if (!get_port(codec, OMX_VIDEO_INPUT))
        return 0;
    OMX_PARAM_PORTDEFINITIONTYPE *in = &codec->ports[OMX_VIDEO_INPUT];
    in->format.video.nFrameWidth = width;
    in->format.video.nFrameHeight = height;
    in->format.video.xFramerate = fps_q16;
    in->format.video.eCompressionFormat = format.eCompressionFormat;
    in->format.video.eColorFormat = format.eColorFormat;
    if (bitrate) {
        in->format.video.nStride = width;
        in->format.video.nSliceHeight = (height + 31) & ~31;
    } else if (in->nBufferSize < (1u << 20)) {
        in->nBufferSize = 1u << 20;
    }
    if (!set_port(codec, OMX_VIDEO_INPUT))
        return 0;
    if (!bitrate)
        check(codec, "select-avc", OMX_SetParameter(codec->handle, OMX_IndexParamVideoPortFormat, &format));
    if (!get_port(codec, OMX_VIDEO_OUTPUT))
        return 0;
    if (bitrate) {
        OMX_VIDEO_PORTDEFINITIONTYPE *out = &codec->ports[OMX_VIDEO_OUTPUT].format.video;
        out->nFrameWidth = width;
        out->nFrameHeight = height;
        out->xFramerate = fps_q16;
        out->nBitrate = bitrate;
        out->eCompressionFormat = OMX_VIDEO_CodingAVC;
        if (!set_port(codec, OMX_VIDEO_OUTPUT))
            return 0;
        disable_rate_control_frame_skips(codec, bitrate);
        if (!get_port(codec, OMX_VIDEO_OUTPUT))
            return 0;
        if (out->nFrameWidth != (OMX_U32)width || out->nFrameHeight != (OMX_U32)height ||
            out->eCompressionFormat != OMX_VIDEO_CodingAVC)
            return 0;
    }
    if (!get_port(codec, OMX_VIDEO_INPUT))
        return 0;
    return send_command(codec, OMX_CommandStateSet, OMX_StateIdle) &&
        allocate_port(codec, OMX_VIDEO_INPUT) && allocate_port(codec, OMX_VIDEO_OUTPUT) &&
        wait_for(codec, OMX_StateIdle, NULL, "idle") &&
        send_command(codec, OMX_CommandStateSet, OMX_StateExecuting) &&
        wait_for(codec, OMX_StateExecuting, NULL, "executing");
}

int video_codec_stop(VideoCodec *codec, FreeHandleFn release)
{
    return send_command(codec, OMX_CommandStateSet, OMX_StateIdle) && wait_for(codec, OMX_StateIdle, NULL, "stop") &&
        send_command(codec, OMX_CommandStateSet, OMX_StateLoaded) &&
        free_port(codec, OMX_VIDEO_INPUT) && free_port(codec, OMX_VIDEO_OUTPUT) &&
        wait_for(codec, OMX_StateLoaded, NULL, "loaded") && check(codec, "release", release(codec->handle));
}

static int wait_output_returned(VideoCodec *codec)
{
    struct timespec end;
    if (clock_gettime(CLOCK_REALTIME, &end) != 0)
        return 0;
    end.tv_sec += 2;
    pthread_mutex_lock(&codec->lock);
    unsigned pending = 0;
    for (OMX_U32 i = 0; i < codec->ports[OMX_VIDEO_OUTPUT].nBufferCountActual; ++i)
        pending += codec->buffers[OMX_VIDEO_OUTPUT][i].pending;
    int wait = 0;
    while (codec->ready_count < pending && !codec->error && !wait)
        wait = pthread_cond_timedwait(&codec->changed, &codec->lock, &end);
    int ok = codec->ready_count == pending && !codec->error;
    VIDEO_TRACE("openmax-codec-drain codec=%s returned=%u pending=%u wait=%d\n",
                codec->name, codec->ready_count, pending, wait);
    pthread_mutex_unlock(&codec->lock);
    return ok;
}

int video_codec_refresh_output(VideoCodec *codec)
{
    pthread_mutex_lock(&codec->lock);
    int changed = codec->output_changed;
    codec->output_changed = 0;
    if (changed)
        codec->output_disabled = codec->output_enabled = 0;
    pthread_mutex_unlock(&codec->lock);
    if (!changed)
        return 1;
    if (!send_command(codec, OMX_CommandPortDisable, OMX_VIDEO_OUTPUT) ||
        !wait_output_returned(codec) ||
        !free_port(codec, OMX_VIDEO_OUTPUT) || !wait_for(codec, 0, &codec->output_disabled, "disable-output"))
        return 0;
    // The disable completion confirms no callbacks still use the old buffers.
    pthread_mutex_lock(&codec->lock);
    codec->head = codec->ready_count = 0;
    pthread_mutex_unlock(&codec->lock);
    return get_port(codec, OMX_VIDEO_OUTPUT) &&
        send_command(codec, OMX_CommandPortEnable, OMX_VIDEO_OUTPUT) &&
        allocate_port(codec, OMX_VIDEO_OUTPUT) && wait_for(codec, 0, &codec->output_enabled, "enable-output");
}

static VideoBuffer *take_buffer(VideoCodec *codec, OMX_U32 port)
{
    VideoBuffer *free = NULL;
    pthread_mutex_lock(&codec->lock);
    for (OMX_U32 i = 0; i < codec->ports[port].nBufferCountActual; ++i) {
        VideoBuffer *buffer = &codec->buffers[port][i];
        if (!buffer->pending) {
            buffer->pending = 1;
            free = buffer;
            break;
        }
    }
    pthread_mutex_unlock(&codec->lock);
    return free;
}

int video_codec_fill(VideoCodec *codec)
{
    for (OMX_U32 i = 0; i < codec->ports[OMX_VIDEO_OUTPUT].nBufferCountActual; ++i) {
        VideoBuffer *buffer = take_buffer(codec, OMX_VIDEO_OUTPUT);
        if (!buffer)
            break;
        OMX_BUFFERHEADERTYPE *header = buffer->header;
        header->nFilledLen = header->nOffset = header->nFlags = 0;
        if (!check(codec, "fill", OMX_FillThisBuffer(codec->handle, header)))
            return 0;
    }
    return 1;
}

VideoBuffer *video_codec_input(VideoCodec *codec)
{
    return take_buffer(codec, OMX_VIDEO_INPUT);
}

VideoBuffer *video_codec_output(VideoCodec *codec)
{
    VideoBuffer *buffer = NULL;
    pthread_mutex_lock(&codec->lock);
    if (codec->ready_count) {
        buffer = codec->ready[codec->head];
        codec->head = (codec->head + 1) % OMX_VIDEO_MAX_BUFFERS;
        --codec->ready_count;
    }
    pthread_mutex_unlock(&codec->lock);
    return buffer;
}

int video_codec_submit(VideoCodec *codec, VideoBuffer *buffer, const void *data, size_t size,
                       OMX_U32 flags, OMX_TICKS pts)
{
    OMX_BUFFERHEADERTYPE *header = buffer->header;
    if (size > header->nAllocLen)
        return check(codec, "input-too-large", OMX_ErrorOverflow);
    if (size)
        memcpy(header->pBuffer, data, size);
    if (size && flags == OMX_BUFFERFLAG_ENDOFFRAME && !strcmp(codec->name, "encoder") && header->nAllocLen > size) {
        // Initialize padding if the encoder allocates a larger input buffer.
        memset(header->pBuffer + size, 128, header->nAllocLen - size);
        size = header->nAllocLen;
    }
    header->nFilledLen = size;
    header->nOffset = 0;
    header->nFlags = flags;
    header->nTimeStamp = pts;
    return check(codec, "submit", OMX_EmptyThisBuffer(codec->handle, header));
}

int video_codec_healthy(VideoCodec *codec)
{
    pthread_mutex_lock(&codec->lock);
    int ok = !codec->error;
    pthread_mutex_unlock(&codec->lock);
    return ok;
}
