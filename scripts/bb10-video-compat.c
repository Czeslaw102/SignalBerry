/* ARM EABI helpers emitted by Clang but absent from the older BB10 runtime. */
#include <stddef.h>
#include <stdint.h>
#include <string.h>

void __aeabi_memcpy(void *dst, const void *src, size_t len) { memcpy(dst, src, len); }
void __aeabi_memcpy4(void *dst, const void *src, size_t len) { memcpy(dst, src, len); }
void __aeabi_memcpy8(void *dst, const void *src, size_t len) { memcpy(dst, src, len); }
void __aeabi_memmove(void *dst, const void *src, size_t len) { memmove(dst, src, len); }
void __aeabi_memmove4(void *dst, const void *src, size_t len) { memmove(dst, src, len); }
void __aeabi_memmove8(void *dst, const void *src, size_t len) { memmove(dst, src, len); }
void __aeabi_memset(void *dst, size_t len, int value) { memset(dst, value, len); }
void __aeabi_memset4(void *dst, size_t len, int value) { memset(dst, value, len); }
void __aeabi_memset8(void *dst, size_t len, int value) { memset(dst, value, len); }
void __aeabi_memclr(void *dst, size_t len) { memset(dst, 0, len); }
void __aeabi_memclr4(void *dst, size_t len) { memset(dst, 0, len); }
void __aeabi_memclr8(void *dst, size_t len) { memset(dst, 0, len); }

float __aeabi_h2f(uint16_t half)
{
    uint32_t exponent = (half >> 10) & 31;
    uint32_t mantissa = half & 1023;
    if (exponent == 31) {
        exponent = 255;
    } else if (exponent != 0) {
        exponent += 112;
    } else if (mantissa != 0) {
        exponent = 113;
        while (!(mantissa & 1024)) {
            mantissa <<= 1;
            --exponent;
        }
        mantissa &= 1023;
    }
    union { uint32_t bits; float value; } result;
    result.bits = ((uint32_t)(half & 32768) << 16) | (exponent << 23) | (mantissa << 13);
    return result.value;
}
