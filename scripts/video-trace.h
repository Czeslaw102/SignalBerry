#ifndef SIGNALBERRY_VIDEO_TRACE_H
#define SIGNALBERRY_VIDEO_TRACE_H

#include <stdio.h>

extern int video_trace_enabled;

/* Records go into the exported service log. Log only fixed tokens, codec names and numbers. */
#define VIDEO_TRACE(...) do { \
    if (video_trace_enabled) \
        fprintf(stderr, "video-trace " __VA_ARGS__); \
} while (0)

static inline int video_trace_error(const char *operation, int error)
{
    VIDEO_TRACE("error operation=%s code=%d\n", operation, error);
    return error;
}

#endif
