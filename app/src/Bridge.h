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

class Bridge : public QObject {
    Q_OBJECT
    Q_PROPERTY(bool foreground READ isForeground NOTIFY foregroundChanged)
public:
    explicit Bridge(const QString &language, QObject *parent = 0);
    ~Bridge();
    bool isForeground() const;
    Q_INVOKABLE bool hasFile(const QString &path) const;
    Q_INVOKABLE QVariant preview(const QString &path, int limit, bool square = false) const;
    Q_INVOKABLE QVariant sendingIcon();
    Q_INVOKABLE bool openSystemVideo(const QString &path);
    Q_INVOKABLE int playVideo(QObject *player, const QString &path, bool silent);
    Q_INVOKABLE void videoError(const QString &stage, int code);
    Q_INVOKABLE QString newVideoWindowId(bool poster);
    Q_INVOKABLE QString captureVideoFrame(QObject *surface, const QSize &dimensions);
    Q_INVOKABLE void retirePage(QObject *page);
    Q_INVOKABLE void copyText(const QString &text);
    Q_INVOKABLE QString messageDisplayText(const QString &text, int footerCells) const;
    Q_INVOKABLE QString draftText(const QString &owner, const QString &peer) const;
    Q_INVOKABLE void saveDraft(const QString &owner, const QString &peer, const QString &text);
    Q_INVOKABLE QString request(const QString &operation, QVariantMap arguments);
    Q_INVOKABLE QVariantMap queueMessage(const QVariantMap &arguments);
    Q_INVOKABLE bool cancelVideo(const QString &id);
    Q_INVOKABLE void tracePage(const QString &stage, QObject *page, int depth);
    Q_INVOKABLE void traceModel(bool begin, int previous, int next, int preserved);
    Q_INVOKABLE QString exportLogs();
public slots:
    void flushDrafts();
    void retryService();
signals:
    void foregroundChanged();
    void draftSent(QString owner, QString peer);
    void notificationOpened(QString owner, QString peer);
    void systemVideoError();
    void uploadProgress(QString id, QVariantMap progress);
    void result(QString id, QString operation, QVariant data, QString error);
private slots:
    void openSocket(QObject *socket);
    void connected();
    void received();
    void ended();
    void timedOut();
    void invokeFinished();
    void systemVideoFinished();
    void invoked(const bb::system::InvokeRequest &request);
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
    QString unavailable() const;
    const QString m_language;
    QVariant m_sendingIcon;
    bb::system::InvokeManager invoker;
    QElapsedTimer lastLaunch;
    QElapsedTimer launchWindow;
    QElapsedTimer workerLaunch;
    QProcess worker;
    bool workerTried;
    QString workerFailure;
    QString launchFailure;
    bool foreground;
    bool ipcFailureLogged;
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
