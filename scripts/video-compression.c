/* Re-encode a video track for sending, preserving its audio and timestamps. */
#include <errno.h>
#include <stdio.h>
#include <string.h>
#include <libavcodec/avcodec.h>
#include <libavformat/avformat.h>
#include <libavutil/audio_fifo.h>
#include <libavutil/opt.h>
#include <libavutil/time.h>
#include <libswresample/swresample.h>
#include <libswscale/swscale.h>

#include "video-trace.h"
#include "video-encoding.h"

typedef struct {
    AVCodecContext *decoder, *encoder;
    AVFormatContext *output;
    AVStream *video;
    AVFrame *decoded, *scaled;
    AVPacket *encoded;
    struct SwsContext *scaler;
    int64_t first_pts, last_pts, last_slot;
    int64_t decode_us, scale_us, encode_mux_us, packet_bytes;
    unsigned decoded_frames, selected_frames;
    unsigned frames;
    int limit_fps;
} VideoCompression;

typedef struct {
    const AVStream *source;
    AVStream *target;
    AVCodecContext *decoder, *encoder;
    AVAudioFifo *fifo;
    SwrContext *resampler;
    AVFrame *decoded, *converted, *frame;
    AVPacket *packet;
    int64_t next_pts, packet_bytes;
    unsigned packets;
} AudioCompression;

static int64_t trace_clock(void)
{
    return video_trace_enabled ? av_gettime_relative() : 0;
}

static int write_encoded(AVCodecContext *encoder, AVFormatContext *output, AVStream *stream,
                         AVPacket *packet, AVFrame *frame, unsigned *packets, int64_t *bytes)
{
    int err = avcodec_send_frame(encoder, frame);
    if (err < 0)
        return video_trace_error("send-frame-to-encoder", err);
    while ((err = avcodec_receive_packet(encoder, packet)) == 0) {
        packet->stream_index = stream->index;
        av_packet_rescale_ts(packet, encoder->time_base, stream->time_base);
        const int size = packet->size;
        err = av_interleaved_write_frame(output, packet);
        if (err < 0)
            return video_trace_error("mux-encoded-packet", err);
        ++*packets;
        *bytes += size;
    }
    return err == AVERROR(EAGAIN) || err == AVERROR_EOF ? 0 : video_trace_error("receive-encoded-packet", err);
}

static int setup_audio(AudioCompression *audio, AVFormatContext *output, enum AVCodecID voice_codec)
{
    const AVCodecParameters *parameters = audio->source->codecpar;
    audio->target = avformat_new_stream(output, NULL);
    if (!audio->target)
        return AVERROR(ENOMEM);
    if (voice_codec == AV_CODEC_ID_NONE && parameters->codec_id == AV_CODEC_ID_AAC) {
        int err = avcodec_parameters_copy(audio->target->codecpar, parameters);
        audio->target->codecpar->codec_tag = 0;
        audio->target->time_base = audio->source->time_base;
        return err;
    }
    const AVCodec *decoder = avcodec_find_decoder(parameters->codec_id);
    const AVCodec *encoder = avcodec_find_encoder(voice_codec == AV_CODEC_ID_NONE ? AV_CODEC_ID_AAC : voice_codec);
    if (!decoder || !encoder)
        return AVERROR_DECODER_NOT_FOUND;
    audio->decoder = avcodec_alloc_context3(decoder);
    audio->encoder = avcodec_alloc_context3(encoder);
    if (!audio->decoder || !audio->encoder || avcodec_parameters_to_context(audio->decoder, parameters) < 0)
        return AVERROR(ENOMEM);
    audio->decoder->pkt_timebase = audio->source->time_base;
    audio->decoder->thread_count = 1;
    int err = avcodec_open2(audio->decoder, decoder, NULL);
    if (err < 0)
        return err;
    const int channels = voice_codec != AV_CODEC_ID_NONE || parameters->ch_layout.nb_channels == 1 ? 1 : 2;
    av_channel_layout_default(&audio->encoder->ch_layout, channels);
    audio->encoder->sample_rate = voice_codec == AV_CODEC_ID_NONE ? 48000 : 24000;
    audio->encoder->sample_fmt = voice_codec == AV_CODEC_ID_PCM_S16LE ? AV_SAMPLE_FMT_S16 : AV_SAMPLE_FMT_FLTP;
    audio->encoder->time_base = (AVRational){1, audio->encoder->sample_rate};
    audio->encoder->bit_rate = voice_codec == AV_CODEC_ID_AAC ? 32000 : channels == 1 ? 64000 : 96000;
    audio->encoder->flags |= AV_CODEC_FLAG_GLOBAL_HEADER;
    err = avcodec_open2(audio->encoder, encoder, NULL);
    if (err < 0)
        return err;
    audio->target->time_base = audio->encoder->time_base;
    err = avcodec_parameters_from_context(audio->target->codecpar, audio->encoder);
    if (err < 0)
        return err;
    audio->fifo = av_audio_fifo_alloc(audio->encoder->sample_fmt, channels, FFMAX(1024, audio->encoder->frame_size));
    audio->decoded = av_frame_alloc();
    audio->converted = av_frame_alloc();
    audio->frame = av_frame_alloc();
    audio->packet = av_packet_alloc();
    audio->resampler = swr_alloc();
    return audio->fifo && audio->decoded && audio->converted && audio->frame && audio->packet && audio->resampler
        ? 0 : AVERROR(ENOMEM);
}

static int drain_audio(AudioCompression *audio, AVFormatContext *output, int flush)
{
    const int frame_size = audio->encoder->frame_size > 0 ? audio->encoder->frame_size : 1024;
    int samples;
    while ((samples = av_audio_fifo_size(audio->fifo)) >= frame_size || (flush && samples > 0)) {
        AVFrame *frame = audio->frame;
        av_frame_unref(frame);
        frame->format = audio->encoder->sample_fmt;
        frame->sample_rate = audio->encoder->sample_rate;
        frame->nb_samples = FFMIN(samples, frame_size);
        frame->pts = audio->next_pts;
        if (av_channel_layout_copy(&frame->ch_layout, &audio->encoder->ch_layout) < 0 ||
            av_frame_get_buffer(frame, 0) < 0 ||
            av_audio_fifo_read(audio->fifo, (void **)frame->extended_data, frame->nb_samples) != frame->nb_samples)
            return AVERROR(ENOMEM);
        audio->next_pts += frame->nb_samples;
        int err = write_encoded(audio->encoder, output, audio->target, audio->packet, frame,
                                &audio->packets, &audio->packet_bytes);
        if (err < 0)
            return err;
    }
    return 0;
}

static int convert_audio(AudioCompression *audio, AVFormatContext *output, AVFrame *source)
{
    AVFrame *frame = audio->converted;
    av_frame_unref(frame);
    frame->format = audio->encoder->sample_fmt;
    frame->sample_rate = audio->encoder->sample_rate;
    if (av_channel_layout_copy(&frame->ch_layout, &audio->encoder->ch_layout) < 0)
        return AVERROR(ENOMEM);
    // WAV can declare a channel count without channel positions. Swr assigns
    // the default layout internally and expects that layout on later frames.
    if (source && source->ch_layout.order == AV_CHANNEL_ORDER_UNSPEC)
        av_channel_layout_default(&source->ch_layout, source->ch_layout.nb_channels);
    int err = swr_convert_frame(audio->resampler, frame, source);
    if (err < 0)
        return err;
    if (frame->nb_samples && av_audio_fifo_write(audio->fifo, (void **)frame->extended_data,
                                                 frame->nb_samples) != frame->nb_samples)
        return AVERROR(ENOMEM);
    return drain_audio(audio, output, !source);
}

static int compress_audio(AudioCompression *audio, AVFormatContext *output, AVPacket *packet)
{
    if (!audio->encoder) {
        if (!packet)
            return 0;
        packet->stream_index = audio->target->index;
        av_packet_rescale_ts(packet, audio->source->time_base, audio->target->time_base);
        packet->pos = -1;
        ++audio->packets;
        audio->packet_bytes += packet->size;
        return av_interleaved_write_frame(output, packet);
    }
    int err = avcodec_send_packet(audio->decoder, packet);
    if (err < 0)
        return err;
    while ((err = avcodec_receive_frame(audio->decoder, audio->decoded)) == 0) {
        if (audio->next_pts == AV_NOPTS_VALUE) {
            int64_t pts = audio->decoded->best_effort_timestamp;
            if (pts == AV_NOPTS_VALUE)
                pts = audio->source->start_time;
            audio->next_pts = pts == AV_NOPTS_VALUE ? 0 : av_rescale_q(pts, audio->source->time_base,
                                                                     audio->encoder->time_base);
        }
        err = convert_audio(audio, output, audio->decoded);
        av_frame_unref(audio->decoded);
        if (err < 0)
            return err;
    }
    if (err != AVERROR(EAGAIN) && err != AVERROR_EOF)
        return err;
    if (!packet && swr_is_initialized(audio->resampler)) {
        err = convert_audio(audio, output, NULL);
        if (err < 0)
            return err;
        return write_encoded(audio->encoder, output, audio->target, audio->packet, NULL,
                             &audio->packets, &audio->packet_bytes);
    }
    return 0;
}

static void free_audio(AudioCompression *audio)
{
    av_packet_free(&audio->packet);
    av_frame_free(&audio->decoded);
    av_frame_free(&audio->converted);
    av_frame_free(&audio->frame);
    avcodec_free_context(&audio->decoder);
    avcodec_free_context(&audio->encoder);
    av_audio_fifo_free(audio->fifo);
    swr_free(&audio->resampler);
}

int convert_voice(AVFormatContext *input, const char *path, int playback)
{
    const int stream = av_find_best_stream(input, AVMEDIA_TYPE_AUDIO, -1, -1, NULL, 0);
    if (stream < 0) {
        video_trace_error("voice-audio-track", stream);
        return 2;
    }
    AudioCompression audio = {0};
    audio.source = input->streams[stream];
    AVFormatContext *output = NULL;
    AVPacket *packet = NULL;
    int status = 2;
    int result = avformat_alloc_output_context2(&output, NULL, playback ? "wav" : "adts", path);
    if (result < 0 || (result = setup_audio(&audio, output, playback ? AV_CODEC_ID_PCM_S16LE : AV_CODEC_ID_AAC)) < 0 ||
        (result = avio_open(&output->pb, path, AVIO_FLAG_WRITE)) < 0 ||
        (result = avformat_write_header(output, NULL)) < 0 || !(packet = av_packet_alloc())) {
        video_trace_error("voice-setup", result < 0 ? result : AVERROR(ENOMEM));
        goto finish;
    }
    while ((result = av_read_frame(input, packet)) == 0) {
        const int error = packet->stream_index == stream ? compress_audio(&audio, output, packet) : 0;
        av_packet_unref(packet);
        if (error < 0) {
            video_trace_error("voice-convert", error);
            goto finish;
        }
    }
    if (result == AVERROR_EOF)
        result = compress_audio(&audio, output, NULL);
    if (result == 0 && audio.packets)
        result = av_write_trailer(output);
    else if (result == 0)
        result = AVERROR_INVALIDDATA;
    if (result == 0)
        status = 0;
    else
        video_trace_error("voice-finish", result);
finish:
    av_packet_free(&packet);
    free_audio(&audio);
    if (output) {
        if (avio_closep(&output->pb) < 0)
            status = 2;
        avformat_free_context(output);
    }
    return status;
}

static int compress_frames(VideoCompression *video, const AVPacket *packet)
{
    int64_t started = trace_clock();
    int err = avcodec_send_packet(video->decoder, packet);
    video->decode_us += trace_clock() - started;
    if (err < 0)
        return video_trace_error("send-packet-to-video-decoder", err);
    for (;;) {
        started = trace_clock();
        err = avcodec_receive_frame(video->decoder, video->decoded);
        video->decode_us += trace_clock() - started;
        if (err != 0)
            break;
        AVFrame *frame = video->decoded;
        if (++video->decoded_frames == 1) {
            VIDEO_TRACE("first-frame width=%d height=%d pixel_format=%d color_range=%d colorspace=%d\n",
                        frame->width, frame->height, frame->format, frame->color_range, frame->colorspace);
        }
        int64_t pts = frame->best_effort_timestamp;
        if (pts == AV_NOPTS_VALUE)
            return video_trace_error("missing-video-pts", AVERROR_INVALIDDATA);
        // Preserve timing against the audio even when video frames are dropped.
        pts = av_rescale_q(pts, video->decoder->pkt_timebase, video->encoder->time_base);
        if (video->first_pts == AV_NOPTS_VALUE)
            video->first_pts = pts;
        int64_t slot = video->limit_fps
            ? video_frame_slot(pts - video->first_pts, video->encoder->time_base, video->encoder->framerate) : 0;
        if (video->selected_frames && (pts <= video->last_pts || (video->limit_fps && slot <= video->last_slot))) {
            av_frame_unref(frame);
            continue;
        }
        video->last_slot = slot;
        ++video->selected_frames;
        started = trace_clock();
        video->scaler = sws_getCachedContext(video->scaler, frame->width, frame->height, frame->format,
            video->scaled->width, video->scaled->height, AV_PIX_FMT_YUV420P, SWS_BILINEAR, NULL, NULL, NULL);
        if (!video->scaler || av_frame_make_writable(video->scaled) < 0 ||
            sws_scale(video->scaler, (const uint8_t *const *)frame->data, frame->linesize, 0,
                frame->height, video->scaled->data, video->scaled->linesize) != video->scaled->height)
            return video_trace_error("scale-video-frame", AVERROR_INVALIDDATA);
        video->scale_us += trace_clock() - started;
        video->scaled->pts = video->last_pts = pts;
        video->scaled->duration = av_rescale_q(frame->duration, video->decoder->pkt_timebase,
                                              video->encoder->time_base);
        av_frame_unref(frame);
        started = trace_clock();
        err = write_encoded(video->encoder, video->output, video->video, video->encoded,
                            video->scaled, &video->frames, &video->packet_bytes);
        video->encode_mux_us += trace_clock() - started;
        if (err < 0)
            return err;
    }
    return err == AVERROR(EAGAIN) || err == AVERROR_EOF ? 0 : video_trace_error("receive-video-frame", err);
}

static int64_t processed_video(const VideoCompression *video)
{
    return video->first_pts == AV_NOPTS_VALUE ? 0 :
        av_rescale_q(video->last_pts - video->first_pts, video->encoder->time_base, AV_TIME_BASE_Q);
}

int compress_video(AVFormatContext *input, int video_index, const char *path, int fallback, int budget_ms)
{
    fputs("configure-compression\n", stderr);
    const AVStream *source = input->streams[video_index];
    const AVCodecParameters *parameters = source->codecpar;
    AudioCompression audio = { .next_pts = AV_NOPTS_VALUE };
    const int64_t duration = input->duration > 0 ? input->duration : source->duration > 0
        ? av_rescale_q(source->duration, source->time_base, AV_TIME_BASE_Q) : 0;
    const int64_t bytes = avio_size(input->pb);
    const AVRational fps = av_guess_frame_rate(input, (AVStream *)source, NULL);
    VIDEO_TRACE("source bytes=%lld container_bps=%lld duration_us=%lld video_codec=%s profile=%d level=%d width=%d height=%d fps=%d/%d time_base=%d/%d video_bps=%lld pixel_format=%d\n",
                (long long)bytes, (long long)input->bit_rate, (long long)duration,
                avcodec_get_name(parameters->codec_id), parameters->profile, parameters->level,
                parameters->width, parameters->height, fps.num, fps.den, source->time_base.num,
                source->time_base.den, (long long)parameters->bit_rate, parameters->format);
    for (unsigned i = 0; i < input->nb_streams; ++i) {
        if ((int)i == video_index)
            continue;
        const AVStream *track = input->streams[i];
        // Camera containers may include a separate timecode or other metadata track.
        if (track->codecpar->codec_type == AVMEDIA_TYPE_DATA ||
            (track->disposition & AV_DISPOSITION_ATTACHED_PIC))
            continue;
        if (audio.source || track->codecpar->codec_type != AVMEDIA_TYPE_AUDIO) {
            VIDEO_TRACE("rejected reason=%s track_index=%u media_type=%d codec=%s\n",
                        track->codecpar->codec_type == AVMEDIA_TYPE_AUDIO ? "multiple-audio-tracks" : "unsupported-track", i,
                        track->codecpar->codec_type, avcodec_get_name(track->codecpar->codec_id));
            return 5;
        }
        audio.source = track;
    }
    if (audio.source) {
        const AVCodecParameters *audio_params = audio.source->codecpar;
        VIDEO_TRACE("audio codec=%s action=%s sample_rate=%d channels=%d audio_bps=%lld\n",
                    avcodec_get_name(audio_params->codec_id), audio_params->codec_id == AV_CODEC_ID_AAC ? "copy" : "encode-aac",
                    audio_params->sample_rate, audio_params->ch_layout.nb_channels, (long long)audio_params->bit_rate);
    } else {
        VIDEO_TRACE("audio action=none\n");
    }
    if (parameters->width < 16 || parameters->height < 16) {
        VIDEO_TRACE("rejected reason=input-dimensions\n");
        return 5;
    }
    int high = video_high_quality();
    int64_t target_rate = high ? 1500000 : 950000;
    if (duration > 0) {
        int64_t audio_rate = !audio.source ? 0 : audio.source->codecpar->codec_id != AV_CODEC_ID_AAC ? 96000 :
            audio.source->codecpar->bit_rate > 0 ? audio.source->codecpar->bit_rate : 192000;
        int64_t budget = bytes > 0 ? FFMIN(76LL << 20, bytes - bytes / 4) : 76LL << 20;
        target_rate = av_clip64(av_rescale(budget * 8, AV_TIME_BASE, duration) - audio_rate, 160000, target_rate);
        target_rate = video_target_bitrate(duration, audio_rate, target_rate, 160000);
    }

    VideoCompression video = { .first_pts = AV_NOPTS_VALUE, .last_slot = -1 };
    AVPacket *packet = NULL;
    AVDictionary *options = NULL;
    int64_t read_us = 0, audio_us = 0;
    int status = 6;
    int result;
    const AVCodec *decoder = avcodec_find_decoder(parameters->codec_id);
    const AVCodec *encoder = avcodec_find_encoder_by_name(fallback ? "mpeg4" : "libopenh264");
    if (!decoder || !encoder) {
        VIDEO_TRACE("rejected reason=codec-unavailable decoder=%d encoder=%d\n", decoder != NULL, encoder != NULL);
        return 5;
    }
    video.decoder = avcodec_alloc_context3(decoder);
    video.encoder = avcodec_alloc_context3(encoder);
    if (!video.decoder || !video.encoder) {
        video_trace_error("allocate-video-contexts", AVERROR(ENOMEM));
        goto finish;
    }
    if ((result = avcodec_parameters_to_context(video.decoder, parameters)) < 0 ||
        (result = avformat_alloc_output_context2(&video.output, NULL, "mp4", path)) < 0) {
        video_trace_error("configure-video-contexts", result);
        goto finish;
    }
    video.decoder->thread_count = 1;
    video.decoder->skip_loop_filter = AVDISCARD_NONREF;
    video.decoder->max_pixels = 4096 * 4096;
    video.decoder->pkt_timebase = source->time_base;
    fputs("open-video-decoder\n", stderr);
    result = avcodec_open2(video.decoder, decoder, NULL);
    if (result < 0) {
        video_trace_error("open-video-decoder", result);
        goto finish;
    }

    double scale = FFMIN(1.0, FFMIN((high ? 854.0 : 640.0) / FFMAX(parameters->width, parameters->height),
                                   (high ? 480.0 : 360.0) / FFMIN(parameters->width, parameters->height)));
    video.encoder->width = (int)(parameters->width * scale) & ~1;
    video.encoder->height = (int)(parameters->height * scale) & ~1;
    if (video.encoder->width < 16 || video.encoder->height < 16) {
        VIDEO_TRACE("rejected reason=output-dimensions width=%d height=%d\n", video.encoder->width, video.encoder->height);
        goto finish;
    }
    video.limit_fps = !fps.num || fps.den <= 0 || av_cmp_q(fps, (AVRational){VIDEO_MAX_FRAME_RATE, 1}) > 0;
    video.encoder->framerate = video.limit_fps ? (AVRational){VIDEO_MAX_FRAME_RATE, 1} : fps;
    // MPEG-4 Part 2 requires a time base denominator no larger than 65535.
    video.encoder->time_base = fallback ? (AVRational){1, 60000} : source->time_base;
    video.encoder->bit_rate = target_rate;
    video.encoder->gop_size = FFMAX(1, (int)(2 * av_q2d(video.encoder->framerate)));
    video.encoder->thread_count = 1;
    video.encoder->pix_fmt = AV_PIX_FMT_YUV420P;
    video.encoder->sample_aspect_ratio = av_guess_sample_aspect_ratio(input, (AVStream *)source, NULL);
    video.encoder->flags |= AV_CODEC_FLAG_GLOBAL_HEADER;
    if (fallback) {
        video.encoder->profile = AV_PROFILE_MPEG4_SIMPLE;
    } else {
        video.encoder->profile = AV_PROFILE_H264_CONSTRAINED_BASELINE;
        video.encoder->rc_max_rate = target_rate;
        av_opt_set(video.encoder->priv_data, "rc_mode", "bitrate", 0);
        av_opt_set(video.encoder->priv_data, "allow_skip_frames", "0", 0);
    }
    VIDEO_TRACE("encoder name=%s decoder=%s width=%d height=%d fps=%d/%d target_bps=%lld max_bps=%lld gop=%d threads=%d\n",
                encoder->name, decoder->name, video.encoder->width, video.encoder->height, video.encoder->framerate.num,
                video.encoder->framerate.den, (long long)video.encoder->bit_rate, (long long)video.encoder->rc_max_rate,
                video.encoder->gop_size, video.encoder->thread_count);
    fputs("open-video-encoder\n", stderr);
    result = avcodec_open2(video.encoder, encoder, NULL);
    if (result < 0) {
        video_trace_error("open-video-encoder", result);
        goto finish;
    }

    video.video = avformat_new_stream(video.output, NULL);
    if (!video.video || (result = avcodec_parameters_from_context(video.video->codecpar, video.encoder)) < 0) {
        video_trace_error("create-output-video-track", video.video ? result : AVERROR(ENOMEM));
        goto finish;
    }
    video.video->time_base = source->time_base;
    const AVPacketSideData *rotation = av_packet_side_data_get(parameters->coded_side_data,
        parameters->nb_coded_side_data, AV_PKT_DATA_DISPLAYMATRIX);
    if (rotation) {
        AVCodecParameters *target = video.video->codecpar;
        AVPacketSideData *side = av_packet_side_data_new(&target->coded_side_data, &target->nb_coded_side_data,
            AV_PKT_DATA_DISPLAYMATRIX, rotation->size, 0);
        if (!side) {
            video_trace_error("copy-display-matrix", AVERROR(ENOMEM));
            goto finish;
        }
        memcpy(side->data, rotation->data, side->size);
    }
    fputs("configure-video-audio\n", stderr);
    if (audio.source && (result = setup_audio(&audio, video.output, AV_CODEC_ID_NONE)) < 0) {
        video_trace_error("configure-video-audio", result);
        goto finish;
    }
    packet = av_packet_alloc();
    video.encoded = av_packet_alloc();
    video.decoded = av_frame_alloc();
    video.scaled = av_frame_alloc();
    if (!packet || !video.encoded || !video.decoded || !video.scaled) {
        video_trace_error("allocate-video-frames", AVERROR(ENOMEM));
        goto finish;
    }
    video.scaled->format = AV_PIX_FMT_YUV420P;
    video.scaled->width = video.encoder->width;
    video.scaled->height = video.encoder->height;
    fputs("open-mp4-output\n", stderr);
    if ((result = av_frame_get_buffer(video.scaled, 32)) < 0 ||
        (result = avio_open(&video.output->pb, path, AVIO_FLAG_WRITE)) < 0) {
        video_trace_error("open-mp4-output", result);
        goto finish;
    }
    av_dict_set(&options, "movflags", "+faststart", 0);
    if ((result = avformat_write_header(video.output, &options)) < 0) {
        video_trace_error("write-mp4-header", result);
        goto finish;
    }

    fputs("compress-frames\n", stderr);
    const int64_t start = av_gettime_relative();
    int64_t next_report = start + 5 * AV_TIME_BASE;
    int64_t next_progress = start;
    const int report_progress = getenv("SIGNALBERRY_VIDEO_PROGRESS") != NULL && duration > 0;
    int estimate_pending = budget_ms > 0 && duration > 0;
    int64_t started = trace_clock();
    while ((result = av_read_frame(input, packet)) >= 0) {
        if (report_progress) {
            int64_t now = av_gettime_relative();
            if (now >= next_progress) {
                video_report_progress(processed_video(&video), duration);
                next_progress = now + AV_TIME_BASE / 2;
            }
        }
        read_us += trace_clock() - started;
        if (packet->stream_index == video_index) {
            result = compress_frames(&video, packet);
            if (result >= 0 && estimate_pending && video.frames) {
                int64_t elapsed = av_gettime_relative() - start;
                if (elapsed >= 4 * AV_TIME_BASE) {
                    estimate_pending = 0;
                    int64_t processed = processed_video(&video);
                    int64_t required = av_rescale(duration, elapsed, budget_ms * 1000LL);
                    int too_slow = processed < required;
                    VIDEO_TRACE("estimate decision=%s elapsed_us=%lld processed_us=%lld required_us=%lld estimated_total_us=%lld budget_ms=%d\n",
                                too_slow ? "stop" : "continue", (long long)elapsed, (long long)processed,
                                (long long)required, (long long)(processed > 0 ? av_rescale(duration, elapsed, processed) : -1),
                                budget_ms);
                    if (too_slow) {
                        fputs("slow-compression\n", stderr);
                        status = 7;
                        goto finish;
                    }
                }
            }
        } else if (audio.source && packet->stream_index == audio.source->index) {
            started = trace_clock();
            result = compress_audio(&audio, video.output, packet);
            audio_us += trace_clock() - started;
            if (result < 0)
                video_trace_error("process-audio-packet", result);
        }
        av_packet_unref(packet);
        if (result < 0)
            goto finish;
        int64_t output_bytes = avio_tell(video.output->pb);
        if (output_bytes > (90LL << 20)) {
            VIDEO_TRACE("rejected reason=output-size-limit bytes=%lld\n", (long long)output_bytes);
            goto finish;
        }
        started = trace_clock();
        if (started >= next_report) {
            VIDEO_TRACE("progress elapsed_us=%lld processed_us=%lld output_bytes=%lld decoded_frames=%u selected_frames=%u encoded_packets=%u audio_packets=%u demux_us=%lld decode_us=%lld scale_us=%lld encode_mux_us=%lld audio_mux_us=%lld\n",
                        (long long)(started - start), (long long)processed_video(&video), (long long)output_bytes,
                        video.decoded_frames, video.selected_frames, video.frames, audio.packets,
                        (long long)read_us, (long long)video.decode_us, (long long)video.scale_us,
                        (long long)video.encode_mux_us, (long long)audio_us);
            next_report = started + 5 * AV_TIME_BASE;
        }
    }
    if (result != AVERROR_EOF) {
        video_trace_error("read-input-packet", result);
        goto finish;
    }
    if (audio.source && ((result = compress_audio(&audio, video.output, NULL)) < 0 || !audio.packets)) {
        video_trace_error("flush-audio", result < 0 ? result : AVERROR_INVALIDDATA);
        goto finish;
    }
    if (compress_frames(&video, NULL) < 0 ||
        write_encoded(video.encoder, video.output, video.video, video.encoded, NULL, &video.frames, &video.packet_bytes) < 0)
        goto finish;
    if (!video.frames) {
        VIDEO_TRACE("rejected reason=no-encoded-video\n");
        goto finish;
    }
    fputs("write-mp4\n", stderr);
    started = trace_clock();
    result = av_write_trailer(video.output);
    if (result < 0)
        video_trace_error("write-mp4-trailer", result);
    else
        status = 0;
    VIDEO_TRACE("trailer elapsed_us=%lld\n", (long long)(trace_clock() - started));
finish:
    // The parent logs the actual file size. Fast-start can leave the muxer at the header.
    VIDEO_TRACE("result status=%d video_bytes=%lld audio_bytes=%lld processed_us=%lld decoded_frames=%u selected_frames=%u encoded_packets=%u audio_packets=%u demux_us=%lld decode_us=%lld scale_us=%lld encode_mux_us=%lld audio_mux_us=%lld\n",
                status, (long long)video.packet_bytes, (long long)audio.packet_bytes,
                (long long)processed_video(&video), video.decoded_frames, video.selected_frames, video.frames,
                audio.packets, (long long)read_us, (long long)video.decode_us, (long long)video.scale_us,
                (long long)video.encode_mux_us, (long long)audio_us);
    free_audio(&audio);
    av_packet_free(&packet);
    av_packet_free(&video.encoded);
    av_frame_free(&video.decoded);
    av_frame_free(&video.scaled);
    avcodec_free_context(&video.decoder);
    avcodec_free_context(&video.encoder);
    sws_freeContext(video.scaler);
    av_dict_free(&options);
    if (video.output) {
        if ((result = avio_closep(&video.output->pb)) < 0) {
            video_trace_error("close-mp4-output", result);
            status = 6;
        }
        avformat_free_context(video.output);
    }
    return status;
}
