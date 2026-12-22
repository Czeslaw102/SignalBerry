#include "AppSettings.h"
#include "Bridge.h"
#include "Diagnostics.h"
#include "EmojiModel.h"
#include "QrImage.h"
#include <bb/cascades/Application>
#include <bb/cascades/AbstractPane>
#include <bb/cascades/QmlDocument>
#include <bb/device/DisplayInfo>
#include <bb/platform/NotificationDefaultApplicationSettings>
#include <QLocale>
#include <QScopedPointer>
#include <QTextCodec>
#include <QTimer>
#include <QTranslator>
#include <QtDeclarative/QDeclarativeContext>
#include <QtDeclarative/QDeclarativeError>
#include <QtDeclarative/qdeclarative.h>

using namespace bb::cascades;
static int runUI(int argc, char **argv) {
    Application app(argc, argv);
    QTextCodec::setCodecForTr(QTextCodec::codecForName("UTF-8"));
    qmlRegisterType<QTimer>("signalberry", 1, 0, "PollTimer");
    AppSettings settings;
    // Like HyperBerry, set defaults for the Hub account's instant previews.
    // Applying defaults preserves notification settings the user has changed.
    bb::platform::NotificationDefaultApplicationSettings notificationDefaults;
    notificationDefaults.setPreview(bb::platform::NotificationPriorityPolicy::Allow);
    notificationDefaults.setLed(bb::platform::NotificationPolicy::Allow);
    QTranslator translator;
    if (settings.activeLanguage() == "pl") {
        QLocale::setDefault(QLocale("pl_PL"));
    } else {
        QLocale::setDefault(QLocale("en_GB"));
        if (translator.load(":/signalberry/signalberry_en.qm"))
            app.installTranslator(&translator);
        else
            Diagnostics::event("ui English translations unavailable");
    }
    Bridge bridge(settings.activeLanguage());
    if (settings.collectLogs()) {
        Diagnostics::start(bridge.isHubCard());
        Diagnostics::event(QString("ui application version=%1").arg(settings.version()));
    }
    app.setMenuEnabled(!bridge.isHubCard());
    if (!bridge.isHubCard()) {
        const bb::platform::NotificationSettingsError::Type notificationError = notificationDefaults.apply();
        if (notificationError != bb::platform::NotificationSettingsError::None)
            Diagnostics::event(QString("ui notification defaults result=%1").arg(int(notificationError)));
    }
    EmojiModel emojis;
    QObject::connect(&app, SIGNAL(aboutToQuit()), &bridge, SLOT(flushDrafts()));
    QrImage qr;
    const QString source = bridge.isHubCard() ? "asset:///HubChat.qml" : "asset:///main.qml";
    Diagnostics::event("ui loading " + source);
    QScopedPointer<QmlDocument> doc(QmlDocument::create(source));
    const QList<QDeclarativeError> errors = doc->errors();
    for (int i = 0; i < qMin(errors.size(), 20); ++i)
        Diagnostics::event(QString("ui qml_load_error line=%1 column=%2").arg(errors[i].line()).arg(errors[i].column()));
    doc->setContextProperty("appSettings", &settings);
    doc->setContextProperty("bridge", &bridge);
    doc->setContextProperty("qr", &qr);
    doc->setContextProperty("emojis", &emojis);
    doc->documentContext()->setContextProperty("wideCover", QVariant(bb::device::DisplayInfo().pixelSize().width() >= 1440));
    AbstractPane *scene = doc->createRootObject<AbstractPane>();
    if (!scene) {
        Diagnostics::event("ui root creation failed");
        return 1;
    }
    app.setScene(scene);
    Diagnostics::event("ui scene ready");
    Diagnostics::modules();
    const int code = Application::exec();
    Diagnostics::event("ui scene teardown begin");
    // Release the scene while its context objects are still alive.
    if (app.cover()) app.setCover(0);
    app.setScene(0);
    Diagnostics::event("ui scene detached");
    doc.reset();
    Diagnostics::event("ui scene teardown end");
    return code;
}

Q_DECL_EXPORT int main(int argc, char **argv) {
    const int code = runUI(argc, argv);
    Diagnostics::event(QString("ui exit code=%1").arg(code));
    Diagnostics::stop();
    return code;
}
