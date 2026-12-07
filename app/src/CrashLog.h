#ifndef SIGNALBERRY_CRASHLOG_H
#define SIGNALBERRY_CRASHLOG_H

#ifdef __cplusplus
extern "C" {
#endif

void installCrashLog(int fd);
void uninstallCrashLog(void);

#ifdef __cplusplus
}
#endif

#endif
