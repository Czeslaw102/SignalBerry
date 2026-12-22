#include "Bridge.h"
#include "Diagnostics.h"
#include "NativeImage.h"

#include <bb/data/JsonDataAccess>
#include <bb/system/InvokeRequest>
#include <bb/system/InvokeReplyError>
#include <bb/system/InvokeTargetReply>
#include <bb/cascades/Application>
#include <bb/cascades/Window>
#include <bb/system/Clipboard>
#include <QDateTime>
#include <QDir>
#include <QFile>
#include <QFileInfo>
#include <QImageReader>
#include <QLocalSocket>
#include <QPainter>
#include <QRegExp>
#include <QTemporaryFile>
#include <QTimer>

using namespace bb::system;

namespace {
const int backupConnectTimeout = 15000;
const int backupReconnectInterval = 450;

bool backupRequest(const QString &op) {
    return op == "createBackup" || op == "restoreBackup" ||
        op == "importSignalBackup" || op == "exportSignalBackup";
}

bool traceRequest(const QString &op) {
    return op == "answerCall" || op == "endCall" || op == "openHubChat" || op == "history" || op == "messageInfo" || op == "contacts" || op == "send" || op == "forward" ||
        op == "photo" || op == "video" || op == "voice" || op == "videoPoster" || op == "avatar" ||
        op == "download" || op == "link" || op == "edit" || op == "deleteLocal" ||
        op == "deleteAll" || op == "read" || backupRequest(op);
}
}

Bridge::Bridge(const QString &language, QObject *parent)
    : QObject(parent), m_language(language), cardMode(invoker.startupMode() == ApplicationStartupMode::InvokeCard),
      cardShown(false), m_youtubeQueryPending(false), m_webQueryPending(false), workerTried(false),
      foreground(!cardMode), ipcFailureLogged(false), backendPid(0),
      activeRequests(0), videoWindowCounter(0), counter(0), lastHeartbeat(0),
      drafts(QDir::homePath() + "/signalberry-drafts.ini") {
    // Qt 4 leaves default-constructed QElapsedTimers uninitialized.
    lastLaunch.invalidate();
    launchWindow.invalidate();
    workerLaunch.invalidate();
    uiAge.start();
    heartbeatTimer.setInterval(15000);
    connect(&heartbeatTimer, SIGNAL(timeout()), this, SLOT(heartbeat()));
    heartbeatTimer.start();
    draftTimer.setSingleShot(true);
    draftTimer.setInterval(450);
    connect(&draftTimer, SIGNAL(timeout()), this, SLOT(flushDrafts()));
    bb::cascades::Application *app = bb::cascades::Application::instance();
    connect(app, SIGNAL(fullscreen()), this, SLOT(appShown()));
    connect(app, SIGNAL(thumbnail()), this, SLOT(appHidden()));
    connect(app, SIGNAL(invisible()), this, SLOT(appHidden()));
    connect(app, SIGNAL(asleep()), this, SLOT(appHidden()));
    connect(app, SIGNAL(awake()), this, SLOT(appAwake()));
    connect(&invoker, SIGNAL(invoked(const bb::system::InvokeRequest &)),
            this, SLOT(invoked(const bb::system::InvokeRequest &)));
    if (cardMode)
        connect(&invoker, SIGNAL(cardPooled(const bb::system::CardDoneMessage &)),
                this, SLOT(cardPooled(const bb::system::CardDoneMessage &)));
    worker.setProcessChannelMode(QProcess::MergedChannels);
    connect(&worker, SIGNAL(finished(int,QProcess::ExitStatus)),
            this, SLOT(workerFinished(int,QProcess::ExitStatus)));
    connect(&worker, SIGNAL(error(QProcess::ProcessError)), this, SLOT(workerError(QProcess::ProcessError)));
}

Bridge::~Bridge() {
    Diagnostics::event("ui closing bridge");
    worker.disconnect(this);
    if (worker.state() != QProcess::NotRunning) {
        worker.terminate();
        if (!worker.waitForFinished(1200)) {
            worker.kill();
            worker.waitForFinished(500);
        }
    }
}

bool Bridge::isForeground() const { return foreground; }

QString Bridge::exportLogs() {
    heartbeat();
    return Diagnostics::exportLogs();
}

void Bridge::tracePage(const QString &stage, QObject *page, int depth) {
    if (stage != "push" && stage != "top" && stage != "pushed" && stage != "popped" &&
        stage != "retire" && stage != "emoji-open" && stage != "emoji-close" &&
        stage != "chat-open" && stage != "chat-parked")
        return;
    QString kind = page ? page->objectName() : QString("none");
    if (kind != "conversations" && kind != "contacts" && kind != "forward" && kind != "chat" &&
        kind != "photo" && kind != "video" && kind != "settings" && kind != "profile" &&
        kind != "safety" && kind != "none")
        kind = "other";
    Diagnostics::event(QString("ui nav stage=%1 page=%2 depth=%3").arg(stage, kind).arg(depth));
}

void Bridge::traceModel(bool begin, int previous, int next, int preserved) {
    Diagnostics::event(QString("ui chat_model phase=%1 previous=%2 next=%3 prefix=%4")
                       .arg(begin ? "begin" : "end").arg(previous).arg(next).arg(preserved));
}

void Bridge::heartbeat() {
    if (!Diagnostics::enabled())
        return;
    const qint64 now = uiAge.elapsed();
    const qint64 gap = now - lastHeartbeat;
    if (!foreground && gap < 59000)
        return;
    lastHeartbeat = now;
    Diagnostics::event(QString("ui heartbeat uptime_ms=%1 gap_ms=%2 foreground=%3 ipc=%4 backend_pid=%5 %6")
                       .arg(now).arg(gap).arg(foreground ? 1 : 0).arg(activeRequests).arg(backendPid)
                       .arg(Diagnostics::memory()));
}

void Bridge::appShown() {
    if (cardMode && !cardShown) return;
    if (!foreground) {
        foreground = true;
        drafts.sync();
        Diagnostics::event("ui foreground");
        heartbeat();
        emit foregroundChanged();
    }
}

void Bridge::appHidden() {
    if (foreground) {
        foreground = false;
        Diagnostics::event("ui background");
        flushDrafts();
        emit foregroundChanged();
    }
}

void Bridge::appAwake() {
    if (bb::cascades::Application::instance()->isFullscreen())
        appShown();
}

void Bridge::invoked(const InvokeRequest &request) {
    if (request.action() != "bb.action.OPEN" && request.action() != "bb.action.VIEW")
        return;
    const QString target = cardMode ? "org.signalberry.client.card" : "org.signalberry.client.chat";
    if ((!request.target().isEmpty() && request.target() != target) ||
        (!request.mimeType().isEmpty() && request.mimeType() != "application/vnd.signalberry.chat" &&
         request.mimeType() != "application/vnd.signalberry.call"))
        return;
    if (cardMode) {
        cardShown = true;
        drafts.sync();
        appShown();
    }
    const QUrl url = request.uri();
    const QString uuid("[0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}");
    if (url.scheme() == "signalberry" && url.host() == "chat") {
        const QRegExp groupPath("^/(" + uuid + ")/group:([A-Za-z0-9_-]{43})$");
        const QRegExp path("^/(" + uuid + ")/(PNI:)?(" + uuid + ")$");
        if (groupPath.exactMatch(url.path()))
            emit notificationOpened(groupPath.cap(1).toLower(), "group:" + groupPath.cap(2));
        else if (path.exactMatch(url.path())) {
            const QString owner = path.cap(1).toLower();
            const QString peer = path.cap(2) + path.cap(3).toLower();
            const QString token = url.queryItemValue("call");
            if (QRegExp("[0-9]{1,20}").exactMatch(token))
                emit callNotificationOpened(owner, peer, token);
            else
                emit notificationOpened(owner, peer);
        }
    } else if (url.scheme() == "pim" || url.scheme() == "data" || url.isEmpty()) {
        const QRegExp item("(?:^|[^A-Za-z0-9_])signalberry_(?:chat|call)_(" + uuid + ")_(pni_)?(" + uuid + ")(?![A-Za-z0-9_-])");
        const QRegExp callItem("(?:^|[^A-Za-z0-9_])signalberry_call_(" + uuid + ")_(pni_)?(" + uuid + ")[.](missed[.])?([0-9]{1,20})(?![A-Za-z0-9_.-])");
        const QRegExp groupItem("(?:^|[^A-Za-z0-9_])signalberry_chat_(" + uuid + ")_group_([A-Za-z0-9_-]{43})(?![A-Za-z0-9_-])");
        const QString payload = QUrl::fromPercentEncoding(url.toEncoded()).left(4096) +
            " " + QUrl::fromPercentEncoding(request.data().left(4096));
        if (callItem.indexIn(payload) >= 0) {
            const QString owner = callItem.cap(1).toLower();
            const QString peer = callItem.cap(2).isEmpty() ? callItem.cap(3).toLower() : "PNI:" + callItem.cap(3).toLower();
            const QString token = callItem.cap(5);
            if (callItem.cap(4).isEmpty()) {
                if (cardMode) openFromHub(owner, peer, token);
                else emit callNotificationOpened(owner, peer, token);
            } else if (cardMode) {
                emit hubMissedCallOpened(owner, peer, token);
            } else {
                QVariantMap call;
                call.insert("owner", owner);
                call.insert("peer", peer);
                call.insert("token", token);
                this->request("missedCallOpened", call);
                emit notificationOpened(owner, peer);
            }
        } else if (groupItem.indexIn(payload) >= 0) {
            emit notificationOpened(groupItem.cap(1).toLower(), "group:" + groupItem.cap(2));
        } else if (item.indexIn(payload) >= 0) {
            const QString peer = item.cap(2).isEmpty() ? item.cap(3).toLower() : "PNI:" + item.cap(3).toLower();
            emit notificationOpened(item.cap(1).toLower(), peer);
        }
    }
}

void Bridge::cardPooled(const CardDoneMessage &) {
    cardShown = false;
    appHidden();
    emit hubCardPooled();
}

void Bridge::closeHubCard() {
    if (!cardMode) return;
    CardDoneMessage message;
    message.setReason("Done");
    invoker.sendCardDone(message);
}

void Bridge::openFromHub(const QString &owner, const QString &peer, const QString &token) {
    if (!cardMode) return;
    QUrl uri("signalberry://chat/" + owner + "/" + peer);
    if (!token.isEmpty()) uri.addQueryItem("call", token);
    InvokeRequest request;
    request.setTarget("org.signalberry.client.chat");
    request.setAction("bb.action.OPEN");
    request.setMimeType("application/vnd.signalberry.chat");
    request.setUri(uri);
    InvokeTargetReply *reply = invoker.invoke(request);
    if (!reply) {
        emit hubOpenError();
        return;
    }
    reply->setParent(this);
    connect(reply, SIGNAL(finished()), this, SLOT(hubOpenFinished()));
}

void Bridge::hubOpenFinished() {
    InvokeTargetReply *reply = qobject_cast<InvokeTargetReply *>(sender());
    if (!reply) return;
    if (reply->error() == InvokeReplyError::None) closeHubCard();
    else emit hubOpenError();
    reply->deleteLater();
}

void Bridge::copyText(const QString &text) {
    bb::system::Clipboard clipboard;
    clipboard.insert("text/plain", text.toUtf8());
}

QString Bridge::messageDisplayText(const QString &text, int footerCells) const {
    // Adapted from HyperBerry's MessageCard. Braille blanks take space in the
    // label, letting Cascades wrap the footer reservation as a single run.
    QString display = text;
    display.remove(QChar(0x20e3));
    if (footerCells > 0) {
        display.append(text.section('\n', -1).isRightToLeft() ? QChar('\n') : QChar(' '));
        display.append(QString(footerCells, QChar(0x2800)));
    }
    return display;
}

QString Bridge::draftText(const QString &owner, const QString &peer) const {
    return drafts.text(owner, peer);
}

void Bridge::saveDraft(const QString &owner, const QString &peer, const QString &text) {
    if (!drafts.save(owner, peer, text))
        return;
    if (!draftTimer.isActive())
        draftTimer.start();
    emit draftChanged(owner, peer);
}

void Bridge::flushDrafts() {
    draftTimer.stop();
    drafts.sync();
}

bool Bridge::hasFile(const QString &path) const {
    return QFileInfo(path).isFile();
}

QString Bridge::voiceRecordingPath() const {
    const QDir dir(QDir::homePath() + "/signalberry/voice-recordings");
    if (!dir.mkpath(".")) return QString();
    const QDateTime expiry = QDateTime::currentDateTime().addDays(-1);
    foreach (const QFileInfo &file, dir.entryInfoList(QStringList() << "note-*.wav", QDir::Files)) {
        if (file.lastModified() < expiry) QFile::remove(file.absoluteFilePath());
    }
    // Reserve a unique name and let the native recorder create the WAV.
    QTemporaryFile file(dir.filePath("note-XXXXXX.wav"));
    return file.open() ? file.fileName() : QString();
}

void Bridge::discardVoiceRecording(const QString &path) const {
    const QFileInfo file(path);
    if (file.absolutePath() == QDir::homePath() + "/signalberry/voice-recordings" &&
        file.fileName().startsWith("note-") && file.fileName().endsWith(".wav"))
        QFile::remove(path);
}

void Bridge::keepVoiceRecorderAwake(bool recording) const {
    bb::cascades::Application *app = bb::cascades::Application::instance();
    if (app && app->mainWindow())
        app->mainWindow()->setScreenIdleMode(recording ? bb::cascades::ScreenIdleMode::KeepAwake
                                                     : bb::cascades::ScreenIdleMode::Normal);
}

// The rounded bars follow HyperBerry's Waveform.cpp (GPL-3.0).
QVariant Bridge::voiceWaveform(const QString &encoded, int played, const QString &quiet, const QString &accent) const {
    const QByteArray samples = encoded.size() <= 136 ? QByteArray::fromBase64(encoded.toLatin1()) : QByteArray();
    const int bars = 32, step = 12, height = 45;
    QImage image((bars - 1) * step + step / 2, height, QImage::Format_ARGB32_Premultiplied);
    image.fill(0);
    QPainter painter(&image);
    painter.setRenderHint(QPainter::Antialiasing);
    painter.setPen(Qt::NoPen);
    const QColor colors[] = { QColor(quiet), QColor(accent) };
    for (int i = 0; i < bars; ++i) {
        const int start = i * samples.size() / bars;
        const int end = qMin(samples.size(), qMax(start + 1, (i + 1) * samples.size() / bars));
        int peak = 0;
        for (int j = start; j < end; ++j)
            peak = qMax(peak, int(static_cast<unsigned char>(samples.at(j))));
        const int h = qMax(6, peak * height / 255);
        painter.setBrush(colors[i < played]);
        painter.drawRoundedRect(QRectF(i * step, (height - h) / 2.0, step / 2, h), 2, 2);
    }
    painter.end();
    return cascadesImage(image);
}

QVariant Bridge::preview(const QString &path, int limit, bool square) const {
    const QString file = QFileInfo(path).canonicalFilePath();
    const QString base = QDir(QDir::homePath() + "/signalberry").canonicalPath();
    if (base.isEmpty() || (!file.startsWith(base + "/photos/") && !file.startsWith(base + "/avatars/") &&
                           !file.startsWith(base + "/group-avatars/")))
        return QVariant();

    QImageReader reader(file);
    reader.setDecideFormatFromContent(true);
    const QSize source = reader.size();
    const QByteArray format = reader.format().toLower();
    if (!source.isValid() || source.width() > 16384 || source.height() > 16384)
        return QVariant();
    // Qt's JPEG reader scales in the decoder. Other BB10 plugins may decode the
    // full bitmap first, so apply a lower allocation limit to those formats.
    const bool jpeg = format == "jpeg" || format == "jpg";
    const qint64 pixels = qint64(source.width()) * source.height();
    if (pixels > (jpeg ? 64 : 12) * 1024 * 1024)
        return QVariant();
    limit = qBound(32, limit, 1440);
    QSize scaled = source;
    if (scaled.width() > limit || scaled.height() > limit)
        scaled.scale(QSize(limit, limit), Qt::KeepAspectRatio);
    reader.setScaledSize(scaled.expandedTo(QSize(1, 1)));
    QImage image = reader.read();
    if (image.isNull()) return QVariant();
    if (square) {
        const int side = qMin(image.width(), image.height());
        image = image.copy((image.width() - side) / 2, (image.height() - side) / 2, side, side);
    }
    return cascadesImage(image);
}

QVariant Bridge::sendingIcon() {
    if (!m_sendingIcon.isValid())
        m_sendingIcon = cascadesImage(QImage(":/signalberry/clock.png"));
    return m_sendingIcon;
}

QString Bridge::request(const QString &operation, QVariantMap args) {
    return queueRequest(operation, args, 0);
}

QVariantMap Bridge::queueMessage(const QVariantMap &args) {
    qint64 queuedAt = 0;
    QVariantMap message;
    QVariantMap request = args;
    request["reportProgress"] = true;
    message["id"] = queueRequest("send", request, &queuedAt);
    message["sent"] = queuedAt;
    return message;
}

bool Bridge::cancelVideo(const QString &id) {
    const QList<QLocalSocket*> sockets = findChildren<QLocalSocket*>();
    foreach (QLocalSocket *socket, sockets) {
        if (socket->property("id").toString() != id || socket->property("done").toBool())
            continue;
        const QVariantMap args = socket->property("args").toMap();
        if (args.value("videoCompression").toString().isEmpty() || socket->state() != QLocalSocket::ConnectedState)
            return false;
        if (socket->write("!", 1) != 1)
            return false;
        socket->setProperty("videoCancelRequested", true);
        socket->flush();
        return true;
    }
    return false;
}

void Bridge::cancelOpenRequest(const QString &id) {
    const QList<QLocalSocket*> sockets = findChildren<QLocalSocket*>();
    foreach (QLocalSocket *socket, sockets) {
        const QString operation = socket->property("op").toString();
        if (socket->property("id").toString() == id && (operation == "startCallTest" || operation == "voice" || backupRequest(operation)) &&
                !socket->property("done").toBool()) {
            finish(socket, QVariant(), QString());
            socket->abort();
            return;
        }
    }
}

QString Bridge::queueRequest(const QString &operation, QVariantMap args, qint64 *queuedAt) {
    QLocalSocket *s = new QLocalSocket(this);
    QString id = QString::number(++counter);
    s->setProperty("id", id);
    s->setProperty("op", operation);
    s->setProperty("startedAt", uiAge.elapsed());
    ++activeRequests;
    if (traceRequest(operation))
        Diagnostics::event(QString("ui ipc begin id=%1 op=%2 pending=%3").arg(id, operation).arg(activeRequests));
    args["op"] = operation;
    args["language"] = m_language;
    if (operation == "send" || operation == "forward") {
        const qint64 sent = QDateTime::currentMSecsSinceEpoch();
        args["queuedAt"] = sent;
        if (queuedAt) *queuedAt = sent;
    }
    if (operation == "send") {
        const QString owner = args.value("owner").toString();
        const QString peer = args.value("peer").toString();
        const QString text = args.value("text").toString();
        if (!text.isEmpty() && drafts.text(owner, peer) == text) {
            s->setProperty("draftOwner", owner);
            s->setProperty("draftPeer", peer);
            s->setProperty("draftText", text);
            s->setProperty("draftRevision", drafts.revision(owner, peer));
        }
    }
    // Qt Quick passes numeric values as doubles. JSON integers are part of the IPC contract.
    if (args.contains("value")) args["value"] = args["value"].toInt();
    if (args.contains("before")) args["before"] = args["before"].toLongLong();
    if (args.contains("attachment")) args["attachment"] = args["attachment"].toLongLong();
    if (args.contains("message")) args["message"] = args["message"].toLongLong();
    if (args.contains("through")) args["through"] = args["through"].toLongLong();
    if (args.contains("cursor")) args["cursor"] = args["cursor"].toLongLong();
    if (args.contains("floor")) args["floor"] = args["floor"].toLongLong();
    if (args.contains("around")) args["around"] = args["around"].toLongLong();
    if (args.contains("read")) {
        QVariantList stamps = args["read"].toList();
        for (int i = 0; i < stamps.size(); ++i) stamps[i] = stamps[i].toLongLong();
        args["read"] = stamps;
    }
    s->setProperty("args", args);
    connect(s, SIGNAL(connected()), this, SLOT(connected()));
    connect(s, SIGNAL(readyRead()), this, SLOT(received()));
    connect(s, SIGNAL(error(QLocalSocket::LocalSocketError)), this, SLOT(ended()));
    connect(s, SIGNAL(disconnected()), this, SLOT(ended()));
    QTimer *timeout = new QTimer(s);
    timeout->setSingleShot(true);
    connect(timeout, SIGNAL(timeout()), this, SLOT(timedOut()));
    const bool transferring = (operation == "send" && !args.value("path").toString().isEmpty()) ||
        operation == "forward" || operation == "download" || (operation == "video" && !args.value("automatic").toBool());
    const bool voiceRequest = operation == "voice" || (operation == "send" && args.value("voice").toBool());
    if (backupRequest(operation)) {
        timeout->setObjectName("backupConnectTimeout");
        timeout->start(backupConnectTimeout);
        QTimer *retry = new QTimer(s);
        retry->setObjectName("backupReconnect");
        retry->setSingleShot(true);
        retry->setInterval(backupReconnectInterval);
        connect(retry, SIGNAL(timeout()), this, SLOT(reconnectBackup()));
    } else if (operation != "startCallTest" && !voiceRequest) {
        const bool readingChat = operation == "contacts" || operation == "history";
        timeout->start(transferring ? 920000 : (operation == "status" || operation == "openHubChat") ? 5000 : readingChat ? 30000 : 190000);
    }
    // Some Qt 4 socket errors arrive inside connectToServer. Queue the connection so the
    // page has the request id before it can receive a reply.
    QMetaObject::invokeMethod(this, "openSocket", Qt::QueuedConnection, Q_ARG(QObject*, s));
    return id;
}

void Bridge::openSocket(QObject *obj) {
    QLocalSocket *s = qobject_cast<QLocalSocket*>(obj);
    if (!s->property("done").toBool()) s->connectToServer(QDir::homePath() + "/signalberry/ipc");
}

void Bridge::reconnectBackup() {
    QLocalSocket *s = qobject_cast<QLocalSocket*>(sender()->parent());
    if (s && !s->property("done").toBool() && !s->property("backupSent").toBool() &&
            s->state() == QLocalSocket::UnconnectedState)
        openSocket(s);
}

void Bridge::connected() {
    QLocalSocket *s = qobject_cast<QLocalSocket*>(sender());
    bb::data::JsonDataAccess json;
    QByteArray buffer;
    const QString operation = s->property("op").toString();
    if (backupRequest(operation)) {
        if (s->property("done").toBool() || s->property("backupSent").toBool()) return;
        s->findChild<QTimer*>("backupConnectTimeout")->stop();
        s->findChild<QTimer*>("backupReconnect")->stop();
        s->setProperty("backupSent", true);
    }
    if (operation == "watchTimeline") s->findChild<QTimer*>()->stop();
    json.saveToBuffer(s->property("args"), &buffer);
    if (backupRequest(operation)) {
        s->setProperty("args", QVariant());
        if (json.hasError() || buffer.isEmpty()) {
            reportIPCFailure(s, "encode_failed");
            finish(s, QVariant(), tr("Nie udało się wysłać polecenia kopii zapasowej."));
            return;
        }
    }
    buffer.append('\n');
    const qint64 accepted = s->write(buffer);
    if (!backupRequest(operation) || s->property("done").toBool()) return;
    if (accepted != buffer.size()) {
        reportIPCFailure(s, "backup_write_failed");
        finish(s, QVariant(), tr("Nie udało się wysłać polecenia kopii zapasowej."));
        return;
    }
    Diagnostics::event(QString("ui backup request submitted op=%1").arg(operation));
}

void Bridge::received() {
    QLocalSocket *s = qobject_cast<QLocalSocket*>(sender());
    while (!s->property("done").toBool() && s->canReadLine()) {
        bb::data::JsonDataAccess json;
        const QVariantMap res = json.loadFromBuffer(s->readLine()).toMap();
        if (s->property("op").toString() == "watchTimeline" && res.value("changed").toBool()) {
            if (foreground) emit timelineChanged(res.value("epoch").toString(),
                res.value("revision").toLongLong(), res.value("peer").toString());
            continue;
        }
        if (!json.hasError() && res.contains("progress")) {
            const QVariantMap progress = res.value("progress").toMap();
            const QString stage = progress.value("stage").toString();
            if (stage != s->property("uploadStage").toString()) {
                s->setProperty("uploadStage", stage);
                if (stage == "preparing" || stage == "compressing" || stage == "uploadingOriginal" || stage == "uploading") {
                    Diagnostics::event(QString("ui video send stage=%1 bytes=%2")
                        .arg(stage).arg(progress.value("total").toLongLong()));
                }
            }
            emit uploadProgress(s->property("id").toString(), progress);
            continue;
        }
        const QVariant data = res.value("data");
        QString error = json.hasError() ? tr("Błąd odpowiedzi usługi.") : res.value("error").toString();
        const QString op = s->property("op").toString();
        if ((op == "status" || op == "openHubChat") && error.isEmpty()) {
            const QVariantMap status = op == "openHubChat"
                ? data.toMap().value("session").toMap() : data.toMap();
            const QString state = status.value("state").toString();
            if (state.isEmpty()) {
                error = tr("Usługa SignalBerry zwróciła niepełny stan.");
            } else {
                const int pid = status.value("pid").toInt();
                if (ipcFailureLogged || lastBackendState != state || backendPid != pid) {
                    backendPid = pid;
                    const QString knownState = state == "online" || state == "offline" || state == "unlinked" ||
                        state == "linking" || state == "starting" ? state : QString("other");
                    Diagnostics::event(QString("local service state=%1 backend_pid=%2").arg(knownState).arg(backendPid));
                    lastBackendState = state;
                    ipcFailureLogged = false;
                }
                if (timelineWatch.isEmpty() && !status.value("timelineEpoch").toString().isEmpty() && !status.value("owner").toString().isEmpty()) {
                    QVariantMap watch;
                    watch["epoch"] = status.value("timelineEpoch");
                    watch["cursor"] = status.value("revision");
                    timelineWatch = request("watchTimeline", watch);
                }
                launchWindow.invalidate();
                launchFailure.clear();
                workerFailure.clear();
                workerTried = false;
            }
        }
        if (!error.isEmpty())
            reportIPCFailure(s, json.hasError() ? "invalid_response" : "error_response");
        finish(s, data, error);
    }
}

void Bridge::finish(QObject *obj, const QVariant &data, const QString &error) {
    if (obj->property("done").toBool()) return;
    obj->setProperty("done", true);
    --activeRequests;
    const QString id = obj->property("id").toString();
    const QString op = obj->property("op").toString();
    if (traceRequest(op)) {
        const qint64 elapsed = uiAge.elapsed() - obj->property("startedAt").toLongLong();
        Diagnostics::event(QString("ui ipc end id=%1 op=%2 ok=%3 elapsed_ms=%4 pending=%5")
                           .arg(id, op).arg(error.isEmpty() ? 1 : 0).arg(elapsed).arg(activeRequests));
    }
    const QString owner = obj->property("draftOwner").toString();
    const QString peer = obj->property("draftPeer").toString();
    if (error.isEmpty() && !owner.isEmpty() &&
        drafts.clearSent(owner, peer, obj->property("draftText").toString(),
                         obj->property("draftRevision").toULongLong())) {
        flushDrafts();
        emit draftChanged(owner, peer);
        emit draftSent(owner, peer);
    }
    QVariant reply = data;
    if (!error.isEmpty() && obj->property("videoCancelRequested").toBool()) {
        QVariantMap cancelled = data.toMap();
        cancelled["cancelled"] = true;
        reply = cancelled;
    }
    if (op == "watchTimeline") timelineWatch.clear();
    else emit result(id, op, reply, error);
    obj->deleteLater();
}

void Bridge::ended() {
    QLocalSocket *s = qobject_cast<QLocalSocket*>(sender());
    if (s->canReadLine()) received();
    if (s->property("done").toBool()) return;
    const QString op = s->property("op").toString();
    if (backupRequest(op)) {
        const bool submitted = s->property("backupSent").toBool();
        if (!submitted) {
            QTimer *retry = s->findChild<QTimer*>("backupReconnect");
            if (!retry->isActive()) {
                reportIPCFailure(s, QString("connect_error_%1").arg(int(s->error())));
                launch();
                retry->start();
            }
        } else {
            reportIPCFailure(s, QString("backup_connection_lost_%1").arg(int(s->error())));
            finish(s, QVariant(), tr("Utracono połączenie z usługą SignalBerry podczas operacji na kopii."));
        }
        return;
    }
    reportIPCFailure(s, QString("socket_error_%1").arg(int(s->error())));
    if (op == "status" || op == "openHubChat") launch();
    finish(s, QVariant(), unavailable());
}

void Bridge::timedOut() {
    QLocalSocket *socket = qobject_cast<QLocalSocket*>(sender()->parent());
    if (socket->property("done").toBool()) return;
    const QString op = socket->property("op").toString();
    if (backupRequest(op)) {
        reportIPCFailure(socket, "backup_connect_timeout");
        finish(socket, QVariant(), tr("Nie udało się połączyć z usługą SignalBerry, aby uruchomić operację na kopii."));
        return;
    }
    const bool connected = socket->state() == QLocalSocket::ConnectedState;
    reportIPCFailure(socket, connected ? "reply_timeout" : "connect_timeout");
    if ((op == "status" && !connected) || op == "openHubChat") launch();
    finish(socket, QVariant(), tr("Usługa SignalBerry nie odpowiedziała na żądanie."));
}

void Bridge::reportIPCFailure(QObject *socket, const QString &reason) {
    const QString op = socket->property("op").toString();
    if (op == "status") {
        if (ipcFailureLogged)
            return;
        ipcFailureLogged = true;
    }
    Diagnostics::event(QString("local request op=%1 result=%2").arg(op, reason));
}

void Bridge::retirePage(QObject *page) {
    if (page && !page->property("signalBerryRetiring").toBool()) {
        page->setProperty("signalBerryRetiring", true);
        QTimer::singleShot(400, page, SLOT(deleteLater()));
    }
}

void Bridge::retryService() {
    launchWindow.invalidate();
    lastLaunch.invalidate();
    workerTried = worker.state() != QProcess::NotRunning;
    workerFailure.clear();
    launchFailure.clear();
}

void Bridge::launch() {
    if (worker.state() != QProcess::NotRunning)
        return;
    const bool firstAttempt = !launchWindow.isValid();
    if (firstAttempt) {
        launchWindow.start();
        lastLaunch.invalidate();
    }
    if (!firstAttempt && foreground && !workerTried &&
        (!launchFailure.isEmpty() || launchWindow.elapsed() >= 6500)) {
        launchWorker();
        return;
    }
    if (lastLaunch.isValid() && lastLaunch.elapsed() < 4000) return;
    lastLaunch.start();
    Diagnostics::event("local service start requested");
    InvokeRequest req;
    req.setTarget("org.signalberry.client.service");
    req.setAction("org.signalberry.client.START");
    req.setUri(QUrl("data://local"));
    InvokeTargetReply *reply = invoker.invoke(req);
    if (reply) {
        reply->setParent(this);
        connect(reply, SIGNAL(finished()), this, SLOT(invokeFinished()));
    } else {
        Diagnostics::event("local service start request unavailable");
    }
}

void Bridge::invokeFinished() {
    InvokeTargetReply *reply = qobject_cast<InvokeTargetReply *>(sender());
    if (!reply) return;
    const InvokeReplyError::Type error = reply->error();
    if (error == InvokeReplyError::None)
        launchFailure.clear();
    else {
        Diagnostics::event(QString("local service launch rejected code=%1").arg(int(error)));
        launchFailure = tr("BB10 nie uruchomił usługi SignalBerry (kod %1).").arg(int(error));
    }
    reply->deleteLater();
}

void Bridge::launchWorker() {
    workerTried = true;
    const QString nativeDir = QDir::current().absoluteFilePath("app/native");
    const QString program = nativeDir + "/signalberryd";
    const QFileInfo binary(program);
    if (!binary.isFile()) {
        Diagnostics::event("local service executable missing");
        workerFailure = tr("BB10 nie widzi pliku signalberryd w zainstalowanej paczce.");
        return;
    }
    if (!binary.isExecutable()) {
        Diagnostics::event("local service executable permission denied");
        workerFailure = tr("BB10 nie nadał plikowi signalberryd prawa wykonania.");
        return;
    }
    // Run only our bundled worker, in the application's existing sandbox.
    // The engine lock prevents it from competing with an already started service.
    QProcessEnvironment environment = QProcessEnvironment::systemEnvironment();
    environment.insert("LD_LIBRARY_PATH", nativeDir + "/lib:/usr/lib/qt4/lib");
    worker.setProcessEnvironment(environment);
    const QString home = QDir::homePath();
    workerLaunch.start();
    Diagnostics::event("local service starting as child");
    worker.start(program, QStringList() << "-foreground"
                 << "-data" << home + "/signalberry" << "-shared" << home + "/../shared", QIODevice::ReadOnly);
}

void Bridge::workerFinished(int code, QProcess::ExitStatus status) {
    Diagnostics::event(QString("local service child ended code=%1 crash=%2").arg(code).arg(status == QProcess::CrashExit));
    const QByteArray output = worker.readAll();
    if (output.contains("ldqnx") || output.contains("Could not resolve")) {
        workerFailure = tr("Program ładujący BB10 nie załadował bibliotek procesu signalberryd.");
        return;
    }
    if (status == QProcess::CrashExit)
        workerFailure = tr("Proces signalberryd zakończył się awarią.");
    else if (code != 0)
        workerFailure = tr("Proces signalberryd zakończył się podczas uruchamiania (kod %1).").arg(code);
}

void Bridge::workerError(QProcess::ProcessError error) {
    Diagnostics::event(QString("local service child process error=%1").arg(int(error)));
    if (error == QProcess::FailedToStart)
        workerFailure = tr("BB10 nie uruchomił pliku signalberryd w trybie zapasowym.");
}

QString Bridge::unavailable() const {
    QFile file(QDir::homePath() + "/signalberry/startup-error");
    if (file.open(QIODevice::ReadOnly)) {
        const QByteArray stage = file.read(32);
        if (stage == "database")
            return tr("Usługa SignalBerry nie otworzyła lokalnej bazy.");
        if (stage == "socket")
            return tr("Usługa SignalBerry nie otworzyła połączenia lokalnego.");
    }
    if (!workerFailure.isEmpty())
        return workerFailure;
    if (worker.state() != QProcess::NotRunning) {
        if (workerLaunch.elapsed() >= 10000)
            return tr("Proces signalberryd działa, ale nie odpowiada przez połączenie lokalne.");
        return tr("Uruchamiam proces zapasowy SignalBerry…");
    }
    if (!launchFailure.isEmpty())
        return launchFailure;
    return tr("Czekam na uruchomienie usługi SignalBerry przez BB10…");
}
