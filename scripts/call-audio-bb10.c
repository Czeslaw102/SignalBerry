/* BB10 voice routing and PCM setup adapted from HyperBerry's CallAudio.cpp
 * by Andrea Faggin (GPL-3.0). The private pipes carry length-prefixed Opus. */
#include <audio/audio_manager_device.h>
#include <audio/audio_manager_routing.h>
#include <sys/asoundlib.h>
#include <opus.h>
#include <errno.h>
#include <math.h>
#include <mm/renderer.h>
#include <mm/renderer/events.h>
#include <poll.h>
#include <pthread.h>
#include <stdint.h>
#include <signal.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/stat.h>
#include <time.h>
#include <unistd.h>
#include "call-microphone.h"

enum { SampleRate = MicSampleRate, FrameSamples = 3 * MicBlock, MaxSamples = 1920, MaxOpus = 1275,
       RequestedFragment = 1024, MaxFragment = 8192, SpeakerOff = 0xff00, SpeakerOn = 0xff01,
       MicrophoneControl = 0xff10,
       PlaybackPrime = SampleRate * 2 * 120 / 1000, PlaybackLimit = SampleRate * 2 * 240 / 1000 };

typedef struct {
    snd_pcm_t *pcm;
    unsigned int handle;
    int channel;
    int fragment;
    int stopping;
    unsigned microphone;
} Device;

typedef struct {
    uint64_t count, total_us, max_us;
} AudioTiming;

typedef struct {
    AudioTiming pcm, codec, cpu, pipe, dsp, dsp_cpu;
    uint64_t from_us, frames, plc, decoded_errors, pcm_errors;
    uint64_t underruns, trimmed_bytes;
    MicrophoneMetrics mic;
    unsigned effects, requested_effects, decoded_min, decoded_max;
} AudioQuality;

static int diagnostics;

static uint64_t audio_clock_us(clockid_t source) {
    struct timespec time;
    if (clock_gettime(source, &time) != 0) return 0;
    return (uint64_t)time.tv_sec * 1000000 + (uint64_t)time.tv_nsec / 1000;
}

static void observe_timing(AudioTiming *timing, clockid_t source, uint64_t started) {
    if (!started) return;
    uint64_t now = audio_clock_us(source);
    if (now < started) return;
    uint64_t elapsed = now - started;
    timing->count++;
    timing->total_us += elapsed;
    if (elapsed > timing->max_us) timing->max_us = elapsed;
}

static uint64_t mean_us(AudioTiming timing) {
    return timing.count ? timing.total_us / timing.count : 0;
}

static double rms_dbfs(const MicrophoneLevel *level) {
    if (!level->samples || !level->squares) return -96.0;
    return 10.0 * log10((double)level->squares / ((double)level->samples * 32768.0 * 32768.0));
}

static double gain_db(double gain_q15) {
    return gain_q15 > 0 ? 20.0 * log10(gain_q15 / 32768.0) : 0.0;
}

static void report_microphone(const AudioQuality *stats, const char *reason, uint64_t window_ms) {
    const MicrophoneMetrics *mic = &stats->mic;
    if (!mic->raw.samples) return;
    const MicrophoneLevel *output = mic->output.samples ? &mic->output : &mic->raw;
    const MicrophoneLevel *filtered = !(stats->effects & MicDenoise) ? &mic->raw :
        mic->filtered.samples ? &mic->filtered : output;
    fprintf(stderr, "capture microphone quality reason=%s window_ms=%llu requested=%u applied=%u samples=%llu "
        "raw_dbfs=%.1f denoised_dbfs=%.1f output_dbfs=%.1f raw_peak=%u denoised_peak=%u output_peak=%u "
        "raw_clipped=%llu output_clipped=%llu boost_blocks=%u limited_blocks=%u "
        "gain_min_db=%.1f gain_avg_db=%.1f gain_max_db=%.1f dsp_wall_us_avg=%llu dsp_wall_us_max=%llu "
        "dsp_cpu_us_avg=%llu dsp_cpu_us_max=%llu\n",
        reason, (unsigned long long)window_ms, stats->requested_effects, stats->effects,
        (unsigned long long)mic->raw.samples, rms_dbfs(&mic->raw), rms_dbfs(filtered), rms_dbfs(output),
        mic->raw.peak, filtered->peak, output->peak, (unsigned long long)mic->raw.clipped,
        (unsigned long long)output->clipped, mic->blocks, mic->limited_blocks, gain_db(mic->min_gain_q15),
        gain_db(mic->blocks ? (double)mic->total_gain_q15 / mic->blocks : 0.0), gain_db(mic->max_gain_q15),
        (unsigned long long)mean_us(stats->dsp), (unsigned long long)stats->dsp.max_us,
        (unsigned long long)mean_us(stats->dsp_cpu), (unsigned long long)stats->dsp_cpu.max_us);
}

static void report_quality(AudioQuality *stats, const char *direction, const char *reason) {
    uint64_t now = audio_clock_us(CLOCK_MONOTONIC);
    if (!stats->from_us || now < stats->from_us || (!reason && now - stats->from_us < 2000000)) return;
    uint64_t window_ms = (now - stats->from_us) / 1000;
    report_microphone(stats, reason ? reason : "interval", window_ms);
    fprintf(stderr, "%s quality window_ms=%llu frames=%llu plc=%llu decoder_errors=%llu pcm_errors=%llu "
        "underruns=%llu trimmed_bytes=%llu "
        "pcm_us_avg=%llu pcm_us_max=%llu codec_us_avg=%llu codec_us_max=%llu "
        "codec_cpu_samples=%llu codec_cpu_us_avg=%llu codec_cpu_us_max=%llu pipe_us_max=%llu dsp_us_avg=%llu dsp_us_max=%llu "
        "decoded_min_ms=%.1f decoded_max_ms=%.1f mic_samples=%llu mic_rms_dbfs=%.1f mic_peak=%u mic_clipped=%llu\n",
        direction, (unsigned long long)((now - stats->from_us) / 1000),
        (unsigned long long)stats->frames, (unsigned long long)stats->plc,
        (unsigned long long)stats->decoded_errors, (unsigned long long)stats->pcm_errors,
        (unsigned long long)stats->underruns, (unsigned long long)stats->trimmed_bytes,
        (unsigned long long)mean_us(stats->pcm), (unsigned long long)stats->pcm.max_us,
        (unsigned long long)mean_us(stats->codec), (unsigned long long)stats->codec.max_us,
        (unsigned long long)stats->cpu.count, (unsigned long long)mean_us(stats->cpu), (unsigned long long)stats->cpu.max_us,
        (unsigned long long)stats->pipe.max_us,
        (unsigned long long)mean_us(stats->dsp), (unsigned long long)stats->dsp.max_us,
        stats->decoded_min * 1000.0 / SampleRate, stats->decoded_max * 1000.0 / SampleRate,
        (unsigned long long)stats->mic.raw.samples, rms_dbfs(&stats->mic.raw), stats->mic.raw.peak,
        (unsigned long long)stats->mic.raw.clipped);
    unsigned requested = stats->requested_effects, applied = stats->effects;
    memset(stats, 0, sizeof(*stats));
    stats->from_us = now;
    stats->requested_effects = requested;
    stats->effects = applied;
}

static int read_all(int fd, void *data, size_t length) {
    unsigned char *buffer = data;
    while (length > 0) {
        ssize_t count = read(fd, buffer, length);
        if (count < 0 && errno == EINTR) continue;
        if (count <= 0) return 0;
        buffer += count;
        length -= (size_t)count;
    }
    return 1;
}

static int write_all(int fd, const void *data, size_t length) {
    const unsigned char *buffer = data;
    while (length > 0) {
        ssize_t count = write(fd, buffer, length);
        if (count < 0 && errno == EINTR) continue;
        if (count <= 0) return 0;
        buffer += count;
        length -= (size_t)count;
    }
    return 1;
}

static void route(Device *device, int speaker) {
    int rc = audio_manager_set_handle_type(device->handle, AUDIO_TYPE_VOICE,
        speaker ? AUDIO_DEVICE_SPEAKER : AUDIO_DEVICE_DEFAULT, AUDIO_DEVICE_DEFAULT);
    if (rc != 0) fprintf(stderr, "route rc=%d\n", rc);
}

static void close_device(Device *device) {
    int flush_rc = 0, close_rc = 0, handle_rc = 0;
    if (device->pcm) {
        if (device->fragment > 0)
            flush_rc = snd_pcm_plugin_flush(device->pcm, device->channel);
        close_rc = snd_pcm_close(device->pcm);
    }
    if (device->handle) handle_rc = audio_manager_free_handle(device->handle);
    if (diagnostics && (device->pcm || device->handle))
        fprintf(stderr, "audio shutdown device=%s flush_rc=%d close_rc=%d handle_rc=%d\n",
            device->channel == SND_PCM_CHANNEL_CAPTURE ? "capture" : "playback",
            flush_rc, close_rc, handle_rc);
    device->pcm = NULL;
    device->handle = 0;
    device->fragment = 0;
}

static int open_device(Device *device, int capture) {
    const char *direction = capture ? "capture" : "playback";
    int mode = capture ? SND_PCM_OPEN_CAPTURE : SND_PCM_OPEN_PLAYBACK;
    char voice[] = "voice", preferred[] = "pcmPreferred";
    int rc = audio_manager_snd_pcm_open_name(AUDIO_TYPE_VOICE, &device->pcm, &device->handle, voice, mode);
    if (rc != 0) {
        fprintf(stderr, "%s voice open rc=%d\n", direction, rc);
        rc = audio_manager_snd_pcm_open_name(AUDIO_TYPE_VOICE, &device->pcm, &device->handle, preferred, mode);
    }
    if (rc != 0) {
        fprintf(stderr, "%s preferred open rc=%d\n", direction, rc);
        return 0;
    }
    device->channel = capture ? SND_PCM_CHANNEL_CAPTURE : SND_PCM_CHANNEL_PLAYBACK;
    snd_pcm_channel_params_t params;
    memset(&params, 0, sizeof(params));
    params.channel = device->channel;
    params.mode = SND_PCM_MODE_BLOCK;
    params.start_mode = SND_PCM_START_DATA;
    params.stop_mode = SND_PCM_STOP_STOP;
    params.format.interleave = 1;
    params.format.format = SND_PCM_SFMT_S16_LE;
    params.format.rate = SampleRate;
    params.format.voices = 1;
    params.buf.block.frag_size = RequestedFragment;
    params.buf.block.frags_min = 1;
    params.buf.block.frags_max = 8;
    rc = snd_pcm_plugin_params(device->pcm, &params);
    if (rc != 0) {
        fprintf(stderr, "%s params rc=%d why=%u\n", direction, rc, params.why_failed);
        return 0;
    }
    snd_pcm_channel_setup_t setup;
    memset(&setup, 0, sizeof(setup));
    setup.channel = device->channel;
    rc = snd_pcm_plugin_setup(device->pcm, &setup);
    if (rc != 0 || setup.buf.block.frag_size <= 0 || setup.buf.block.frag_size > MaxFragment ||
        setup.format.rate != SampleRate || setup.format.voices != 1 || setup.buf.block.frag_size % 2) {
        fprintf(stderr, "%s setup rc=%d rate=%d voices=%d fragment=%d\n", direction, rc,
            setup.format.rate, setup.format.voices, setup.buf.block.frag_size);
        return 0;
    }
    device->fragment = setup.buf.block.frag_size;
    rc = snd_pcm_plugin_prepare(device->pcm, device->channel);
    if (rc != 0) {
        fprintf(stderr, "%s prepare rc=%d\n", direction, rc);
        return 0;
    }
    route(device, 0);
    fprintf(stderr, "%s ready rate=%d fragment=%d\n", direction, SampleRate, device->fragment);
    return 1;
}

static void *capture_audio(void *arg) {
    Device *device = arg;
    int error = 0;
    int result = 0;
    OpusEncoder *codec = opus_encoder_create(SampleRate, 1, OPUS_APPLICATION_VOIP, &error);
    if (!codec) {
        fprintf(stderr, "opus encoder rc=%d\n", error);
        close(STDOUT_FILENO);
        return (void *)(intptr_t)3;
    }
    opus_encoder_ctl(codec, OPUS_SET_BITRATE(24000));
    opus_encoder_ctl(codec, OPUS_SET_VBR(0));
    opus_encoder_ctl(codec, OPUS_SET_COMPLEXITY(4));
    opus_encoder_ctl(codec, OPUS_SET_SIGNAL(OPUS_SIGNAL_VOICE));
    opus_int16 samples[MaxFragment / 2 + FrameSamples];
    unsigned char packet[2 + MaxOpus];
    size_t pending = 0;
    int faults = 0;
    AudioQuality stats = {0};
    MicrophoneProcessor mic = {0};
    unsigned configured = 0xff;
    if (diagnostics) stats.from_us = audio_clock_us(CLOCK_MONOTONIC);
    struct pollfd source = {snd_pcm_file_descriptor(device->pcm, device->channel), POLLIN, 0};
    while (!__atomic_load_n(&device->stopping, __ATOMIC_RELAXED)) {
        uint64_t start = diagnostics ? audio_clock_us(CLOCK_MONOTONIC) : 0;
        errno = 0;
        ssize_t got = snd_pcm_plugin_read(device->pcm, (unsigned char *)samples + pending, device->fragment);
        if (diagnostics) observe_timing(&stats.pcm, CLOCK_MONOTONIC, start);
        if (got <= 0 && (errno == EAGAIN || errno == EWOULDBLOCK || got == -EAGAIN || got == -EWOULDBLOCK ||
                (got == 0 && errno == 0))) {
            // Capture is nonblocking so stopping a call can always join this thread.
            poll(&source, 1, 40);
            continue;
        }
        if (got < 0 || (got == 0 && errno != 0)) {
            stats.pcm_errors++;
            if (!faults) fprintf(stderr, "capture short=%d errno=%d\n", (int)got, errno);
            if (++faults >= 20 || snd_pcm_plugin_prepare(device->pcm, device->channel) != 0) {
                fprintf(stderr, "capture stopped\n");
                result = 4;
                break;
            }
        } else {
            faults = 0;
        }
        if (got > 0) pending += (size_t)got & ~(size_t)1;
        while (pending >= FrameSamples * 2) {
            const unsigned effects = __atomic_load_n(&device->microphone, __ATOMIC_RELAXED);
            if (effects != configured) {
                if (diagnostics && configured != 0xff) report_quality(&stats, "capture", "setting_change");
                uint64_t started = diagnostics ? audio_clock_us(CLOCK_MONOTONIC) : 0;
                microphone_set_effects(&mic, effects);
                configured = effects;
                stats.requested_effects = effects;
                stats.effects = mic.effects;
                if (diagnostics || mic.effects != effects)
                    fprintf(stderr, "capture microphone requested=%u applied=%u denoise=%u boost=%u setup_us=%llu\n",
                        effects, mic.effects, !!(mic.effects & MicDenoise), !!(mic.effects & MicBoost),
                        (unsigned long long)(started ? audio_clock_us(CLOCK_MONOTONIC) - started : 0));
            }
            if (mic.effects || diagnostics) {
                start = diagnostics && mic.effects ? audio_clock_us(CLOCK_MONOTONIC) : 0;
                uint64_t dsp_cpu = diagnostics && mic.effects ? audio_clock_us(CLOCK_THREAD_CPUTIME_ID) : 0;
                microphone_process(&mic, samples, FrameSamples, diagnostics ? &stats.mic : NULL);
                observe_timing(&stats.dsp, CLOCK_MONOTONIC, start);
                observe_timing(&stats.dsp_cpu, CLOCK_THREAD_CPUTIME_ID, dsp_cpu);
            }
            uint64_t cpu_start = diagnostics ? audio_clock_us(CLOCK_THREAD_CPUTIME_ID) : 0;
            start = diagnostics ? audio_clock_us(CLOCK_MONOTONIC) : 0;
            int size = opus_encode(codec, samples, FrameSamples, packet + 2, MaxOpus);
            if (diagnostics) {
                observe_timing(&stats.codec, CLOCK_MONOTONIC, start);
                observe_timing(&stats.cpu, CLOCK_THREAD_CPUTIME_ID, cpu_start);
                stats.frames++;
            }
            if (size < 0) {
                fprintf(stderr, "opus encode rc=%d\n", size);
                result = 5;
                goto done;
            }
            packet[0] = (unsigned char)(size >> 8);
            packet[1] = (unsigned char)size;
            start = diagnostics ? audio_clock_us(CLOCK_MONOTONIC) : 0;
            if (!write_all(STDOUT_FILENO, packet, (size_t)size + 2)) goto done;
            if (diagnostics) observe_timing(&stats.pipe, CLOCK_MONOTONIC, start);
            pending -= FrameSamples * 2;
            memmove(samples, samples + FrameSamples, pending);
        }
        if (diagnostics) report_quality(&stats, "capture", NULL);
    }
done:
    if (diagnostics) report_quality(&stats, "capture", "end");
    microphone_set_effects(&mic, 0);
    opus_encoder_destroy(codec);
    close(STDOUT_FILENO);
    return (void *)(intptr_t)result;
}

static int stop_requested(int wait_ms) {
    struct pollfd fd = {STDIN_FILENO, POLLIN, 0};
    return poll(&fd, 1, wait_ms) != 0;
}

static int ringback(void) {
    Device audio = {0};
    if (!open_device(&audio, 0)) {
        close_device(&audio);
        return 2;
    }
    opus_int16 samples[MaxFragment / 2];
    unsigned int tick = 0, errors = 0;
    const unsigned int cycle = 3 * SampleRate;
    const unsigned int tone = 2 * SampleRate / 5;
    const unsigned int gap = SampleRate / 5;
    while (!stop_requested(0)) {
        for (int i = 0; i < audio.fragment / 2; i++) {
            unsigned int offset = tick < tone ? tick : tick - tone - gap;
            double level = 0;
            if (offset < tone) {
                const unsigned int ramp = SampleRate / 100;
                if (offset < ramp) level = (double)offset / ramp;
                else if (tone - offset < ramp) level = (double)(tone - offset) / ramp;
                else level = 1;
            }
            samples[i] = (opus_int16)(level * 1350.0 * (sin(6.28318530718 * 400 * tick / SampleRate) +
                sin(6.28318530718 * 450 * tick / SampleRate)));
            tick = (tick + 1) % cycle;
        }
        if (snd_pcm_plugin_write(audio.pcm, samples, audio.fragment) == audio.fragment) {
            errors = 0;
        } else if (++errors >= 20 || snd_pcm_plugin_prepare(audio.pcm, audio.channel) != 0) {
            break;
        }
    }
    close_device(&audio);
    return 0;
}

/* Use the phone's notification audio route and repeat workaround from
 * HyperBerry's ringtone_qnx.go. STOPPED means the track needs rewinding. */
static int play_ringtone(const char *file) {
    if (file[0] != '/') return 0;
    char uri[1024];
    if (snprintf(uri, sizeof(uri), "file://%s", file) >= (int)sizeof(uri)) return 0;
    mmr_connection_t *conn = mmr_connect(NULL);
    if (!conn) return 0;
    mmr_context_t *ctx = mmr_context_create(conn, "signalberry_ring", 0, S_IRWXU);
    int played = 0;
    if (ctx) {
        int output = mmr_output_attach(ctx, "audio:default", "audio");
        strm_dict_t *dict;
        if (output >= 0 && (dict = strm_dict_new()) && (dict = strm_dict_set(dict, "audio_type", "ringtone")) &&
            mmr_output_parameters(ctx, output, dict) == 0 && mmr_input_attach(ctx, uri, "track") == 0 &&
            (dict = strm_dict_new()) && (dict = strm_dict_set(dict, "repeat", "track")) &&
            mmr_input_parameters(ctx, dict) == 0 && mmr_play(ctx) == 0) {
            played = 1;
            for (int ticks = 0; ticks < 120 && !stop_requested(500); ticks++) {
                const mmr_event_t *event;
                do { event = mmr_event_get(ctx); } while (event && event->type != MMR_EVENT_NONE);
                if (event && event->state == MMR_STATE_STOPPED) {
                    mmr_seek(ctx, "0");
                    if (mmr_play(ctx) != 0) break;
                }
            }
        }
        mmr_stop(ctx);
        mmr_context_destroy(ctx);
    }
    mmr_disconnect(conn);
    return played;
}

int main(int argc, char **argv) {
    if (argc == 2 && strcmp(argv[1], "ringback") == 0) return ringback();
    if (argc == 3 && strcmp(argv[1], "ringtone") == 0) {
        if (play_ringtone(argv[2]) || stop_requested(0)) return 0;
        return play_ringtone("/usr/share/sounds/notification_phone_ringer.wav") ? 0 : 7;
    }
    Device capture = {0}, playback = {0};
    for (int i = 1; i < argc; ++i) {
        if (strcmp(argv[i], "--diagnostics") == 0)
            diagnostics = 1;
        else if (strncmp(argv[i], "--mic-effects=", 14) == 0 && argv[i][14] >= '0' &&
                 argv[i][14] <= '3' && argv[i][15] == '\0')
            capture.microphone = (unsigned)(argv[i][14] - '0');
        else
            return 1;
    }
    signal(SIGPIPE, SIG_IGN);
    if (!open_device(&capture, 1) || !open_device(&playback, 0)) {
        close_device(&playback);
        close_device(&capture);
        return 2;
    }
    int nonblock_rc = snd_pcm_nonblock_mode(capture.pcm, 1);
    if (nonblock_rc != 0) {
        fprintf(stderr, "capture nonblock rc=%d\n", nonblock_rc);
        close_device(&capture);
        close_device(&playback);
        return 2;
    }
    int error = 0;
    OpusDecoder *codec = opus_decoder_create(SampleRate, 1, &error);
    if (!codec) {
        fprintf(stderr, "opus decoder rc=%d\n", error);
        close_device(&capture);
        close_device(&playback);
        return 3;
    }
    pthread_t worker;
    if ((error = pthread_create(&worker, NULL, capture_audio, &capture)) != 0) {
        fprintf(stderr, "capture thread rc=%d\n", error);
        opus_decoder_destroy(codec);
        close_device(&capture);
        close_device(&playback);
        return 4;
    }
    opus_int16 samples[MaxFragment + PlaybackLimit / 2 + MaxSamples];
    unsigned char packet[MaxOpus], header[2];
    size_t pending = 0;
    size_t prime = playback.fragment * 2 > PlaybackPrime ? playback.fragment * 2 : PlaybackPrime;
    const size_t limit = prime > PlaybackLimit ? prime : PlaybackLimit;
    int faults = 0, primed = 0, result = 0;
    AudioQuality stats = {0};
    if (diagnostics) stats.from_us = audio_clock_us(CLOCK_MONOTONIC);
    for (;;) {
        uint64_t start = diagnostics ? audio_clock_us(CLOCK_MONOTONIC) : 0;
        if (!read_all(STDIN_FILENO, header, sizeof(header))) break;
        unsigned int size = ((unsigned int)header[0] << 8) | header[1];
        if (size == SpeakerOff || size == SpeakerOn) {
            route(&capture, size == SpeakerOn);
            route(&playback, size == SpeakerOn);
            continue;
        }
        if ((size & ~3u) == MicrophoneControl) {
            __atomic_store_n(&capture.microphone, size & 3u, __ATOMIC_RELAXED);
            continue;
        }
        if (size > MaxOpus || (size && !read_all(STDIN_FILENO, packet, size))) break;
        if (diagnostics) observe_timing(&stats.pipe, CLOCK_MONOTONIC, start);
        uint64_t cpu_start = diagnostics ? audio_clock_us(CLOCK_THREAD_CPUTIME_ID) : 0;
        start = diagnostics ? audio_clock_us(CLOCK_MONOTONIC) : 0;
        int decoded = opus_decode(codec, size ? packet : NULL, size, samples + pending / 2,
            size ? MaxSamples : FrameSamples, 0);
        if (diagnostics) {
            observe_timing(&stats.codec, CLOCK_MONOTONIC, start);
            observe_timing(&stats.cpu, CLOCK_THREAD_CPUTIME_ID, cpu_start);
            if (decoded <= 0) {
                stats.decoded_errors++;
                report_quality(&stats, "playback", NULL);
            } else if (!size) {
                stats.plc++;
            } else {
                unsigned count = (unsigned)decoded;
                if (!stats.decoded_min || count < stats.decoded_min) stats.decoded_min = count;
                if (count > stats.decoded_max) stats.decoded_max = count;
            }
        }
        if (decoded <= 0) continue;
        stats.frames++;
        pending += (size_t)decoded * 2;
        if (pending > limit) {
            // Keep latency bounded when several delayed packets arrive together.
            const size_t trim = pending - limit;
            memmove(samples, (unsigned char *)samples + trim, limit);
            pending = limit;
            stats.trimmed_bytes += trim;
        }
        if (!primed && pending < prime) continue;
        primed = 1;
        while (pending >= (size_t)playback.fragment) {
            start = diagnostics ? audio_clock_us(CLOCK_MONOTONIC) : 0;
            errno = 0;
            int wrote = snd_pcm_plugin_write(playback.pcm, samples, playback.fragment);
            int write_error = errno;
            if (diagnostics) observe_timing(&stats.pcm, CLOCK_MONOTONIC, start);
            if (wrote > 0) {
                size_t consumed = (size_t)wrote & ~(size_t)1;
                pending -= consumed;
                memmove(samples, (unsigned char *)samples + consumed, pending);
            }
            if (wrote != playback.fragment) {
                stats.pcm_errors++;
                snd_pcm_channel_status_t status = {0};
                status.channel = playback.channel;
                int status_rc = snd_pcm_plugin_status(playback.pcm, &status);
                if (status_rc == 0 && status.status == SND_PCM_STATUS_UNDERRUN) {
                    stats.underruns++;
                    // Give the driver one more fragment of headroom after a real underrun.
                    prime += playback.fragment;
                    if (prime > limit) prime = limit;
                }
                if (!faults) fprintf(stderr, "playback short=%d errno=%d status=%d status_rc=%d pending=%u\n",
                    wrote, write_error, status.status, status_rc, (unsigned)pending);
                if (++faults >= 20 ||
                    (status.status != SND_PCM_STATUS_RUNNING &&
                     snd_pcm_plugin_prepare(playback.pcm, playback.channel) != 0)) {
                    result = 6;
                    goto done;
                }
                // Retain what the driver didn't accept and refill before resuming.
                primed = 0;
                break;
            }
            faults = 0;
        }
        if (diagnostics) report_quality(&stats, "playback", NULL);
    }
done:
    __atomic_store_n(&capture.stopping, 1, __ATOMIC_RELAXED);
    void *capture_result = NULL;
    pthread_join(worker, &capture_result);
    opus_decoder_destroy(codec);
    close_device(&capture);
    close_device(&playback);
    return result ? result : (int)(intptr_t)capture_result;
}
