#ifndef SIGNALBERRY_DRAFTSTORE_H
#define SIGNALBERRY_DRAFTSTORE_H

#include <QHash>
#include <QSettings>

class DraftStore {
public:
    explicit DraftStore(const QString &path);
    QString text(const QString &owner, const QString &peer) const;
    bool save(const QString &owner, const QString &peer, const QString &text);
    quint64 revision(const QString &owner, const QString &peer) const;
    bool clearSent(const QString &owner, const QString &peer, const QString &text, quint64 revision);
    void sync();

private:
    QSettings settings;
    QHash<QString, quint64> revisions;
    quint64 counter;
};

#endif
