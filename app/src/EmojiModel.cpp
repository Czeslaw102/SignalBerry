// Categorized PNG grid adapted from HyperBerry by Andrea Faggin (GPL-3.0).
#include "EmojiModel.h"
#include "NativeImage.h"
#include "emojiTable.h"

#include <QDir>
#include <QFile>
#include <QImage>
#include <QResource>
#include <QVector>

namespace {
QVariant image(const QString &emoji)
{
    const uint codePoint = emoji.toUcs4().value(0);
    QFile file(":/signalberry/emoji/" + QString::number(codePoint, 16) + ".png");
    if (!file.open(QIODevice::ReadOnly))
        return QVariant();
    return cascadesImage(QImage::fromData(file.readAll(), "PNG"));
}
}

EmojiModel::EmojiModel(QObject *parent)
    : DataModel(parent), usage(QDir::homePath() + "/signalberry-emoji.ini"), resourcesRegistered(false)
{
    titles << tr("Najczęściej używane") << tr("Twarze i emocje") << tr("Ludzie")
           << tr("Zwierzęta i natura") << tr("Jedzenie i napoje") << tr("Podróże i miejsca")
           << tr("Aktywności") << tr("Przedmioty") << tr("Symbole") << tr("Flagi");
    icons << QString::fromUtf8("🕘");
    entries << QStringList();
    for (unsigned i = 0; i < sizeof(kEmojiTable) / sizeof(kEmojiTable[0]); ++i) {
        icons << QString::fromUtf8(kEmojiTable[i].icon);
        const QStringList group = QString::fromUtf8(kEmojiTable[i].emoji).split(' ');
        entries << group;
        for (int j = 0; j < group.size(); ++j)
            known.insert(group[j]);
    }
}

int EmojiModel::childCount(const QVariantList &path)
{
    if (path.isEmpty())
        return entries.size();
    if (path.size() == 1)
        return entries.value(path[0].toInt()).size();
    return 0;
}

bool EmojiModel::hasChildren(const QVariantList &path)
{
    return childCount(path) > 0;
}

QString EmojiModel::itemType(const QVariantList &path)
{
    return path.size() == 1 ? "header" : "item";
}

QVariant EmojiModel::data(const QVariantList &path)
{
    const int group = path.value(0).toInt();
    if (path.size() == 1)
        return titles.value(group);
    const QString emoji = entries.value(group).value(path.value(1).toInt());
    QVariantMap row;
    row["emoji"] = emoji;
    row["image"] = image(emoji);
    return row;
}

void EmojiModel::use(const QString &emoji)
{
    if (known.contains(emoji))
        usage.use(emoji);
}

void EmojiModel::refresh(const QString &owner)
{
    if (!resourcesRegistered) {
        const QString path = QDir::current().absoluteFilePath("app/native/assets/emoji.rcc");
        resourcesRegistered = QResource::registerResource(path);
        if (!resourcesRegistered)
            qWarning("SignalBerry: cannot load emoji.rcc");
    }
    usage.setAccount(owner);
    const QStringList ranked = usage.frequent(27);
    QStringList valid;
    for (int i = 0; i < ranked.size(); ++i) {
        if (known.contains(ranked[i]))
            valid << ranked[i];
    }
    if (entries[0] != valid) {
        entries[0] = valid;
        emit itemsChanged(bb::cascades::DataModelChangeType::Init);
    }
}

QVariantList EmojiModel::groups() const
{
    QVariantList groups;
    for (int i = 0; i < icons.size(); ++i) {
        QVariantMap group;
        group["title"] = titles.value(i);
        group["image"] = image(icons[i]);
        groups << group;
    }
    return groups;
}
