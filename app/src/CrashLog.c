#define _POSIX_C_SOURCE 200809L
#ifdef __QNXNTO__
#define _QNX_SOURCE 1
#endif
#include "CrashLog.h"

#include <pthread.h>
#include <signal.h>
#include <stdint.h>
#include <string.h>
#include <time.h>
#include <unistd.h>
#if defined(__QNXNTO__) && defined(__ARM__)
#include <ucontext.h>
#endif

static volatile sig_atomic_t log_fd = -1;
static const int fatal_signals[] = { SIGSEGV, SIGABRT, SIGBUS, SIGILL, SIGFPE };
static struct sigaction previous[sizeof(fatal_signals) / sizeof(fatal_signals[0])];
static int installed[sizeof(fatal_signals) / sizeof(fatal_signals[0])];

static char *literal(char *out, const char *text) {
    while (*text)
        *out++ = *text++;
    return out;
}

static char *number(char *out, unsigned long value) {
    char reversed[3 * sizeof(value)];
    unsigned count = 0;
    do {
        reversed[count++] = '0' + value % 10;
        value /= 10;
    } while (value);
    while (count)
        *out++ = reversed[--count];
    return out;
}

static char *address(char *out, uintptr_t value) {
    out = literal(out, "0x");
    for (unsigned bits = sizeof(value) * 8; bits != 0; bits -= 4)
        *out++ = "0123456789abcdef"[(value >> (bits - 4)) & 15];
    return out;
}

static void record_crash(int sig, siginfo_t *info, void *context) {
    // No Qt, heap allocation, stdio or lock in the signal handler.
    char line[384];
    char *out = number(literal(line, "fatal time_unix="), (unsigned long)time(NULL));
    out = number(literal(out, " pid="), (unsigned long)getpid());
    out = number(literal(out, " tid="), (unsigned long)pthread_self());
    out = number(literal(out, " signal="), (unsigned long)sig);
    if (info && info->si_code > 0 && sig != SIGABRT) {
        out = number(literal(out, " code="), (unsigned long)info->si_code);
        out = address(literal(out, " address="), (uintptr_t)info->si_addr);
    }
#if defined(__QNXNTO__) && defined(__ARM__)
    if (context) {
        const ARM_CPU_REGISTERS *regs = &((ucontext_t *)context)->uc_mcontext.cpu;
        out = address(literal(out, " pc="), regs->gpr[ARM_REG_PC]);
        out = address(literal(out, " lr="), regs->gpr[ARM_REG_LR]);
        out = address(literal(out, " sp="), regs->gpr[ARM_REG_SP]);
        out = address(literal(out, " fp="), regs->gpr[ARM_REG_FP]);
    }
#else
    (void)context;
#endif
    *out++ = '\n';
    (void)write(log_fd, line, (size_t)(out - line));

    for (unsigned i = 0; i < sizeof(fatal_signals) / sizeof(fatal_signals[0]); ++i) {
        if (fatal_signals[i] == sig) {
            sigaction(sig, &previous[i], NULL);
            break;
        }
    }
    // A hardware fault reoccurs at its original instruction with the system's handler restored.
    if (!info || info->si_code <= 0 || sig == SIGABRT)
        raise(sig);
}

void installCrashLog(int fd) {
    log_fd = fd;
    struct sigaction action;
    memset(&action, 0, sizeof(action));
    action.sa_sigaction = record_crash;
    action.sa_flags = SA_SIGINFO;
#ifdef SA_ONSTACK
    action.sa_flags |= SA_ONSTACK;
#endif
    sigemptyset(&action.sa_mask);
    for (unsigned i = 0; i < sizeof(fatal_signals) / sizeof(fatal_signals[0]); ++i)
        sigaddset(&action.sa_mask, fatal_signals[i]);
    for (unsigned i = 0; i < sizeof(fatal_signals) / sizeof(fatal_signals[0]); ++i)
        installed[i] = sigaction(fatal_signals[i], &action, &previous[i]) == 0;
}

void uninstallCrashLog(void) {
    log_fd = -1;
    for (unsigned i = 0; i < sizeof(fatal_signals) / sizeof(fatal_signals[0]); ++i) {
        if (installed[i]) {
            sigaction(fatal_signals[i], &previous[i], NULL);
            installed[i] = 0;
        }
    }
}
