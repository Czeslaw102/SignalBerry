#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "CrashLog.h"
#include "video-encoding.h"
#include "video-trace.h"

int run_openmax(const char *kind, const char *source, const char *target, int budget_ms);
int video_trace_enabled;

int main(int argc, char **argv)
{
    int compress = (argc == 4 || argc == 5) && !strcmp(argv[1], "--compress-openmax") &&
        argv[2][0] == '/' && argv[3][0] == '/';
    if (argc != 2 && !compress)
        return 1;
    int budget = 0;
    if (compress && argc == 5) {
        char *end;
        long value = strtol(argv[4], &end, 10);
        if (end == argv[4] || *end || value < 1 || value > VIDEO_MAX_BUDGET_MS)
            return 1;
        budget = value;
    }
    const char *trace = getenv("SIGNALBERRY_VIDEO_TRACE");
    video_trace_enabled = !compress || (trace && !strcmp(trace, "1"));
    setvbuf(stderr, NULL, _IONBF, 0);
    installCrashLog(2);
    return run_openmax(argv[1], compress ? argv[2] : NULL, compress ? argv[3] : NULL, budget);
}
