#ifndef SIGNALBERRY_BRIDGE_H
#define SIGNALBERRY_BRIDGE_H

#include "DraftStore.h"
#include <QObject>
#include <QTimer>
#include <QProcess>
#include <QVariant>
#include <QSize>
#include <QElapsedTimer>
#include <bb/system/InvokeManager>
#include <bb/system/InvokeRequest>
#include <bb/system/CardDoneMessage>

class Bridge : public QObject {
    Q_OBJECT
    Q_PROPERTY(bool foreground READ isForeground NOTIFY foregroundChanged)
    Q_PROPERTY(bool hubCard READ isHubCard CONSTANT)
    Q_PROPERTY(QVariantList youtubeApps READ youtubeApps NOTIFY youtubeAppsChanged)
    Q_PROPERTY(QVariantList webApps READ webApps NOTIFY webAppsChanged)
public:
    explicit Bridge(const QString &language, QObject *parent = 0);
    ~Bridge();
    bool isForeground() const;
    bool isHubCard() const { return cardMode; }
    Q_INVOKABLE void closeHubCard();
    Q_INVOKABLE void openFromHub(const QString &owner, const QString &peer, const QString &token);
    QVariantList youtubeApps() const { return m_youtubeApps; }
    QVariantList webApps() const { return m_webApps; }
    Q_INVOKABLE bool hasFile(const QString &path) const;
    Q_INVOKABLE QString voiceRecordingPath() const;
    Q_INVOKABLE void discardVoiceRecording(const QString &path) const;
    Q_INVOKABLE void keepVoiceRecorderAwake(bool recording) const;
    Q_INVOKABLE QVariant preview(const QString &path, int limit, bool square = false) const;
    Q_INVOKABLE QVariant voiceWaveform(const QString &encoded, int played, const QString &quiet, const QString &accent) const;
    Q_INVOKABLE QVariant sendingIcon();
    Q_INVOKABLE bool openSystemVideo(const QString &path);
    Q_INVOKABLE int playVideo(QObject *player, const QString &path, bool silent);
    Q_INVOKABLE void videoError(const QString &stage, int code);
    Q_INVOKABLE QString newVideoWindowId(bool poster);
    Q_INVOKABLE QString captureVideoFrame(QObject *surface, const QSize &dimensions);
    Q_INVOKABLE void retirePage(QObject *page);
    Q_INVOKABLE void copyText(const QString &text);
    Q_INVOKABLE QString messageDisplayText(const QString &text, int footerCells) const;
    Q_INVOKABLE bool openWebLink(const QUrl &href, const QString &text, const QString &youtubeTarget,
                                const QString &webTarget);
    Q_INVOKABLE void refreshLinkApps(bool youtube);
    Q_INVOKABLE QString draftText(const QString &owner, const QString &peer) const;
    Q_INVOKABLE void saveDraft(const QString &owner, const QString &peer, const QString &text);
    Q_INVOKABLE QString request(const QString &operation, QVariantMap arguments);
    Q_INVOKABLE QVariantMap queueMessage(const QVariantMap &arguments);
    Q_INVOKABLE bool cancelVideo(const QString &id);
    Q_INVOKABLE void cancelOpenRequest(const QString &id);
    Q_INVOKABLE void tracePage(const QString &stage, QObject *page, int depth);
    Q_INVOKABLE void traceModel(bool begin, int previous, int next, int preserved);
    Q_INVOKABLE QString exportLogs();
public slots:
    void flushDrafts();
    void retryService();
signals:
    void timelineChanged(const QString &epoch, qint64 revision, const QString &peer);
    void foregroundChanged();
    void hubCardPooled();
    void hubOpenError();
    void hubMissedCallOpened(QString owner, QString peer, QString token);
    void draftChanged(QString owner, QString peer);
    void draftSent(QString owner, QString peer);
    void notificationOpened(QString owner, QString peer);
    void callNotificationOpened(QString owner, QString peer, QString token);
    void systemVideoError();
    void webLinkError();
    void youtubeAppsChanged();
    void webAppsChanged();
    void uploadProgress(QString id, QVariantMap progress);
    void result(QString id, QString operation, QVariant data, QString error);
private slots:
    void openSocket(QObject *socket);
    void reconnectBackup();
    void connected();
    void received();
    void ended();
    void timedOut();
    void invokeFinished();
    void systemVideoFinished();
    void webLinkFinished();
    void linkAppsFinished();
    void invoked(const bb::system::InvokeRequest &request);
    void cardPooled(const bb::system::CardDoneMessage &message);
    void hubOpenFinished();
    void appShown();
    void appHidden();
    void appAwake();
    void heartbeat();
    void workerFinished(int code, QProcess::ExitStatus status);
    void workerError(QProcess::ProcessError error);
private:
    QString queueRequest(const QString &operation, QVariantMap args, qint64 *queuedAt);
    void finish(QObject *socket, const QVariant &data, const QString &error);
    void launch();
    void launchWorker();
    void reportIPCFailure(QObject *socket, const QString &reason);
    void invokeWebLink(const QUrl &url, const QString &target);
    QString unavailable() const;
    const QString m_language;
    QVariant m_sendingIcon;
    bb::system::InvokeManager invoker;
    const bool cardMode;
    bool cardShown;
    QVariantList m_youtubeApps;
    QVariantList m_webApps;
    bool m_youtubeQueryPending;
    bool m_webQueryPending;
    QElapsedTimer lastLaunch;
    QElapsedTimer launchWindow;
    QElapsedTimer workerLaunch;
    QProcess worker;
    bool workerTried;
    QString workerFailure;
    QString launchFailure;
    bool foreground;
    bool ipcFailureLogged;
    QString timelineWatch;
    QString lastBackendState;
    int backendPid;
    int activeRequests;
    quint64 videoWindowCounter;
    quint64 counter;
    QElapsedTimer uiAge;
    qint64 lastHeartbeat;
    QTimer heartbeatTimer;
    DraftStore drafts;
    QTimer draftTimer;
};

#endif
