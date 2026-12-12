#define _POSIX_C_SOURCE 200809L
#include <limits.h>
#include <string.h>
#include <time.h>

#include <libavcodec/bsf.h>
#include <libavformat/avformat.h>
#include <libavutil/time.h>

#include "video-openmax.h"
#include "video-encoding.h"
#include "video-trace.h"

/* Leave room to add and subtract stream timestamps even for a damaged file. */
static const int64_t timestamp_limit = INT64_MAX / 4;

typedef struct {
    AVFormatContext *input, *output;
    AVStream *source_video, *source_audio, *video, *audio;
    AVBSFContext *annexb;
    AVPacket *demuxed, *filtered, *encoded;
    unsigned char config[4096];
    size_t config_size;
    int64_t duration, first_pts, last_pts, frame_period, last_slot;
    int64_t first_encoded_pts, last_encoded_pts, submitted_max_gap, encoded_max_gap;
    unsigned input_frames, decoded_frames, submitted_frames, output_frames, audio_packets;
    int limit_fps;
    int sent_config, decoder_input_eos, decoder_output_eos, encoder_input_eos, encoder_output_eos;
} Transcode;

static int open_media(Transcode *job, const char *source, const char *target, int high)
{
    int result = avformat_open_input(&job->input, source, av_find_input_format("mov"), NULL);
    if (result < 0)
        return video_trace_error("open-mov", result);
    for (unsigned i = 0; i < job->input->nb_streams; ++i) {
        AVStream *stream = job->input->streams[i];
        if (stream->codecpar->codec_type == AVMEDIA_TYPE_VIDEO && !(stream->disposition & AV_DISPOSITION_ATTACHED_PIC)) {
            if (job->source_video || stream->codecpar->codec_id != AV_CODEC_ID_H264)
                return AVERROR(ENOSYS);
            job->source_video = stream;
        } else if (stream->codecpar->codec_type == AVMEDIA_TYPE_AUDIO) {
            if (job->source_audio || stream->codecpar->codec_id != AV_CODEC_ID_AAC)
                return AVERROR(ENOSYS);
            job->source_audio = stream;
        }
    }
    if (!job->source_video)
        return AVERROR(ENOSYS);
    AVCodecParameters *parameters = job->source_video->codecpar;
    int width = parameters->width, height = parameters->height;
    if (width < 128 || height < 96 || FFMAX(width, height) > (high ? 1920 : 1280) ||
        FFMIN(width, height) > (high ? 1080 : 720) || ((width | height) & 1) ||
        parameters->extradata_size < 7 || parameters->extradata[0] != 1 || parameters->extradata[1] > 100)
        return AVERROR(ENOSYS);

    AVRational fps = av_guess_frame_rate(job->input, job->source_video, NULL);
    if (fps.den <= 0 || fps.num < fps.den || av_cmp_q(fps, (AVRational){60, 1}) > 0)
        return AVERROR(ENOSYS);
    job->limit_fps = av_cmp_q(fps, (AVRational){VIDEO_MAX_FRAME_RATE, 1}) > 0;
    if (job->limit_fps)
        fps = (AVRational){VIDEO_MAX_FRAME_RATE, 1};
    job->frame_period = av_rescale_q(1, av_inv_q(fps), AV_TIME_BASE_Q);
    job->duration = job->source_video->duration == AV_NOPTS_VALUE ? job->input->duration :
        av_rescale_q(job->source_video->duration, job->source_video->time_base, AV_TIME_BASE_Q);
    if (job->duration > timestamp_limit)
        return AVERROR(ENOSYS);

    const AVBitStreamFilter *filter = av_bsf_get_by_name("h264_mp4toannexb");
    if (!filter)
        return AVERROR(ENOSYS);
    if ((result = av_bsf_alloc(filter, &job->annexb)) < 0 ||
        (result = avcodec_parameters_copy(job->annexb->par_in, parameters)) < 0)
        return result;
    job->annexb->time_base_in = job->source_video->time_base;
    if ((result = av_bsf_init(job->annexb)) < 0 || !job->annexb->par_out->extradata_size)
        return result < 0 ? result : AVERROR_INVALIDDATA;

    if ((result = avformat_alloc_output_context2(&job->output, NULL, "mp4", target)) < 0)
        return result;
    job->video = avformat_new_stream(job->output, NULL);
    if (!job->video)
        return AVERROR(ENOMEM);
    job->video->avg_frame_rate = fps;
    job->video->time_base = AV_TIME_BASE_Q;
    AVCodecParameters *out = job->video->codecpar;
    out->codec_type = AVMEDIA_TYPE_VIDEO;
    out->codec_id = AV_CODEC_ID_H264;
    out->width = width;
    out->height = height;
    out->sample_aspect_ratio = parameters->sample_aspect_ratio;
    out->color_range = parameters->color_range;
    out->color_primaries = parameters->color_primaries;
    out->color_trc = parameters->color_trc;
    out->color_space = parameters->color_space;
    job->video->sample_aspect_ratio = parameters->sample_aspect_ratio;
    const AVPacketSideData *rotation = av_packet_side_data_get(parameters->coded_side_data,
                                                               parameters->nb_coded_side_data, AV_PKT_DATA_DISPLAYMATRIX);
    if (rotation) {
        AVPacketSideData *side = av_packet_side_data_new(&out->coded_side_data, &out->nb_coded_side_data,
                                                        AV_PKT_DATA_DISPLAYMATRIX, rotation->size, 0);
        if (!side)
            return AVERROR(ENOMEM);
        memcpy(side->data, rotation->data, rotation->size);
    }
    if (job->source_audio) {
        job->audio = avformat_new_stream(job->output, NULL);
        if (!job->audio)
            return AVERROR(ENOMEM);
        if ((result = avcodec_parameters_copy(job->audio->codecpar, job->source_audio->codecpar)) < 0)
            return result;
        job->audio->codecpar->codec_tag = 0;
        job->audio->time_base = job->source_audio->time_base;
    }
    job->demuxed = av_packet_alloc();
    job->filtered = av_packet_alloc();
    job->encoded = av_packet_alloc();
    if (!job->demuxed || !job->filtered || !job->encoded)
        return AVERROR(ENOMEM);
    if ((result = avio_open(&job->output->pb, target, AVIO_FLAG_WRITE)) < 0)
        return result;
    AVDictionary *options = NULL;
    av_dict_set(&options, "movflags", "+faststart", 0);
    result = avformat_write_header(job->output, &options);
    av_dict_free(&options);
    return result;
}

static int feed_decoder(Transcode *job, VideoCodec *decoder, VideoBuffer *buffer)
{
    if (!job->sent_config) {
        job->sent_config = 1;
        return video_codec_submit(decoder, buffer, job->annexb->par_out->extradata,
                                  job->annexb->par_out->extradata_size, OMX_BUFFERFLAG_CODECCONFIG, 0);
    }
    for (;;) {
        AVPacket *packet = job->demuxed;
        int result = av_read_frame(job->input, packet);
        if (result == AVERROR_EOF) {
            job->decoder_input_eos = 1;
            return video_codec_submit(decoder, buffer, NULL, 0, OMX_BUFFERFLAG_EOS | OMX_BUFFERFLAG_ENDOFFRAME, 0);
        }
        if (result < 0) {
            video_trace_error("read-packet", result);
            return 0;
        }
        if (packet->stream_index == job->source_video->index) {
            if ((result = av_bsf_send_packet(job->annexb, packet)) < 0 ||
                (result = av_bsf_receive_packet(job->annexb, job->filtered)) < 0) {
                video_trace_error("avc-annexb", result);
                return 0;
            }
            AVPacket *filtered = job->filtered;
            if (filtered->pts == AV_NOPTS_VALUE)
                return 0;
            int64_t pts = av_rescale_q(filtered->pts, job->annexb->time_base_out, AV_TIME_BASE_Q);
            if (pts < -timestamp_limit || pts > timestamp_limit)
                return 0;
            OMX_U32 flags = OMX_BUFFERFLAG_ENDOFFRAME;
            if (!job->input_frames++)
                flags |= OMX_BUFFERFLAG_STARTTIME;
            int ok = video_codec_submit(decoder, buffer, filtered->data, filtered->size, flags, pts);
            av_packet_unref(filtered);
            return ok;
        }
        if (job->audio && packet->stream_index == job->source_audio->index) {
            packet->stream_index = job->audio->index;
            av_packet_rescale_ts(packet, job->source_audio->time_base, job->audio->time_base);
            if ((result = av_interleaved_write_frame(job->output, packet)) < 0) {
                video_trace_error("write-aac", result);
                return 0;
            }
            ++job->audio_packets;
        }
        av_packet_unref(packet);
    }
}

static unsigned align_to(unsigned size, unsigned multiple)
{
    return (size + multiple - 1) / multiple * multiple;
}

static size_t frame_layout(Transcode *job, VideoCodec *decoder, VideoCodec *encoder, OMX_BUFFERHEADERTYPE *frame)
{
    unsigned width = job->video->codecpar->width, height = job->video->codecpar->height;
    const OMX_VIDEO_PORTDEFINITIONTYPE *from = &decoder->ports[OMX_VIDEO_OUTPUT].format.video;
    const OMX_VIDEO_PORTDEFINITIONTYPE *to = &encoder->ports[OMX_VIDEO_INPUT].format.video;
    unsigned pitch = align_to(width, 128), rows = align_to(height, 32);
    size_t bytes = align_to(pitch * rows, 8192) + pitch * align_to(height / 2, 32);
    if (job->decoded_frames == 1)
        VIDEO_TRACE("openmax-first-frame width=%u height=%u pitch=%u rows=%u bytes=%u decoder_filled=%lu decoder_alloc=%lu offset=%lu\n",
                    width, height, pitch, rows, (unsigned)bytes, (unsigned long)frame->nFilledLen,
                    (unsigned long)frame->nAllocLen, (unsigned long)frame->nOffset);
    if (from->eColorFormat != OMX_QCOM_TILED_NV12 || to->eColorFormat != OMX_QCOM_TILED_NV12 ||
        from->nFrameWidth != width || from->nFrameHeight != height ||
        to->nFrameWidth != width || to->nFrameHeight != height ||
        (from->nStride > 0 && align_to(from->nStride, 128) != pitch) ||
        (from->nSliceHeight && align_to(from->nSliceHeight, 32) != rows) ||
        (to->nStride > 0 && align_to(to->nStride, 128) != pitch) ||
        (to->nSliceHeight && align_to(to->nSliceHeight, 32) != rows) ||
        bytes > frame->nAllocLen - frame->nOffset) {
        video_trace_error("tiled-layout", AVERROR_INVALIDDATA);
        return 0;
    }
    return bytes;
}

static int transfer_frame(Transcode *job, VideoCodec *decoder, VideoCodec *encoder, VideoBuffer *input, VideoBuffer *output)
{
    OMX_BUFFERHEADERTYPE *frame = output->header;
    int used = 0;
    if (frame->nFlags & OMX_BUFFERFLAG_DATACORRUPT)
        return 0;
    if (frame->nFilledLen) {
        int64_t pts = frame->nTimeStamp;
        if (pts < -timestamp_limit || pts > timestamp_limit)
            return 0;
        if (!job->decoded_frames++)
            job->first_pts = pts;
        int64_t slot = job->limit_fps
            ? video_frame_slot(pts - job->first_pts, AV_TIME_BASE_Q, job->video->avg_frame_rate) : 0;
        if (!job->submitted_frames || (pts > job->last_pts && (!job->limit_fps || slot > job->last_slot))) {
            size_t bytes = frame_layout(job, decoder, encoder, frame);
            if (!bytes || !video_codec_submit(encoder, input, frame->pBuffer + frame->nOffset, bytes,
                                               OMX_BUFFERFLAG_ENDOFFRAME, pts))
                return 0;
            if (job->submitted_frames)
                job->submitted_max_gap = FFMAX(job->submitted_max_gap, pts - job->last_pts);
            ++job->submitted_frames;
            job->last_slot = slot;
            job->last_pts = pts;
            used = 1;
        }
    }
    if (frame->nFlags & OMX_BUFFERFLAG_EOS)
        job->decoder_output_eos = 1;
    video_codec_release(decoder, output);
    if (!used)
        video_codec_release(encoder, input);
    return 1;
}

static int write_pending(Transcode *job, int64_t end)
{
    AVPacket *packet = job->encoded;
    if (!packet->size)
        return 0;
    if (end <= packet->pts)
        return video_trace_error("encoded-timing", AVERROR_INVALIDDATA);
    packet->duration = end - packet->pts;
    packet->stream_index = job->video->index;
    av_packet_rescale_ts(packet, AV_TIME_BASE_Q, job->video->time_base);
    int result = av_interleaved_write_frame(job->output, packet);
    return result < 0 ? video_trace_error("write-h264", result) : 0;
}

static int write_encoded(Transcode *job, const OMX_BUFFERHEADERTYPE *header)
{
    if (header->nFlags & OMX_BUFFERFLAG_EOS)
        job->encoder_output_eos = 1;
    if (header->nFlags & OMX_BUFFERFLAG_DATACORRUPT)
        return 0;
    if (!header->nFilledLen)
        return 1;
    const uint8_t *bytes = header->pBuffer + header->nOffset;
    if (header->nFlags & OMX_BUFFERFLAG_CODECCONFIG) {
        if (job->output_frames || header->nFilledLen > sizeof(job->config) - job->config_size)
            return 0;
        memcpy(job->config + job->config_size, bytes, header->nFilledLen);
        job->config_size += header->nFilledLen;
        return 1;
    }
    if (!(header->nFlags & OMX_BUFFERFLAG_ENDOFFRAME) || (!job->output_frames &&
        (!job->config_size || !(header->nFlags & OMX_BUFFERFLAG_SYNCFRAME))))
        return 0;
    int64_t pts = header->nTimeStamp;
    if (pts < -timestamp_limit || pts > timestamp_limit)
        return 0;
    if (!job->output_frames) {
        if (pts < job->first_pts)
            return 0;
        job->first_encoded_pts = pts;
    } else {
        if (pts <= job->last_encoded_pts || write_pending(job, pts) < 0)
            return 0;
        job->encoded_max_gap = FFMAX(job->encoded_max_gap, pts - job->last_encoded_pts);
    }
    job->last_encoded_pts = pts;

    AVPacket *packet = job->encoded;
    if (header->nFilledLen > INT_MAX - job->config_size ||
        av_new_packet(packet, header->nFilledLen + job->config_size) < 0)
        return 0;
    memcpy(packet->data, job->config, job->config_size);
    memcpy(packet->data + job->config_size, bytes, header->nFilledLen);
    job->config_size = 0;
    // Cover any skipped opening frames with the first picture.
    packet->pts = packet->dts = job->output_frames ? pts : job->first_pts;
    packet->flags = header->nFlags & OMX_BUFFERFLAG_SYNCFRAME ? AV_PKT_FLAG_KEY : 0;
    ++job->output_frames;
    return 1;
}

static int finish_video(Transcode *job)
{
    if (!job->output_frames || job->output_frames > job->submitted_frames ||
        job->decoded_frames + 2 < job->input_frames || (job->audio && !job->audio_packets)) {
        VIDEO_TRACE("openmax-finalize decision=reject reason=incomplete-tracks\n");
        return AVERROR_INVALIDDATA;
    }
    // Some encoders skip a few frames around startup or EOS. A sustained
    // loss of frames would undo the requested frame rate.
    if (100ULL * job->output_frames + 500 < 95ULL * job->submitted_frames) {
        VIDEO_TRACE("openmax-finalize decision=reject reason=excessive-frame-loss\n");
        return AVERROR_INVALIDDATA;
    }

    int64_t end = job->last_pts + job->frame_period;
    if (job->duration > 0 && job->first_pts + job->duration > job->last_pts &&
        job->first_pts + job->duration - job->last_pts <= 2 * job->frame_period)
        end = job->first_pts + job->duration;

    // Small encoder skips are represented by the duration of the previous
    // picture. Require the stream to cover both ends and preserve source gaps.
    int64_t tolerance = FFMAX(AV_TIME_BASE / 2, 2 * job->frame_period);
    int64_t lead = job->first_encoded_pts - job->first_pts;
    int64_t tail = end - job->last_encoded_pts;
    int covers_source = lead >= 0 && lead <= tolerance && tail > 0 && tail <= tolerance + job->frame_period &&
        job->encoded_max_gap <= FFMAX(job->submitted_max_gap, job->frame_period) + tolerance;
    VIDEO_TRACE("openmax-finalize decision=%s reason=%s skipped=%u lead_us=%lld tail_us=%lld input_max_gap_us=%lld output_max_gap_us=%lld duration_us=%lld\n",
                covers_source ? "write" : "reject", covers_source ? "timeline-covered" : "incomplete-timeline",
                job->submitted_frames - job->output_frames, (long long)lead, (long long)tail,
                (long long)job->submitted_max_gap, (long long)job->encoded_max_gap, (long long)(end - job->first_pts));
    if (!covers_source)
        return AVERROR_INVALIDDATA;

    int result = write_pending(job, end);
    if (result == 0)
        result = av_write_trailer(job->output);
    if (result < 0)
        video_trace_error("finalize-openmax-mp4", result);
    return result;
}

static int run_codecs(Transcode *job, VideoCodec *decoder, VideoCodec *encoder, int budget_ms, int64_t start)
{
    int64_t last_progress = av_gettime_relative(), next_report = start + 4 * AV_TIME_BASE;
    int64_t next_progress = start;
    const int report_progress = getenv("SIGNALBERRY_VIDEO_PROGRESS") != NULL && job->duration > 0;
    while (!job->encoder_output_eos) {
        int progressed = 0;
        if (!video_codec_healthy(decoder) || !video_codec_healthy(encoder) ||
            (!job->decoder_output_eos && (!video_codec_refresh_output(decoder) || !video_codec_fill(decoder))) ||
            !video_codec_fill(encoder))
            return 0;

        VideoBuffer *encoded = video_codec_output(encoder);
        if (encoded) {
            if (!write_encoded(job, encoded->header)) {
                video_trace_error("encoded-packet", AVERROR_INVALIDDATA);
                return 0;
            }
            progressed = encoded->header->nFilledLen || job->encoder_output_eos;
            video_codec_release(encoder, encoded);
        }
        VideoBuffer *slot = job->encoder_input_eos ? NULL : video_codec_input(encoder);
        if (slot) {
            VideoBuffer *decoded = job->decoder_output_eos ? NULL : video_codec_output(decoder);
            if (decoded) {
                progressed |= decoded->header->nFilledLen || (decoded->header->nFlags & OMX_BUFFERFLAG_EOS);
                if (!transfer_frame(job, decoder, encoder, slot, decoded))
                    return 0;
            } else if (job->decoder_output_eos) {
                if (!video_codec_submit(encoder, slot, NULL, 0, OMX_BUFFERFLAG_EOS | OMX_BUFFERFLAG_ENDOFFRAME,
                                        job->last_pts + job->frame_period))
                    return 0;
                job->encoder_input_eos = progressed = 1;
            } else {
                video_codec_release(encoder, slot);
            }
        }
        slot = job->decoder_input_eos ? NULL : video_codec_input(decoder);
        if (slot) {
            if (!feed_decoder(job, decoder, slot))
                return 0;
            progressed = 1;
        }

        int64_t now = av_gettime_relative();
        if (report_progress && now >= next_progress) {
            video_report_progress(job->output_frames ? job->last_encoded_pts - job->first_pts : 0, job->duration);
            next_progress = now + AV_TIME_BASE / 2;
        }
        if (now >= next_report) {
            int64_t processed = job->last_pts - job->first_pts;
            VIDEO_TRACE("openmax-progress elapsed_us=%lld processed_us=%lld input=%u decoded=%u submitted=%u output=%u audio=%u\n",
                        (long long)(now - start), (long long)processed, job->input_frames, job->decoded_frames,
                        job->submitted_frames, job->output_frames, job->audio_packets);
            // Allow the driver to warm up before predicting whether the full clip fits.
            if (budget_ms && job->duration > 0 && processed > 0 && now - start >= 8 * AV_TIME_BASE) {
                int64_t estimate = av_rescale(now - start, job->duration, processed);
                if (estimate > (int64_t)budget_ms * 1000 * 115 / 100) {
                    VIDEO_TRACE("openmax-estimate decision=stop estimated_us=%lld budget_ms=%d\n", (long long)estimate, budget_ms);
                    return 0;
                }
            }
            next_report = now + 4 * AV_TIME_BASE;
        }
        if (progressed)
            last_progress = now;
        else if (now - last_progress > 4 * AV_TIME_BASE) {
            video_trace_error("codec-stalled", AVERROR(ETIMEDOUT));
            return 0;
        } else
            av_usleep(2000);
    }
    return 1;
}

int transcode_openmax(GetHandleFn get, FreeHandleFn release, const char *source, const char *target, int budget_ms)
{
    static VideoCodec decoder, encoder;
    Transcode job = {0};
    int64_t start = av_gettime_relative();
    av_log_set_level(AV_LOG_QUIET);
    av_max_alloc(32 << 20);
    int status = 3;
    int high = video_high_quality();
    int result = open_media(&job, source, target, high);
    if (result < 0) {
        video_trace_error("prepare-openmax-mp4", result);
        goto done;
    }
    const AVCodecParameters *video = job.video->codecpar;
    AVRational src_fps = av_guess_frame_rate(job.input, job.source_video, NULL);
    AVRational dst_fps = job.video->avg_frame_rate;
    int64_t rate = av_rescale(high ? 3500000 : 2000000, video->width * video->height, 1280 * 720);
    int64_t audio_rate = job.source_audio ? job.source_audio->codecpar->bit_rate : 0;
    if (job.source_audio && audio_rate <= 0)
        audio_rate = 192000;
    int bitrate = video_target_bitrate(job.duration, audio_rate, av_clip64(rate, 300000, high ? 5000000 : 2000000), 160000);
    VIDEO_TRACE("openmax-transcode quality=%s width=%d height=%d input_fps=%d/%d output_fps=%d/%d bitrate=%d duration_us=%lld audio=%d budget_ms=%d\n",
                high ? "high" : "standard", video->width, video->height, src_fps.num, src_fps.den, dst_fps.num,
                dst_fps.den, bitrate, (long long)job.duration, job.audio != NULL, budget_ms);
    status = 4; // The caller skips OMX_Deinit if a driver is still using buffers.
    int decoder_open = video_codec_open(&decoder, get, video->width, video->height, av_rescale(65536, src_fps.num, src_fps.den), 0);
    int encoder_open = decoder_open && video_codec_open(&encoder, get, video->width, video->height,
                                                         av_rescale(65536, dst_fps.num, dst_fps.den), bitrate);
    int encoded = encoder_open && run_codecs(&job, &decoder, &encoder, budget_ms, start);
    VIDEO_TRACE("openmax-result encoded=%d input=%u decoded=%u submitted=%u output=%u audio=%u eos=%d elapsed_us=%lld\n",
                encoded, job.input_frames, job.decoded_frames, job.submitted_frames, job.output_frames,
                job.audio_packets, job.encoder_output_eos, (long long)(av_gettime_relative() - start));
    int stopped_encoder = encoder_open && video_codec_stop(&encoder, release);
    int stopped_decoder = decoder_open && video_codec_stop(&decoder, release);
    if (!stopped_encoder || !stopped_decoder)
        goto done;
    status = 3;
    if (encoded && finish_video(&job) == 0)
        status = 0;

done:
    av_packet_free(&job.demuxed);
    av_packet_free(&job.filtered);
    av_packet_free(&job.encoded);
    av_bsf_free(&job.annexb);
    avformat_close_input(&job.input);
    if (job.output) {
        if ((result = avio_closep(&job.output->pb)) < 0 && status == 0) {
            video_trace_error("close-openmax-mp4", result);
            status = 3;
        }
        avformat_free_context(job.output);
    }
    return status;
}
