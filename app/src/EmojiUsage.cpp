#include "EmojiUsage.h"

#include <QList>
#include <QUuid>
#include <algorithm>

namespace {
struct Entry {
    QString emoji;
    quint64 uses;
    quint64 last;
};

bool moreFrequent(const Entry &a, const Entry &b)
{
    if (a.uses != b.uses)
        return a.uses > b.uses;
    return a.last > b.last;
}
}

EmojiUsage::EmojiUsage(const QString &path)
    : settings(path, QSettings::IniFormat), sequence(0)
{
}

void EmojiUsage::setAccount(const QString &owner)
{
    const QUuid id(owner);
    const QString next = id.isNull() ? QString() : "usage/" + id.toString();
    if (group == next)
        return;
    group = next;
    usage = group.isEmpty() ? QVariantMap() : settings.value(group).toMap();
    sequence = 0;
    for (QVariantMap::const_iterator it = usage.constBegin(); it != usage.constEnd(); ++it)
        sequence = qMax(sequence, it.value().toList().value(1).toULongLong());
}

void EmojiUsage::use(const QString &emoji)
{
    if (group.isEmpty() || emoji.isEmpty())
        return;
    const quint64 count = usage.value(emoji).toList().value(0).toULongLong();
    usage.insert(emoji, QVariantList() << QVariant::fromValue(count + 1) << QVariant::fromValue(++sequence));
    settings.setValue(group, usage);
}

QStringList EmojiUsage::frequent(int limit) const
{
    QList<Entry> ranked;
    for (QVariantMap::const_iterator it = usage.constBegin(); it != usage.constEnd(); ++it) {
        const QVariantList stats = it.value().toList();
        if (stats.size() != 2)
            continue;
        const Entry entry = {it.key(), stats[0].toULongLong(), stats[1].toULongLong()};
        ranked.append(entry);
    }
    std::sort(ranked.begin(), ranked.end(), moreFrequent);
    QStringList recent;
    for (int i = 0; i < qMin(limit, ranked.size()); ++i)
        recent.append(ranked[i].emoji);
    return recent;
}
