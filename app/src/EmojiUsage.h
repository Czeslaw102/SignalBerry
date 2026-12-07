#ifndef SIGNALBERRY_EMOJIUSAGE_H
#define SIGNALBERRY_EMOJIUSAGE_H

#include <QSettings>
#include <QStringList>
#include <QVariantMap>

class EmojiUsage {
public:
    explicit EmojiUsage(const QString &path);
    void setAccount(const QString &owner);
    void use(const QString &emoji);
    QStringList frequent(int limit) const;

private:
    QSettings settings;
    QString group;
    QVariantMap usage;
    quint64 sequence;
};

#endif
