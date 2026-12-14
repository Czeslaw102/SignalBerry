// Theme and boot controls adapted from HyperBerry by Andrea Faggin (GPL-3.0).
#include "AppSettings.h"
#include "Diagnostics.h"

#include <QDateTime>
#include <QDir>
#include <bb/ApplicationInfo>
#include <bb/cascades/Application>
#include <bb/cascades/Color>
#include <bb/cascades/ThemeSupport>
#include <bb/cascades/VisualStyle>
#include <bb/system/InvokeDateTime>
#include <bb/system/InvokeRecurrenceRule>
#include <bb/system/InvokeReply>
#include <bb/system/InvokeTimerRequest>

using namespace bb::cascades;
using namespace bb::system;

AppSettings::AppSettings(QObject *parent)
    : QObject(parent),
      m_file(QDir::homePath() + "/signalberry-settings.ini", QSettings::IniFormat),
      m_activeLanguage(language()),
      m_bootBusy(false)
{
    if (theme() == 1)
        applyTheme();
}

QString AppSettings::version() const { return bb::ApplicationInfo().version(); }
QString AppSettings::language() const { return m_file.value("language").toString() == "pl" ? "pl" : "en"; }
int AppSettings::theme() const { return m_file.value("theme", 0).toInt() == 1 ? 1 : 0; }
bool AppSettings::greyBackground() const { return m_file.value("greyBackground", true).toBool(); }
bool AppSettings::compact() const { return m_file.value("compact", false).toBool(); }
bool AppSettings::twelveHourClock() const { return m_file.value("twelveHourClock", false).toBool(); }
bool AppSettings::enterSends() const { return m_file.value("enterSends", true).toBool(); }
QString AppSettings::youtubeLinkTarget() const { return m_file.value("youtubeLinkTarget").toString(); }
QString AppSettings::webLinkTarget() const { return m_file.value("webLinkTarget", "sys.browser").toString(); }
bool AppSettings::collectLogs() const { return m_file.value("collectLogs", false).toBool(); }
bool AppSettings::startAtBoot() const { return m_file.value("startAtBoot", false).toBool(); }

QString AppSettings::videoCompression() const
{
    const QString value = m_file.value("videoSendChoice").toString();
    return value == "compress" || value == "original" ? value : "ask";
}

QString AppSettings::videoQuality() const
{
    return m_file.value("videoQuality").toString() == "high" ? "high" : "standard";
}

int AppSettings::textScale() const
{
    const int value = m_file.value("textScale", 100).toInt();
    return value == 90 || value == 120 ? value : 100;
}

QVariantMap AppSettings::colors() const
{
    const bool bright = theme() == 1;
    QVariantMap map;
    map["page"] = bright ? "#F8FAFD" : greyBackground() ? "#121923" : "#000000";
    map["panel"] = bright ? "#EDF3FB" : "#192431";
    map["border"] = bright ? "#CDD8E6" : "#35475E";
    map["selected"] = bright ? "#D4E6FC" : "#23354D";
    map["focus"] = bright ? "#BED9FB" : "#315586";
    map["text"] = bright ? "#142238" : "#F4F7FD";
    map["muted"] = bright ? "#4D5F75" : "#AEBBCF";
    map["link"] = bright ? "#24518B" : "#94C4FF";
    map["warning"] = bright ? "#8E4319" : "#FFBF79";
    map["incoming"] = bright ? "#E7EDF6" : "#253345";
    map["outgoing"] = bright ? "#D5E6FB" : "#183C67";
    map["attachmentFocus"] = bright ? "#C3D9F5" : "#37567C";
    map["tick"] = bright ? "#4D5F75" : "#BCCDE2";
    map["tickRead"] = bright ? "#1665AE" : "#7DC4FF";
    return map;
}

void AppSettings::save(const char *key, const QVariant &value)
{
    m_file.setValue(key, value);
    m_file.sync();
}

void AppSettings::applyTheme()
{
    const bool bright = theme() == 1;
    Application::instance()->themeSupport()->setVisualStyleAndPrimaryColor(
        bright ? VisualStyle::Bright : VisualStyle::Dark,
        Color::fromARGB(0xff1b437b), Color::fromARGB(0xff5295f8));
}

void AppSettings::setTheme(int value)
{
    if ((value != 0 && value != 1) || value == theme()) return;
    save("theme", value);
    applyTheme();
    emit appearanceChanged();
}

void AppSettings::setLanguage(const QString &value)
{
    if ((value != "en" && value != "pl") || value == language()) return;
    save("language", value);
    emit languageChanged();
}

void AppSettings::setGreyBackground(bool value)
{
    if (value == greyBackground()) return;
    save("greyBackground", value);
    emit appearanceChanged();
}

void AppSettings::setTextScale(int value)
{
    if ((value != 90 && value != 100 && value != 120) || value == textScale()) return;
    save("textScale", value);
    emit appearanceChanged();
}

void AppSettings::setCompact(bool value)
{
    if (value == compact()) return;
    save("compact", value);
    emit appearanceChanged();
}

void AppSettings::setTwelveHourClock(bool value)
{
    if (value == twelveHourClock()) return;
    save("twelveHourClock", value);
    emit clockChanged();
}

void AppSettings::setEnterSends(bool value)
{
    if (value == enterSends()) return;
    save("enterSends", value);
    emit enterSendsChanged();
}

void AppSettings::setYoutubeLinkTarget(const QString &value)
{
    if (value == youtubeLinkTarget()) return;
    save("youtubeLinkTarget", value);
    emit youtubeLinkTargetChanged();
}

void AppSettings::setWebLinkTarget(const QString &value)
{
    if (value == webLinkTarget()) return;
    save("webLinkTarget", value);
    emit webLinkTargetChanged();
}

void AppSettings::setCollectLogs(bool value)
{
    if (value == collectLogs()) return;
    save("collectLogs", value);
    if (value) {
        Diagnostics::start();
        Diagnostics::event(QString("ui application version=%1").arg(version()));
        Diagnostics::modules();
    } else {
        Diagnostics::stop();
    }
    emit collectLogsChanged();
}

void AppSettings::setVideoCompression(const QString &value)
{
    if (value != "ask" && value != "compress" && value != "original") return;
    if (value == videoCompression()) return;
    save("videoSendChoice", value);
    emit videoCompressionChanged();
}

void AppSettings::setVideoQuality(const QString &value)
{
    if (value != "standard" && value != "high") return;
    if (value == videoQuality()) return;
    save("videoQuality", value);
    emit videoQualityChanged();
}

void AppSettings::setStartAtBoot(bool value)
{
    if (m_bootBusy || value == startAtBoot()) return;

    const QString name("signalberry-boot");
    InvokeReply *reply;
    if (value) {
        InvokeRecurrenceRule rule(InvokeRecurrenceRuleFrequency::Minutely,
                                  InvokeDateTime(QDate::currentDate(), QTime(0, 0)));
        rule.setInterval(6);
        reply = rule.isValid() ? m_invoker.registerTimer(
            InvokeTimerRequest(name, rule, "org.signalberry.client.service")) : 0;
    } else {
        reply = m_invoker.deregisterTimer(name);
    }
    m_bootBusy = reply != 0;
    m_bootError = reply ? QString() : tr("Nie udało się zmienić automatycznego uruchamiania.");
    if (reply) {
        reply->setProperty("enabled", value);
        connect(reply, SIGNAL(finished()), this, SLOT(bootReply()));
    }
    emit bootChanged();
}

void AppSettings::bootReply()
{
    InvokeReply *reply = qobject_cast<InvokeReply *>(sender());
    if (!reply) return;

    if (reply->error() == InvokeReplyError::None) {
        save("startAtBoot", reply->property("enabled"));
    } else {
        m_bootError = tr("Nie udało się zmienić automatycznego uruchamiania (kod %1).")
            .arg(int(reply->error()));
    }
    m_bootBusy = false;
    emit bootChanged();
    reply->deleteLater();
}
