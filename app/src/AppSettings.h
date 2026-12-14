#ifndef APPSETTINGS_H
#define APPSETTINGS_H

#include <QObject>
#include <QSettings>
#include <QVariantMap>
#include <bb/system/InvokeManager>

class AppSettings : public QObject {
    Q_OBJECT
    Q_PROPERTY(QString version READ version CONSTANT)
    Q_PROPERTY(QString language READ language WRITE setLanguage NOTIFY languageChanged)
    Q_PROPERTY(QString activeLanguage READ activeLanguage CONSTANT)
    Q_PROPERTY(int theme READ theme WRITE setTheme NOTIFY appearanceChanged)
    Q_PROPERTY(bool greyBackground READ greyBackground WRITE setGreyBackground NOTIFY appearanceChanged)
    Q_PROPERTY(int textScale READ textScale WRITE setTextScale NOTIFY appearanceChanged)
    Q_PROPERTY(bool compact READ compact WRITE setCompact NOTIFY appearanceChanged)
    Q_PROPERTY(bool twelveHourClock READ twelveHourClock WRITE setTwelveHourClock NOTIFY clockChanged)
    Q_PROPERTY(QVariantMap colors READ colors NOTIFY appearanceChanged)
    Q_PROPERTY(bool enterSends READ enterSends WRITE setEnterSends NOTIFY enterSendsChanged)
    Q_PROPERTY(QString youtubeLinkTarget READ youtubeLinkTarget WRITE setYoutubeLinkTarget NOTIFY youtubeLinkTargetChanged)
    Q_PROPERTY(QString webLinkTarget READ webLinkTarget WRITE setWebLinkTarget NOTIFY webLinkTargetChanged)
    Q_PROPERTY(bool collectLogs READ collectLogs WRITE setCollectLogs NOTIFY collectLogsChanged)
    Q_PROPERTY(QString videoCompression READ videoCompression WRITE setVideoCompression NOTIFY videoCompressionChanged)
    Q_PROPERTY(QString videoQuality READ videoQuality WRITE setVideoQuality NOTIFY videoQualityChanged)
    Q_PROPERTY(bool startAtBoot READ startAtBoot WRITE setStartAtBoot NOTIFY bootChanged)
    Q_PROPERTY(bool bootBusy READ bootBusy NOTIFY bootChanged)
    Q_PROPERTY(QString bootError READ bootError NOTIFY bootChanged)

public:
    explicit AppSettings(QObject *parent = 0);
    QString version() const;
    QString language() const;
    QString activeLanguage() const { return m_activeLanguage; }
    int theme() const;
    bool greyBackground() const;
    int textScale() const;
    bool compact() const;
    bool twelveHourClock() const;
    QVariantMap colors() const;
    bool enterSends() const;
    QString youtubeLinkTarget() const;
    QString webLinkTarget() const;
    bool collectLogs() const;
    QString videoCompression() const;
    QString videoQuality() const;
    bool startAtBoot() const;
    bool bootBusy() const { return m_bootBusy; }
    QString bootError() const { return m_bootError; }

    void setTheme(int value);
    void setLanguage(const QString &value);
    void setGreyBackground(bool value);
    void setTextScale(int value);
    void setCompact(bool value);
    void setTwelveHourClock(bool value);
    void setEnterSends(bool value);
    void setYoutubeLinkTarget(const QString &value);
    void setWebLinkTarget(const QString &value);
    void setCollectLogs(bool value);
    void setVideoCompression(const QString &value);
    void setVideoQuality(const QString &value);
    void setStartAtBoot(bool value);

signals:
    void languageChanged();
    void appearanceChanged();
    void clockChanged();
    void enterSendsChanged();
    void youtubeLinkTargetChanged();
    void webLinkTargetChanged();
    void collectLogsChanged();
    void videoCompressionChanged();
    void videoQualityChanged();
    void bootChanged();

private slots:
    void bootReply();

private:
    void save(const char *key, const QVariant &value);
    void applyTheme();
    QSettings m_file;
    const QString m_activeLanguage;
    bb::system::InvokeManager m_invoker;
    bool m_bootBusy;
    QString m_bootError;
};

#endif
