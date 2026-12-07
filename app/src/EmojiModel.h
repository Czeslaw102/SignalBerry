#ifndef SIGNALBERRY_EMOJIMODEL_H
#define SIGNALBERRY_EMOJIMODEL_H

#include "EmojiUsage.h"
#include <bb/cascades/DataModel>
#include <QList>
#include <QSet>

class EmojiModel : public bb::cascades::DataModel {
    Q_OBJECT
public:
    explicit EmojiModel(QObject *parent = 0);
    int childCount(const QVariantList &path);
    bool hasChildren(const QVariantList &path);
    QString itemType(const QVariantList &path);
    QVariant data(const QVariantList &path);

    Q_INVOKABLE void use(const QString &emoji);
    Q_INVOKABLE void refresh(const QString &owner);
    Q_INVOKABLE QVariantList groups() const;

private:
    QStringList titles;
    QStringList icons;
    QList<QStringList> entries;
    QSet<QString> known;
    EmojiUsage usage;
    bool resourcesRegistered;
};

#endif
