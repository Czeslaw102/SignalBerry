#ifndef __ASSEMBLER__
/* The BB10 SDK predates C11's max_align_t. */
#include <stddef.h>
typedef struct { long long integer; long double floating; } max_align_t;
#endif
