#include <bb/device/DeviceInfo>
#include <bb/device/VibrationController>
#include <bb/platform/DeviceLockState>
#include <bb/platform/HomeScreen>
#include <bb/platform/Notification>
#include <bb/platform/NotificationApplicationSettings>
#include <bb/platform/NotificationGlobalSettings>
#include <bb/platform/NotificationType>
#include <bb/system/InvokeRequest>
#include <QByteArray>
#include <QCoreApplication>
#include <QDir>
#include <QElapsedTimer>
#include <QScopedPointer>
#include <QSocketNotifier>
#include <QTimer>
#include <QUrl>
#include <cstdio>

using bb::platform::Notification;
using bb::platform::NotificationError;
using bb::platform::NotificationMode;
using bb::platform::NotificationPolicy;
using bb::system::InvokeRequest;

static NotificationError::Type showPreview(Notification &notification, const QString &title,
                                            const QString &body, const QDir &assets, const QUrl &chat) {
    InvokeRequest open;
    open.setTarget("org.signalberry.client.chat");
    open.setAction("bb.action.OPEN");
    open.setMimeType("application/vnd.signalberry.chat");
    open.setUri(chat);
    notification.setTitle(title);
    notification.setBody(body);
    notification.setIconUrl(QUrl::fromLocalFile(assets.filePath("hub_account.png")));
    notification.setSoundUrl(QUrl::fromLocalFile(assets.filePath("call-preview-silence.wav")));
    notification.setInvokeRequest(open);
    // The conversation already has its own item in the SignalBerry account.
    notification.setType(bb::platform::NotificationType::HubOff);
    return notification.notify();
}

class CallVibration : public QObject {
    Q_OBJECT
public:
    CallVibration() : m_input(0, QSocketNotifier::Read), m_reported(false), m_allowed(false) {
        m_lastPulse.invalidate();
        m_repeat.setInterval(1400);
        connect(&m_repeat, SIGNAL(timeout()), this, SLOT(pulse()));
        connect(&m_input, SIGNAL(activated(int)), this, SLOT(stop()));
    }

    void start() {
        m_repeat.start();
        QTimer::singleShot(0, this, SLOT(pulse()));
    }

private slots:
    void pulse() {
        const bool allowed = vibrationAllowed();
        if (!m_reported || allowed != m_allowed) {
            std::printf("supported=%d enabled=%d mode=%d global=%d app=%d\n",
                        int(m_motor.isSupported()), int(allowed), int(m_global.mode()),
                        int(m_global.vibrate()), int(m_settings.vibrate()));
            std::fflush(stdout);
            m_reported = true;
        }
        m_allowed = allowed;
        if (allowed) {
            // Timed pulses also stop by themselves if the service exits unexpectedly.
            m_motor.start(100, pulseDuration);
            m_lastPulse.start();
        }
    }

    void stop() {
        m_input.setEnabled(false);
        m_repeat.stop();
        if (m_lastPulse.isValid() && m_lastPulse.elapsed() < pulseDuration)
            m_motor.stop();
        QCoreApplication::quit();
    }

private:
    bool vibrationAllowed() const {
        const NotificationMode::Type mode = m_global.mode();
        if (!m_motor.isSupported() || !m_settings.alertsEnabled() ||
            mode == NotificationMode::Silent || mode == NotificationMode::AlertsOff ||
            m_global.vibrate() == NotificationPolicy::Deny)
            return false;
        if (mode == NotificationMode::Vibrate)
            return m_settings.vibrate() == NotificationPolicy::Allow ||
                   m_settings.sound() == NotificationPolicy::Allow;
        return m_global.vibrate() == NotificationPolicy::Allow &&
               m_settings.vibrate() != NotificationPolicy::Deny;
    }

    enum { pulseDuration = 800 };
    bb::device::VibrationController m_motor;
    bb::platform::NotificationGlobalSettings m_global;
    bb::platform::NotificationApplicationSettings m_settings;
    QSocketNotifier m_input;
    QTimer m_repeat;
    QElapsedTimer m_lastPulse;
    bool m_reported, m_allowed;
};

class CallPreview : public QObject {
    Q_OBJECT
public:
    CallPreview(const QString &caller, const QString &body, const QDir &assets, const QUrl &chat)
        : m_caller(caller), m_body(body), m_assets(assets), m_chat(chat),
          m_input(0, QSocketNotifier::Read), m_wakeTried(false) {
        m_timer.setSingleShot(true);
        m_wakeCheck.setSingleShot(true);
        connect(&m_timer, SIGNAL(timeout()), this, SLOT(post()));
        connect(&m_wakeCheck, SIGNAL(timeout()), this, SLOT(checkWake()));
        connect(&m_input, SIGNAL(activated(int)), this, SLOT(stop()));
        connect(&m_home, SIGNAL(lockStateChanged(bb::platform::DeviceLockState::Type)), this, SLOT(update()));
        connect(&m_device, SIGNAL(activityStateChanged(bb::device::UserActivityState::Type)), this, SLOT(update()));
    }

public slots:
    void start() {
        update();
        m_wakeCheck.start(1200);
    }

    void update() {
        if (!activeScreen()) {
            m_timer.stop();
            clear();
        } else if (!m_timer.isActive()) {
            // Opening the lock-screen alert can bring the UI forward first.
            m_timer.start(1200);
        }
    }

private slots:
    void checkWake() {
        const bb::device::UserActivityState::Type activity = m_device.activityState();
        std::printf("wake-check activity=%d lock=%d\n", int(activity), int(m_home.lockState()));
        if (activity == bb::device::UserActivityState::Inactive) {
            if (!m_wakeTried) {
                m_wakeTried = true;
                m_wakePreview.reset(new Notification);
                const NotificationError::Type result = showPreview(*m_wakePreview, m_caller, m_body, m_assets, m_chat);
                std::printf("wake-preview post=%d\n", int(result));
                m_wakeCheck.start(1500);
            } else {
                std::puts("retry-wake");
            }
        }
        std::fflush(stdout);
    }

    void post() {
        if (!activeScreen()) {
            clear();
            return;
        }
        clear();
        if (m_wakePreview) {
            m_wakePreview->clearEffects();
            m_wakePreview.reset();
        }
        m_preview.reset(new Notification);
        const NotificationError::Type result = showPreview(*m_preview, m_caller, m_body, m_assets, m_chat);
        std::printf("post=%d\n", int(result));
        std::fflush(stdout);
        m_timer.start(5000);
    }

    void stop() {
        m_input.setEnabled(false);
        m_timer.stop();
        m_wakeCheck.stop();
        clear();
        if (m_wakePreview)
            m_wakePreview->clearEffects();
        QCoreApplication::quit();
    }

private:
    bool activeScreen() const {
        return m_home.lockState() == bb::platform::DeviceLockState::Unlocked &&
               m_device.activityState() == bb::device::UserActivityState::Active;
    }

    void clear() {
        if (m_preview) {
            m_preview->clearEffects();
            m_preview.reset();
        }
    }

    QString m_caller, m_body;
    QDir m_assets;
    QUrl m_chat;
    bb::platform::HomeScreen m_home;
    bb::device::DeviceInfo m_device;
    QSocketNotifier m_input;
    QTimer m_timer, m_wakeCheck;
    QScopedPointer<Notification> m_preview, m_wakePreview;
    bool m_wakeTried;
};

class MessageWake : public QObject {
    Q_OBJECT
public:
    MessageWake(const QString &title, const QString &body, const QDir &assets, const QUrl &chat)
        : m_title(title), m_body(body), m_assets(assets), m_chat(chat) {}

private slots:
    void checkWake() {
        const bb::device::UserActivityState::Type activity = m_device.activityState();
        std::printf("wake-check activity=%d lock=%d\n", int(activity), int(m_home.lockState()));
        if (activity != bb::device::UserActivityState::Inactive) {
            QCoreApplication::quit();
            return;
        }
        const NotificationError::Type result = showPreview(m_alert, m_title, m_body, m_assets, m_chat);
        std::printf("wake-preview post=%d\n", int(result));
        std::fflush(stdout);
        QTimer::singleShot(1500, this, SLOT(finish()));
    }

    void finish() {
        std::printf("wake-result activity=%d lock=%d\n", int(m_device.activityState()), int(m_home.lockState()));
        QCoreApplication::quit();
    }

private:
    QString m_title, m_body;
    QDir m_assets;
    QUrl m_chat;
    bb::platform::HomeScreen m_home;
    bb::device::DeviceInfo m_device;
    Notification m_alert;
};

static QString readLine() {
    char line[700];
    if (!std::fgets(line, sizeof(line), stdin))
        return QString();
    return QString::fromUtf8(line).trimmed();
}

int main(int argc, char **argv) {
    QCoreApplication app(argc, argv);
    const bool messageWake = argc == 3 && QByteArray(argv[1]) == "--message-wake";
    if (argc != 2 && !messageWake)
        return 1;
    if (QByteArray(argv[1]) == "--vibrate") {
        CallVibration vibration;
        vibration.start();
        return app.exec();
    }
    const QString caller = readLine();
    const QString body = readLine();
    const QUrl chat(readLine());
    if (caller.isEmpty() || body.isEmpty() || chat.scheme() != "signalberry" || chat.host() != "chat")
        return 1;

    const QDir assets(QString::fromUtf8(argv[messageWake ? 2 : 1]));
    if (messageWake) {
        MessageWake wake(caller, body, assets, chat);
        QTimer::singleShot(1200, &wake, SLOT(checkWake()));
        return app.exec();
    }

    CallPreview preview(caller, body, assets, chat);
    preview.start();
    return app.exec();
}

#include "CallPreview.moc"
