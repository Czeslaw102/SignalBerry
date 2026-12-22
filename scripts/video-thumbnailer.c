/* Video probing, MP4 preparation and bounded RGB previews for BB10. */
#include <math.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <strings.h>
#include <unistd.h>
#include <libavcodec/avcodec.h>
#include <libavformat/avformat.h>
#include <libavutil/cpu.h>
#include <libavutil/display.h>
#include <libavutil/imgutils.h>
#include <libswscale/swscale.h>
#include <libavutil/time.h>
#ifdef __QNXNTO__
#include <sys/syspage.h>
#endif

#include "CrashLog.h"
#include "video-trace.h"
#include "video-encoding.h"

#define STAGE(label) (void)write(STDERR_FILENO, label "\n", sizeof(label))

int compress_video(AVFormatContext *input, int video_index, const char *path, int fallback, int budget_ms);
int video_trace_enabled;

static int write_frame(FILE *out, const AVFrame *frame, int rotation)
{
    const int swapped = rotation == 90 || rotation == 270;
    const int width_limit = swapped ? 240 : 320;
    const int height_limit = swapped ? 320 : 240;
    const double factor = fmin(1.0, fmin((double)width_limit / frame->width,
                                        (double)height_limit / frame->height));
    const int width = FFMAX(1, (int)(frame->width * factor));
    const int height = FFMAX(1, (int)(frame->height * factor));
    uint8_t *rgb[4] = {0};
    int stride[4] = {0};
    STAGE("scale-init");
    struct SwsContext *scaler = sws_getContext(frame->width, frame->height, frame->format,
        width, height, AV_PIX_FMT_RGB24, SWS_BILINEAR, NULL, NULL, NULL);
    int status = 4;
    if (!scaler || av_image_alloc(rgb, stride, width, height, AV_PIX_FMT_RGB24, 32) < 0)
        goto finish;
    STAGE("scale-frame");
    if (sws_scale(scaler, (const uint8_t *const *)frame->data, frame->linesize, 0,
                  frame->height, rgb, stride) != height)
        goto finish;

    STAGE("write-frame");
    const int out_width = swapped ? height : width;
    const int out_height = swapped ? width : height;
    if (fprintf(out, "P6\n%d %d\n255\n", out_width, out_height) < 0)
        goto finish;
    for (int y = 0; y < out_height; ++y) {
        uint8_t row[320 * 3];
        for (int x = 0; x < out_width; ++x) {
            int sx = x, sy = y;
            switch (rotation) {
            case 90:  sx = width - 1 - y; sy = x; break;
            case 180: sx = width - 1 - x; sy = height - 1 - y; break;
            case 270: sx = y; sy = height - 1 - x; break;
            }
            memcpy(row + 3 * x, rgb[0] + stride[0] * sy + 3 * sx, 3);
        }
        if (fwrite(row, 3, out_width, out) != (size_t)out_width)
            goto finish;
    }
    status = fflush(out) == 0 ? 0 : 4;
finish:
    sws_freeContext(scaler);
    av_freep(&rgb[0]);
    return status;
}

static int rotation_of(const AVCodecParameters *parameters)
{
    const AVPacketSideData *side = av_packet_side_data_get(parameters->coded_side_data,
        parameters->nb_coded_side_data, AV_PKT_DATA_DISPLAYMATRIX);
    if (!side || side->size < 9 * sizeof(int32_t))
        return 0;
    const double degrees = av_display_rotation_get((const int32_t *)side->data);
    if (!isfinite(degrees))
        return 0;
    return ((int)lround(degrees / 90) * 90 + 360) % 360;
}

static const char *video_mime(const AVFormatContext *input, const char *path)
{
    const char *formats = input->iformat->name;
    if (strstr(formats, "mov")) {
        const AVDictionaryEntry *brand = av_dict_get(input->metadata, "major_brand", NULL, 0);
        if (brand && !strncmp(brand->value, "qt", 2))
            return "video/quicktime";
        if (brand && !strncmp(brand->value, "3gp", 3))
            return "video/3gpp";
        if (brand && !strncmp(brand->value, "3g2", 3))
            return "video/3gpp2";
        return "video/mp4";
    }
    if (strstr(formats, "matroska")) {
        const char *extension = strrchr(path, '.');
        return extension && !strcasecmp(extension, ".webm") ? "video/webm" : "video/x-matroska";
    }
    if (!strcmp(formats, "avi"))
        return "video/x-msvideo";
    if (!strcmp(formats, "mpegts"))
        return "video/mp2t";
    return NULL;
}

static int remux_mp4(AVFormatContext *input, int video, const char *path)
{
    // Keep the original if any track would need transcoding or would be lost.
    if (input->nb_streams > 2) {
        VIDEO_TRACE("rejected reason=remux-extra-tracks stream_count=%u\n", input->nb_streams);
        return 5;
    }
    for (unsigned i = 0; i < input->nb_streams; ++i) {
        const AVCodecParameters *cp = input->streams[i]->codecpar;
        if ((int)i == video ? cp->codec_id != AV_CODEC_ID_H264
                            : cp->codec_type != AVMEDIA_TYPE_AUDIO || cp->codec_id != AV_CODEC_ID_AAC) {
            VIDEO_TRACE("rejected reason=remux-unsupported-track track_index=%u codec=%s\n",
                        i, avcodec_get_name(cp->codec_id));
            return 5;
        }
    }
    AVFormatContext *output = NULL;
    AVPacket *packet = NULL;
    AVDictionary *options = NULL;
    int status = 6;
    if (avformat_alloc_output_context2(&output, NULL, "mp4", path) < 0)
        goto finish;
    for (unsigned i = 0; i < input->nb_streams; ++i) {
        const AVStream *source = input->streams[i];
        AVStream *target = avformat_new_stream(output, NULL);
        if (!target || avcodec_parameters_copy(target->codecpar, source->codecpar) < 0)
            goto finish;
        target->codecpar->codec_tag = 0;
        target->time_base = source->time_base;
        target->avg_frame_rate = source->avg_frame_rate;
        target->disposition = source->disposition;
        av_dict_copy(&target->metadata, source->metadata, 0);
    }
    av_dict_copy(&output->metadata, input->metadata, 0);
    if (avio_open(&output->pb, path, AVIO_FLAG_WRITE) < 0)
        goto finish;
    av_dict_set(&options, "movflags", "+faststart", 0);
    if (avformat_write_header(output, &options) < 0)
        goto finish;
    packet = av_packet_alloc();
    if (!packet)
        goto finish;

    int result;
    while ((result = av_read_frame(input, packet)) >= 0) {
        const int i = packet->stream_index;
        av_packet_rescale_ts(packet, input->streams[i]->time_base, output->streams[i]->time_base);
        packet->pos = -1;
        if (av_interleaved_write_frame(output, packet) < 0)
            goto finish;
    }
    if (result == AVERROR_EOF && av_write_trailer(output) == 0)
        status = 0;
finish:
    av_packet_free(&packet);
    av_dict_free(&options);
    if (output) {
        if (avio_closep(&output->pb) < 0)
            status = 6;
        avformat_free_context(output);
    }
    return status;
}

int convert_voice(AVFormatContext *input, const char *path, int playback);

int main(int argc, char **argv)
{
    const int probe = argc == 3 && !strcmp(argv[1], "--probe");
    const int remux = argc == 4 && !strcmp(argv[1], "--mp4") && argv[3][0] == '/';
    const int has_output = (argc == 4 || argc == 5) && argv[3][0] == '/';
    const int h264 = has_output && !strcmp(argv[1], "--compress");
    const int fallback = has_output && !strcmp(argv[1], "--compress-mpeg4");
    const int compress = h264 || fallback;
    const int voice_playback = argc == 4 && has_output && !strcmp(argv[1], "--voice-wav");
    const int voice = voice_playback || (argc == 4 && has_output && !strcmp(argv[1], "--voice-aac"));
    if (argc != 2 && !probe && !remux && !compress && !voice)
        return 1;
    const char *path = argv[(probe || remux || compress || voice) ? 2 : 1];
    if (path[0] != '/')
        return 1;
    int budget_ms = 0;
    if (compress && argc == 5) {
        char *end;
        long value = strtol(argv[4], &end, 10);
        if (*end || value < 1 || value > VIDEO_MAX_BUDGET_MS) {
            STAGE("invalid-compression-budget");
            return 1;
        }
        budget_ms = (int)value;
    }
    if (compress) {
        installCrashLog(STDERR_FILENO);
        STAGE("compression-entry");
    }
    av_log_set_level(AV_LOG_QUIET);
    const char *trace = getenv("SIGNALBERRY_VIDEO_TRACE");
    video_trace_enabled = trace && !strcmp(trace, "1");
    if (video_trace_enabled)
        setvbuf(stderr, NULL, _IONBF, 0);
#ifdef __QNXNTO__
    // FFmpeg's generic ARM detection assumes all assembled instructions exist.
    if (!_syspage_ptr || !(SYSPAGE_ENTRY(cpuinfo)->flags & ARM_CPU_FLAG_NEON))
        av_force_cpu_flags(av_get_cpu_flags() & ~AV_CPU_FLAG_NEON);
#endif
    VIDEO_TRACE("runtime avcodec=%u avformat=%u swscale=%u cpu_flags=%d budget_ms=%d\n",
                avcodec_version(), avformat_version(), swscale_version(), av_get_cpu_flags(), budget_ms);
    const int64_t open_start = video_trace_enabled ? av_gettime_relative() : 0;
    av_max_alloc(32 * 1024 * 1024);
    STAGE("open-video");
    AVFormatContext *input = avformat_alloc_context();
    AVCodecContext *decoder = NULL;
    AVPacket *packet = NULL;
    AVFrame *frame = NULL;
    AVDictionary *options = NULL;
    const AVCodec *codec = NULL;
    int status = 2;

    if (!input) {
        video_trace_error("allocate-input", AVERROR(ENOMEM));
        return status;
    }
    input->probesize = (h264 ? 5 : 1) * 1024 * 1024;
    input->max_analyze_duration = (h264 ? 5 : 1) * AV_TIME_BASE;
    if (h264)
        input->flags |= AVFMT_FLAG_GENPTS;
    av_dict_set(&options, "protocol_whitelist", "file", 0);
    int error = avformat_open_input(&input, path, NULL, &options);
    if (error < 0) {
        video_trace_error("open-input", error);
        goto finish;
    }
    VIDEO_TRACE("input-opened elapsed_us=%lld probe_bytes=%lld\n",
                (long long)(av_gettime_relative() - open_start), (long long)input->probesize);
    STAGE("read-track");
    error = avformat_find_stream_info(input, NULL);
    if (error < 0) {
        video_trace_error("find-stream-info", error);
        goto finish;
    }
    if (voice) {
        status = convert_voice(input, argv[3], voice_playback);
        goto finish;
    }
    const int stream = av_find_best_stream(input, AVMEDIA_TYPE_VIDEO, -1, -1,
                                          (probe || remux || compress) ? NULL : &codec, 0);
    if (stream < 0 || (input->streams[stream]->disposition & AV_DISPOSITION_ATTACHED_PIC)) {
        VIDEO_TRACE("rejected reason=%s code=%d stream_count=%u\n",
                    stream < 0 ? "missing-video-track" : "attached-picture", stream, input->nb_streams);
        goto finish;
    }
    const AVCodecParameters *parameters = input->streams[stream]->codecpar;
    const int rotation = rotation_of(parameters);
    VIDEO_TRACE("tracks-read elapsed_us=%lld rotation=%d stream_count=%u video_index=%d demuxer=%s\n",
                (long long)(av_gettime_relative() - open_start), rotation, input->nb_streams, stream,
                input->iformat->name);
    if (probe) {
        const char *mime = video_mime(input, path);
        const int swapped = rotation == 90 || rotation == 270;
        if (mime && parameters->width > 0 && parameters->height > 0 &&
            printf("%s %d %d\n", mime, swapped ? parameters->height : parameters->width,
                   swapped ? parameters->width : parameters->height) > 0 && fflush(stdout) == 0)
            status = 0;
        goto finish;
    }
    if (remux) {
        STAGE("remux-mp4");
        status = remux_mp4(input, stream, argv[3]);
        goto finish;
    }
    if (compress) {
        status = compress_video(input, stream, argv[3], fallback, budget_ms);
        goto finish;
    }
    STAGE("open-decoder");
    decoder = avcodec_alloc_context3(codec);
    if (!decoder || avcodec_parameters_to_context(decoder, parameters) < 0)
        goto finish;
    decoder->thread_count = 1;
    decoder->max_pixels = 4096 * 4096;
    if (avcodec_open2(decoder, codec, NULL) < 0)
        goto finish;
    packet = av_packet_alloc();
    frame = av_frame_alloc();
    if (!packet || !frame)
        goto finish;

    // Signal Android requests a representative frame close to the start for its video preview.
    if (input->streams[stream]->start_time != AV_NOPTS_VALUE) {
        const int64_t timestamp = input->streams[stream]->start_time +
            av_rescale_q(1000, AV_TIME_BASE_Q, input->streams[stream]->time_base);
        av_seek_frame(input, stream, timestamp, AVSEEK_FLAG_BACKWARD);
    }
    STAGE("decode-frame");
    status = 3;
    for (int n = 0; n < 512; ++n) {
        const int eof = av_read_frame(input, packet) < 0;
        if (!eof && packet->stream_index != stream) {
            av_packet_unref(packet);
            continue;
        }
        const int decoded = avcodec_send_packet(decoder, eof ? NULL : packet);
        av_packet_unref(packet);
        if (decoded < 0 && decoded != AVERROR(EAGAIN))
            break;
        if (avcodec_receive_frame(decoder, frame) == 0) {
            status = write_frame(stdout, frame, rotation);
            break;
        }
        if (eof)
            break;
    }
finish:
    av_dict_free(&options);
    av_frame_free(&frame);
    av_packet_free(&packet);
    avcodec_free_context(&decoder);
    avformat_close_input(&input);
    return status;
}
