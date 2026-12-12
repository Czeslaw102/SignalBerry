#ifndef SIGNALBERRY_VIDEO_ENCODING_H
#define SIGNALBERRY_VIDEO_ENCODING_H

#include <errno.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <libavutil/avutil.h>
#include <libavutil/mathematics.h>

#define VIDEO_MAX_FRAME_RATE 30
#define VIDEO_MAX_BUDGET_MS 110000

static inline void video_report_progress(int64_t done, int64_t total)
{
    if (total > 0) {
        printf("%lld %lld\n", (long long)av_clip64(done, 0, total), (long long)total);
        fflush(stdout);
    }
}

static inline int64_t video_frame_slot(int64_t elapsed, AVRational time_base, AVRational fps)
{
    AVRational period = av_inv_q(fps);
    // Allow for timestamp rounding around the interval boundary.
    int64_t tolerance = av_rescale_q(1, period, time_base) / 8;
    return av_rescale_q_rnd(elapsed + tolerance, time_base, period, AV_ROUND_DOWN);
}

static inline int video_high_quality(void)
{
    const char *quality = getenv("SIGNALBERRY_VIDEO_QUALITY");
    return quality && !strcmp(quality, "high");
}

static inline int64_t video_target_bitrate(int64_t duration, int64_t audio_rate,
                                           int64_t preferred, int64_t minimum)
{
    const char *limit = getenv("SIGNALBERRY_VIDEO_LIMIT_BYTES");
    if (limit && duration > 0) {
        char *end;
        errno = 0;
        int64_t bytes = strtoll(limit, &end, 10);
        if (!errno && end != limit && !*end && bytes > 0) {
            // Leave room for muxing overhead and encoders that overshoot their target.
            int64_t target = av_rescale(bytes - bytes / 10, 8 * AV_TIME_BASE, duration);
            if (target >= 0)
                return av_clip64(target - audio_rate, minimum, preferred);
        }
    }
    return preferred;
}

#endif
