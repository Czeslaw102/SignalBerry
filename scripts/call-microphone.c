#include "call-microphone.h"

enum { BoostGain = 65536, PeakCeiling = 30000 };

void microphone_set_effects(MicrophoneProcessor *mic, unsigned effects) {
    if (!(effects & MicDenoise) && mic->denoiser) {
        speex_preprocess_state_destroy(mic->denoiser);
        mic->denoiser = 0;
    } else if ((effects & MicDenoise) && !mic->denoiser) {
        mic->denoiser = speex_preprocess_state_init(MicBlock, MicSampleRate);
        if (mic->denoiser) {
            int enabled = 1, suppression = -18;
            if (speex_preprocess_ctl(mic->denoiser, SPEEX_PREPROCESS_SET_DENOISE, &enabled) != 0 ||
                speex_preprocess_ctl(mic->denoiser, SPEEX_PREPROCESS_SET_NOISE_SUPPRESS, &suppression) != 0) {
                speex_preprocess_state_destroy(mic->denoiser);
                mic->denoiser = 0;
            }
        }
    }
    if (!(mic->effects & MicBoost))
        mic->gain_q15 = BoostGain;
    mic->effects = (effects & MicBoost) | (mic->denoiser ? MicDenoise : 0);
}

static void boost_block(MicrophoneProcessor *mic, spx_int16_t *samples) {
    int peak = 0;
    for (int i = 0; i < MicBlock; ++i) {
        int value = samples[i];
        int amplitude = value < 0 ? -value : value;
        if (amplitude > peak) peak = amplitude;
    }
    // Apply up to +6 dB, react immediately to peaks and release more slowly.
    int target = peak > PeakCeiling / 2 ? (PeakCeiling << 15) / peak : BoostGain;
    if (target < mic->gain_q15)
        mic->gain_q15 = target;
    else
        mic->gain_q15 += (target - mic->gain_q15 + 3) / 4;
    for (int i = 0; i < MicBlock; ++i)
        samples[i] = (spx_int16_t)((samples[i] * mic->gain_q15) / 32768);
}

static void observe_level(MicrophoneLevel *level, const spx_int16_t *samples, int count) {
    level->samples += count;
    for (int i = 0; i < count; ++i) {
        int value = samples[i];
        unsigned amplitude = value < 0 ? -value : value;
        level->squares += (uint64_t)amplitude * amplitude;
        if (amplitude > level->peak) level->peak = amplitude;
        if (amplitude >= 32760) ++level->clipped;
    }
}

void microphone_process(MicrophoneProcessor *mic, spx_int16_t *samples, int count, MicrophoneMetrics *metrics) {
    if (metrics) observe_level(&metrics->raw, samples, count);
    if (!mic->effects) return;
    for (int i = 0; i + MicBlock <= count; i += MicBlock) {
        if (mic->denoiser)
            speex_preprocess_run(mic->denoiser, samples + i);
        if (metrics && mic->denoiser && (mic->effects & MicBoost))
            observe_level(&metrics->filtered, samples + i, MicBlock);
        if (mic->effects & MicBoost) {
            boost_block(mic, samples + i);
            if (metrics) {
                unsigned gain = mic->gain_q15;
                if (!metrics->blocks || gain < metrics->min_gain_q15) metrics->min_gain_q15 = gain;
                if (gain > metrics->max_gain_q15) metrics->max_gain_q15 = gain;
                metrics->total_gain_q15 += gain;
                ++metrics->blocks;
                if (gain < BoostGain) ++metrics->limited_blocks;
            }
        }
    }
    if (metrics) observe_level(&metrics->output, samples, count);
}
