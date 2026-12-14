#include "AppSettings.h"
#include "Bridge.h"
#include "Diagnostics.h"
#include "EmojiModel.h"
#include "QrImage.h"
#include <bb/cascades/Application>
#include <bb/cascades/AbstractPane>
#include <bb/cascades/QmlDocument>
#include <bb/platform/NotificationDefaultApplicationSettings>
#include <QLocale>
#include <QScopedPointer>
#include <QTextCodec>
#include <QTimer>
#include <QTranslator>
#include <QtDeclarative/QDeclarativeError>
#include <QtDeclarative/qdeclarative.h>

using namespace bb::cascades;
static int runUI(int argc, char **argv) {
    Application app(argc, argv);
    QTextCodec::setCodecForTr(QTextCodec::codecForName("UTF-8"));
    qmlRegisterType<QTimer>("signalberry", 1, 0, "PollTimer");
    AppSettings settings;
    if (settings.collectLogs()) {
        Diagnostics::start();
        Diagnostics::event(QString("ui application version=%1").arg(settings.version()));
    }
    // Like HyperBerry, set defaults for the Hub account's instant previews.
    // Applying defaults preserves notification settings the user has changed.
    bb::platform::NotificationDefaultApplicationSettings notificationDefaults;
    notificationDefaults.setPreview(bb::platform::NotificationPriorityPolicy::Allow);
    notificationDefaults.setLed(bb::platform::NotificationPolicy::Allow);
    const bb::platform::NotificationSettingsError::Type notificationError = notificationDefaults.apply();
    if (notificationError != bb::platform::NotificationSettingsError::None)
        Diagnostics::event(QString("ui notification defaults result=%1").arg(int(notificationError)));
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
    EmojiModel emojis;
    QObject::connect(&app, SIGNAL(aboutToQuit()), &bridge, SLOT(flushDrafts()));
    QrImage qr;
    Diagnostics::event("ui loading main.qml");
    QScopedPointer<QmlDocument> doc(QmlDocument::create("asset:///main.qml"));
    const QList<QDeclarativeError> errors = doc->errors();
    for (int i = 0; i < qMin(errors.size(), 20); ++i)
        Diagnostics::event(QString("ui qml_load_error line=%1 column=%2").arg(errors[i].line()).arg(errors[i].column()));
    doc->setContextProperty("appSettings", &settings);
    doc->setContextProperty("bridge", &bridge);
    doc->setContextProperty("qr", &qr);
    doc->setContextProperty("emojis", &emojis);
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
    app.setScene(0);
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
