#ifndef SIGNALBERRY_DIAGNOSTICS_H
#define SIGNALBERRY_DIAGNOSTICS_H

#include <QString>

namespace Diagnostics {
    void start();
    void stop();
    bool enabled();
    QString exportLogs();
    void event(const QString &message);
    void modules();
    QString memory();
}

#endif
