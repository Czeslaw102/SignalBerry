#include "Bridge.h"

#include <QSet>
#include <QUrl>
#include <bb/system/InvokeQueryTargetsReply>
#include <bb/system/InvokeQueryTargetsRequest>
#include <bb/system/InvokeTargetReply>

using namespace bb::system;

namespace {
const char browserTarget[] = "sys.browser";
const char tubeTarget[] = "doctorrokter.BBTube.OPEN";
const char openAction[] = "bb.action.OPEN";

QUrl webAddress(const QUrl &href, const QString &text)
{
    const QString address = text.trimmed();
    QUrl url = href.isEmpty() ? QUrl(address, QUrl::StrictMode) : href;
    if (url.isRelative()) {
        url = QUrl("https://" + address, QUrl::StrictMode);
        if (!url.host().contains('.'))
            return QUrl();
    }
    if (!url.isValid() || url.host().isEmpty() || !url.userInfo().isEmpty() ||
        (url.scheme() != "http" && url.scheme() != "https"))
        return QUrl();
    return url;
}

bool isYouTubeVideo(const QUrl &url)
{
    const QString host = url.host();
    const QString path = url.path();
    if (host == "youtu.be")
        return path.size() > 1;
    if (host != "youtube.com" && host != "www.youtube.com" &&
        host != "m.youtube.com" && host != "music.youtube.com")
        return false;
    return path == "/watch" || path == "/attribution_link" || path.startsWith("/shorts/") ||
        path.startsWith("/live/") || path.startsWith("/embed/") || path.startsWith("/v/");
}
}

bool Bridge::openWebLink(const QUrl &href, const QString &text, const QString &youtubeTarget,
                         const QString &webTarget)
{
    const QUrl url = webAddress(href, text);
    if (url.isEmpty())
        return false;
    const QString target = isYouTubeVideo(url)
        ? (youtubeTarget.isEmpty() ? QString(tubeTarget) : youtubeTarget)
        : (webTarget.isEmpty() ? QString(browserTarget) : webTarget);
    invokeWebLink(url, target);
    return true;
}

void Bridge::invokeWebLink(const QUrl &url, const QString &target)
{
    InvokeRequest request;
    request.setTarget(target);
    request.setAction(openAction);
    request.setUri(url);
    const bool useBrowserFallback = target != browserTarget;
    InvokeTargetReply *reply = invoker.invoke(request);
    if (!reply) {
        if (useBrowserFallback)
            invokeWebLink(url, browserTarget);
        else
            emit webLinkError();
        return;
    }
    reply->setParent(this);
    if (useBrowserFallback)
        reply->setProperty("browserFallback", url);
    connect(reply, SIGNAL(finished()), this, SLOT(webLinkFinished()));
}

void Bridge::webLinkFinished()
{
    InvokeTargetReply *reply = qobject_cast<InvokeTargetReply *>(sender());
    if (!reply) return;
    const bool opened = reply->error() == InvokeReplyError::None;
    const QUrl fallback = reply->property("browserFallback").toUrl();
    reply->deleteLater();
    if (opened) return;
    if (!fallback.isEmpty())
        invokeWebLink(fallback, browserTarget);
    else
        emit webLinkError();
}

void Bridge::refreshLinkApps(bool youtube)
{
    bool &pending = youtube ? m_youtubeQueryPending : m_webQueryPending;
    if (pending) return;
    InvokeQueryTargetsRequest request;
    request.setTargetTypes(InvokeTarget::Application);
    request.setAction(openAction);
    // The Invocation Framework matches these URIs against installed apps locally.
    request.setUri(youtube ? "https://www.youtube.com/watch?v=00000000000" : "https://example.com/");
    InvokeQueryTargetsReply *reply = invoker.queryTargets(request);
    if (!reply) return;
    pending = true;
    reply->setProperty("youtubeLinks", youtube);
    reply->setParent(this);
    connect(reply, SIGNAL(finished()), this, SLOT(linkAppsFinished()));
}

void Bridge::linkAppsFinished()
{
    InvokeQueryTargetsReply *reply = qobject_cast<InvokeQueryTargetsReply *>(sender());
    if (!reply) return;
    const bool youtube = reply->property("youtubeLinks").toBool();
    (youtube ? m_youtubeQueryPending : m_webQueryPending) = false;
    QVariantList apps;
    QSet<QString> seen;
    seen.insert(browserTarget);
    seen.insert(tubeTarget);
    foreach (const InvokeAction &action, reply->actions()) {
        foreach (const InvokeTarget &target, action.targets()) {
            const QString name = target.name();
            if (name.isEmpty() || seen.contains(name))
                continue;
            seen.insert(name);
            QVariantMap app;
            app["target"] = name;
            app["label"] = target.label().isEmpty() ? name : target.label();
            apps.append(app);
        }
    }
    reply->deleteLater();
    QVariantList &installed = youtube ? m_youtubeApps : m_webApps;
    if (apps == installed) return;
    installed = apps;
    if (youtube)
        emit youtubeAppsChanged();
    else
        emit webAppsChanged();
}
