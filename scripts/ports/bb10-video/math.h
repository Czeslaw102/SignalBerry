#ifndef SIGNALBERRY_BB10_VIDEO_MATH_H
#define SIGNALBERRY_BB10_VIDEO_MATH_H

#pragma GCC system_header

/* The BB10 SDK's math.h includes _pack64.h without its matching _packpop.h.
 * Restore the packing here so codec structures have one layout in every unit,
 * regardless of whether stdio.h was already included. */
#include_next <math.h>
#include <_packpop.h>

#endif
