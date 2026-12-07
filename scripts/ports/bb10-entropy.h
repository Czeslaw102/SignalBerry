#ifndef SIGNALBERRY_BB10_ENTROPY_H
#define SIGNALBERRY_BB10_ENTROPY_H
#include <stddef.h>
#ifdef __cplusplus
extern "C" {
#endif
int signalberry_getentropy(void *buffer, size_t length);
#ifdef __cplusplus
}
#endif
#endif
