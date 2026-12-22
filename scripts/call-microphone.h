#ifndef SIGNALBERRY_CALL_MICROPHONE_H
#define SIGNALBERRY_CALL_MICROPHONE_H

#include <speex/speex_preprocess.h>
#include <stdint.h>

enum { MicSampleRate = 16000, MicBlock = MicSampleRate / 50, MicDenoise = 1, MicBoost = 2 };

typedef struct {
    SpeexPreprocessState *denoiser;
    int gain_q15;
    unsigned effects;
} MicrophoneProcessor;

void microphone_set_effects(MicrophoneProcessor *mic, unsigned effects);
typedef struct {
    uint64_t samples, squares, clipped;
    unsigned peak;
} MicrophoneLevel;

typedef struct {
    MicrophoneLevel raw, filtered, output;
    unsigned blocks, limited_blocks, min_gain_q15, max_gain_q15;
    uint64_t total_gain_q15;
} MicrophoneMetrics;

void microphone_process(MicrophoneProcessor *mic, spx_int16_t *samples, int count, MicrophoneMetrics *metrics);

#endif
