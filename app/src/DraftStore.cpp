#include "DraftStore.h"

#include <QRegExp>

namespace {
QString draftKey(const QString &owner, const QString &peer)
{
    const QRegExp account("[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}");
    if (!account.exactMatch(owner) ||
        !account.exactMatch(peer.startsWith("PNI:", Qt::CaseInsensitive) ? peer.mid(4) : peer))
        return QString();
    return "drafts/" + owner.toLower() + "/" + peer.toLower();
}
}

DraftStore::DraftStore(const QString &path)
    : settings(path, QSettings::IniFormat), counter(0)
{
}

QString DraftStore::text(const QString &owner, const QString &peer) const
{
    const QString key = draftKey(owner, peer);
    return key.isEmpty() ? QString() : settings.value(key).toString();
}

bool DraftStore::save(const QString &owner, const QString &peer, const QString &text)
{
    const QString key = draftKey(owner, peer);
    if (key.isEmpty() || settings.value(key).toString() == text)
        return false;
    revisions.insert(key, ++counter);
    if (text.isEmpty())
        settings.remove(key);
    else
        settings.setValue(key, text);
    return true;
}

quint64 DraftStore::revision(const QString &owner, const QString &peer) const
{
    return revisions.value(draftKey(owner, peer));
}

bool DraftStore::clearSent(const QString &owner, const QString &peer, const QString &text, quint64 revision)
{
    // A request may finish after this chat has closed and a newer draft has been typed.
    return !text.isEmpty() && this->revision(owner, peer) == revision &&
           this->text(owner, peer) == text && save(owner, peer, QString());
}

void DraftStore::sync()
{
    settings.sync();
}
