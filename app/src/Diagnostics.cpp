#include "Diagnostics.h"
#include "CrashLog.h"

#include <QDateTime>
#include <QDir>
#include <QElapsedTimer>
#include <QFile>
#include <QFileInfo>
#include <QMutex>
#include <QRegExp>
#include <QTemporaryFile>
#include <QVector>
#include <cerrno>
#include <cstdio>
#include <devctl.h>
#include <dlfcn.h>
#include <fcntl.h>
#include <pthread.h>
#include <sys/mman.h>
#include <sys/procfs.h>
#include <sys/slog2.h>
#include <sys/stat.h>
#include <unistd.h>

namespace {
const int maxLogSize = 512 * 1024;
const int safeOpenFlags = O_NOFOLLOW | O_CLOEXEC | O_NONBLOCK;
const int appendFlags = O_WRONLY | O_CREAT | O_APPEND | safeOpenFlags;
const mode_t logMode = 0644;
const mode_t folderMode = 0755;
const mode_t privateMode = 0600;
const char *const logNames[] = {"ui.previous.log", "ui.log", "hub-card.previous.log", "hub-card.log",
                                "service.previous.log", "service.log"};
QMutex logLock;
QByteArray path, previousPath;
int logFd = -1;
qint64 logSize = 0;
mode_t fileMode = logMode;
quint64 sequence = 0;
bool collecting = false;
bool toSlog = false;
slog2_buffer_t systemLog;
QtMsgHandler oldHandler = 0;
QElapsedTimer lastWarningAt;
QString lastWarning;

QDir downloadsDir() {
    return QDir(QDir::homePath() + "/../shared/downloads");
}

QDir privateDir() {
    return QDir(QDir::homePath() + "/signalberry-ui-logs");
}

int openRegularLog(const QByteArray &file, int flags, struct stat &info, mode_t mode = logMode) {
    const int fd = ::open(file.constData(), flags, mode);
    if (fd < 0)
        return -1;
    if (::fstat(fd, &info) != 0 || !S_ISREG(info.st_mode)) {
        ::close(fd);
        return -1;
    }
    if ((info.st_mode & 0777) != mode)
        ::fchmod(fd, mode);
    return fd;
}

void repairPermissions(const QDir &folder) {
    const QByteArray name = QFile::encodeName(folder.absolutePath());
    const int fd = ::open(name.constData(), O_RDONLY | safeOpenFlags);
    struct stat info;
    if (fd < 0)
        return;
    const bool directory = ::fstat(fd, &info) == 0 && S_ISDIR(info.st_mode);
    if (directory && (info.st_mode & 0777) != folderMode)
        ::fchmod(fd, folderMode);
    ::close(fd);
    if (!directory)
        return;
    for (unsigned i = 0; i < sizeof(logNames) / sizeof(logNames[0]); ++i) {
        const int log = openRegularLog(QFile::encodeName(folder.filePath(logNames[i])), O_RDONLY | safeOpenFlags, info);
        if (log >= 0)
            ::close(log);
    }
}

void rotateLog() {
    if (::rename(path.constData(), previousPath.constData()) != 0)
        return;
    struct stat info;
    const int next = openRegularLog(path, appendFlags, info, fileMode);
    if (next >= 0) {
        // Keep the descriptor number stable for the crash handler.
        if (::dup2(next, logFd) >= 0) {
            ::fcntl(logFd, F_SETFD, FD_CLOEXEC);
            logSize = info.st_size;
        }
        ::close(next);
    } else {
        ::rename(previousPath.constData(), path.constData());
    }
}

QString qtSummary(const char *message) {
    const QString text = QString::fromUtf8(message);
    const QRegExp location("^(?:asset:/+|file:/+[^\\r\\n]*/native/assets/)"
                          "([A-Za-z0-9_]+\\.qml:[0-9]{1,5}(?::[0-9]{1,5})?)");
    QString summary = location.indexIn(text) >= 0 ? location.cap(1) : QString("native");
    // Qt can include actual application data in warnings. Log only source and known categories.
    const char *const categories[] = {
        "TypeError", "ReferenceError", "SyntaxError", "Binding loop",
        "Cannot assign", "Cannot anchor", "Unable to assign", "module is not installed",
        "No such signal", "No such slot", "cannot load emoji.rcc", "out of memory",
        "ASSERT failure", "ASSERT:", "pure virtual method", "QThread: Destroyed",
        "QMetaObject::invokeMethod", "QObject::connect", "QObject::disconnect",
        "QObject::startTimer", "QObject::killTimer", "QCoreApplication::", "QIODevice::",
        "QSocketNotifier", "invalid pointer", "double free", "Failed to allocate"
    };
    for (unsigned i = 0; i < sizeof(categories) / sizeof(categories[0]); ++i) {
        if (text.contains(QLatin1String(categories[i]), Qt::CaseInsensitive)) {
            summary += ' ';
            summary += QLatin1String(categories[i]);
            break;
        }
    }
    return summary;
}

void qtMessage(QtMsgType type, const char *message) {
    if (type != QtDebugMsg) {
        const char *severity = type == QtFatalMsg ? "fatal" : type == QtCriticalMsg ? "critical" : "warning";
        Diagnostics::event(QString("qt %1 %2").arg(severity, qtSummary(message)));
    }
    QtMsgHandler handler;
    {
        QMutexLocker guard(&logLock);
        handler = oldHandler;
    }
    if (handler)
        handler(type, message);
    else
        std::fprintf(stderr, "%s\n", message);
}

bool tryLogFolder(const QDir &folder, mode_t mode, bool hubCard) {
    const QFileInfo info(folder.absolutePath());
    if (!info.isDir() || info.isSymLink())
        return false;
    const QByteArray name = QFile::encodeName(folder.filePath(hubCard ? "hub-card.log" : "ui.log"));
    struct stat stat;
    const int fd = openRegularLog(name, appendFlags, stat, mode);
    if (fd < 0)
        return false;
    path = name;
    previousPath = QFile::encodeName(folder.filePath(hubCard ? "hub-card.previous.log" : "ui.previous.log"));
    fileMode = mode;
    logFd = fd;
    logSize = stat.st_size;
    return true;
}

QByteArray logTail(const QByteArray &fileName, qint64 limit, mode_t mode) {
    struct stat info;
    const int fd = openRegularLog(fileName, O_RDONLY | safeOpenFlags, info, mode);
    if (fd < 0)
        return QByteArray();
    QFile log;
    if (!log.open(fd, QIODevice::ReadOnly, QFile::AutoCloseHandle)) {
        ::close(fd);
        return QByteArray();
    }
    if (info.st_size > limit && !log.seek(info.st_size - limit))
        return QByteArray();
    QByteArray data = log.read(limit);
    if (info.st_size > limit) {
        const int lineEnd = data.indexOf('\n');
        if (lineEnd >= 0)
            data.remove(0, lineEnd + 1);
    }
    return data;
}

void previousRun() {
    const QByteArray tail = logTail(path, 4096, fileMode).trimmed();
    if (tail.isEmpty())
        return;
    const QString last = QString::fromLatin1(tail.mid(tail.lastIndexOf('\n') + 1));
    const QString state = last.startsWith("fatal ") ? "signal" :
        last.contains(" ui exit code=") ? "finished" : "interrupted";
    QRegExp pid("\\bpid=([0-9]{1,10})\\b");
    Diagnostics::event(QString("ui previous outcome=%1 pid=%2")
                       .arg(state, pid.indexIn(last) >= 0 ? pid.cap(1) : QString("unknown")));
}

bool copyLog(QTemporaryFile &report, const QString &path, const char *label, mode_t mode, bool &copied) {
    const int limit = QByteArray(label).startsWith("service.") ? 1024 * 1024 : maxLogSize;
    const QByteArray data = logTail(QFile::encodeName(path), limit + 4096, mode);
    if (data.isEmpty())
        return true;
    const QByteArray heading = QByteArray("=== ") + label + " ===\n";
    copied = true;
    return report.write(heading) == heading.size() && report.write(data) == data.size() &&
        report.write("\n", 1) == 1;
}
}

void Diagnostics::start(bool hubCard) {
    bool shared;
    {
        QMutexLocker guard(&logLock);
        if (collecting)
            return;
        if (!toSlog) {
            slog2_buffer_set_config_t config = slog2_buffer_set_config_t();
            config.num_buffers = 1;
            config.buffer_set_name = "signalberry";
            config.verbosity_level = SLOG2_INFO;
            config.buffer_config[0].buffer_name = hubCard ? "hub-card" : "ui";
            config.buffer_config[0].num_pages = 4;
            toSlog = slog2_register(&config, &systemLog, 0) == 0;
        }
        const QDir downloads = downloadsDir();
        downloads.mkdir("SignalBerry");
        const QDir folder(downloads.filePath("SignalBerry"));
        repairPermissions(folder);
        shared = tryLogFolder(folder, logMode, hubCard);
        if (!shared) {
            const QString fallback = privateDir().absolutePath();
            ::mkdir(QFile::encodeName(fallback).constData(), 0700);
            tryLogFolder(privateDir(), privateMode, hubCard);
        }
        lastWarningAt.invalidate();
        if (logFd >= 0)
            installCrashLog(logFd);
        collecting = true;
        oldHandler = qInstallMsgHandler(qtMessage);
    }
    if (logFd >= 0)
        previousRun();
    Dl_info module;
    const quintptr base = dladdr(reinterpret_cast<void *>(&Diagnostics::start), &module)
        ? reinterpret_cast<quintptr>(module.dli_fbase) : 0;
    event(QString("ui start module_base=0x%1 file=%2")
          .arg(base, 0, 16).arg(shared ? "shared" : logFd >= 0 ? "private" : "unavailable"));
}

QString Diagnostics::exportLogs() {
    const QDir downloads = downloadsDir();
    const QDir folder(downloads.filePath("SignalBerry"));
    const QFileInfo folderInfo(folder.absolutePath());
    QTemporaryFile report(downloads.filePath("signalberry-diagnostyka-XXXXXX.txt"));
    if (!report.open())
        return QString();
    bool copied = false;
    if (folderInfo.isDir() && !folderInfo.isSymLink()) {
        repairPermissions(folder);
        for (unsigned i = 0; i < sizeof(logNames) / sizeof(logNames[0]); ++i) {
            if (!copyLog(report, folder.filePath(logNames[i]), logNames[i], logMode, copied))
                return QString();
        }
    }
    const QDir fallback = privateDir();
    const QFileInfo fallbackInfo(fallback.absolutePath());
    if (fallbackInfo.isDir() && !fallbackInfo.isSymLink()) {
        if (!copyLog(report, fallback.filePath("ui.previous.log"), "ui.private.previous.log", privateMode, copied) ||
            !copyLog(report, fallback.filePath("ui.log"), "ui.private.log", privateMode, copied) ||
            !copyLog(report, fallback.filePath("hub-card.previous.log"), "hub-card.private.previous.log", privateMode, copied) ||
            !copyLog(report, fallback.filePath("hub-card.log"), "hub-card.private.log", privateMode, copied))
            return QString();
    }
    const QDir serviceFallback(QDir::homePath() + "/signalberry/diagnostics");
    const QFileInfo serviceFallbackInfo(serviceFallback.absolutePath());
    if (serviceFallbackInfo.isDir() && !serviceFallbackInfo.isSymLink()) {
        if (!copyLog(report, serviceFallback.filePath("service.previous.log"), "service.private.previous.log", privateMode, copied) ||
            !copyLog(report, serviceFallback.filePath("service.log"), "service.private.log", privateMode, copied))
            return QString();
    }
    if (!copied || !report.flush() || ::fchmod(report.handle(), logMode) != 0)
        return QString();
    report.setAutoRemove(false);
    return QFileInfo(report.fileName()).fileName();
}

void Diagnostics::event(const QString &message) {
    QMutexLocker guard(&logLock);
    if (!collecting || (logFd < 0 && !toSlog))
        return;
    if (message.startsWith("qt warning ")) {
        if (lastWarningAt.isValid() && lastWarningAt.elapsed() < 2000 && lastWarning == message)
            return;
        lastWarning = message;
        lastWarningAt.start();
    }
    const QString stamp = QDateTime::currentDateTimeUtc().toString("yyyy-MM-dd'T'HH:mm:ss.zzz'Z'");
    const QByteArray line = QString("%1 pid=%2 tid=%3 seq=%4 %5\n").arg(stamp)
        .arg(int(getpid())).arg(qulonglong(pthread_self())).arg(++sequence).arg(message).toUtf8();
    if (toSlog)
        slog2c(systemLog, 0, SLOG2_INFO, line.constData());
    if (logFd < 0)
        return;
    if (logSize + line.size() > maxLogSize)
        rotateLog();
    if (logSize + line.size() > maxLogSize)
        return;
    const ssize_t written = ::write(logFd, line.constData(), line.size());
    if (written > 0)
        logSize += written;
}

void Diagnostics::stop() {
    QMutexLocker guard(&logLock);
    if (!collecting)
        return;
    collecting = false;
    qInstallMsgHandler(oldHandler);
    if (logFd < 0)
        return;
    uninstallCrashLog();
    ::close(logFd);
    logFd = -1;
}

bool Diagnostics::enabled() {
    QMutexLocker guard(&logLock);
    return collecting;
}

QString Diagnostics::memory() {
    const int fd = ::open("/proc/self/as", O_RDONLY | O_CLOEXEC);
    if (fd < 0)
        return QString("memory=unavailable");
    procfs_info info;
    const int rc = devctl(fd, DCMD_PROC_INFO, &info, sizeof(info), 0);
    ::close(fd);
    if (rc != 0)
        return QString("memory_error=%1").arg(rc);
    return QString("private_kib=%1 threads=%2 fd_connections=%3").arg(qulonglong(info.private_mem / 1024))
        .arg(info.num_threads).arg(info.num_fdcons);
}

void Diagnostics::modules() {
    if (!enabled())
        return;
    const int fd = ::open("/proc/self/as", O_RDONLY | O_CLOEXEC);
    int count = 0;
    int rc = fd < 0 ? errno : devctl(fd, DCMD_PROC_MAPINFO, 0, 0, &count);
    const int limit = 1536;
    QVector<procfs_mapinfo> maps(qBound(0, count, limit));
    if (rc == 0 && !maps.isEmpty())
        rc = devctl(fd, DCMD_PROC_MAPINFO, maps.data(), maps.size() * sizeof(procfs_mapinfo), &count);
    if (fd >= 0)
        ::close(fd);
    event(QString("ui modules result=%1 maps=%2 read=%3").arg(rc).arg(count).arg(qMin(count, maps.size())));
    if (rc != 0)
        return;
    const QRegExp library("^[A-Za-z0-9_.+-]{1,100}$");
    for (int i = 0; i < qMin(count, maps.size()); ++i) {
        const procfs_mapinfo &map = maps.at(i);
        Dl_info info;
        if ((map.flags & PROT_EXEC) == 0 || !dladdr(reinterpret_cast<void *>(quintptr(map.vaddr)), &info) ||
            !info.dli_fname)
            continue;
        const QString name = QFileInfo(QString::fromLocal8Bit(info.dli_fname)).fileName();
        if (!library.exactMatch(name))
            continue;
        event(QString("ui module elf=%1 base=0x%2 from=0x%3 to=0x%4")
              .arg(name).arg(quintptr(info.dli_fbase), 0, 16)
              .arg(qulonglong(map.vaddr), 0, 16).arg(qulonglong(map.vaddr + map.size), 0, 16));
    }
}
