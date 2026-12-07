#include "Bridge.h"
#include "Diagnostics.h"

#include <bb/cascades/ForeignWindowControl>
#include <bb/multimedia/AudioOutput>
#include <bb/multimedia/MediaPlayer>
#include <bb/system/FileTransferMode>
#include <bb/system/InvokeTargetReply>
#include <QBuffer>
#include <QDir>
#include <QFileInfo>
#include <QImage>
#include <QUrl>
#include <cerrno>
#include <screen/screen.h>

using bb::cascades::ForeignWindowControl;
using bb::multimedia::MediaPlayer;

QString Bridge::newVideoWindowId(bool poster)
{
    return QString(poster ? "signalBerryPoster-%1" : "signalBerryVideo-%1").arg(++videoWindowCounter);
}

bool Bridge::openSystemVideo(const QString &path)
{
    const QString cache = QDir(QDir::homePath() + "/signalberry/photos").canonicalPath();
    const QFileInfo file(path);
    const QString actual = file.canonicalFilePath();
    if (cache.isEmpty() || !file.isFile() || !actual.startsWith(cache + '/'))
        return false;

    bb::system::InvokeRequest request;
    request.setAction("bb.action.OPEN");
    request.setUri(QUrl::fromLocalFile(actual));
    request.setFileTransferMode(bb::system::FileTransferMode::CopyReadOnly);
    bb::system::InvokeTargetReply *reply = invoker.invoke(request);
    if (!reply)
        return false;
    reply->setParent(this);
    connect(reply, SIGNAL(finished()), this, SLOT(systemVideoFinished()));
    return true;
}

void Bridge::systemVideoFinished()
{
    bb::system::InvokeTargetReply *reply = qobject_cast<bb::system::InvokeTargetReply *>(sender());
    if (!reply) return;
    if (reply->error() != bb::system::InvokeReplyError::None) {
        videoError("system-open", int(reply->error()));
        emit systemVideoError();
    }
    reply->deleteLater();
}

int Bridge::playVideo(QObject *object, const QString &path, bool silent)
{
    MediaPlayer *player = qobject_cast<MediaPlayer *>(object);
    if (!player || !QFileInfo(path).isFile()) {
        videoError("source", ENOENT);
        return -1;
    }

    player->setSourceUrl(QUrl::fromLocalFile(path));
    if (silent) {
        const int result = player->setAudioOutput(bb::multimedia::AudioOutput::None);
        if (result != bb::multimedia::MediaError::None) {
            videoError("mute", result);
            return result;
        }
    }
    videoError(silent ? "preview-play-enter" : "play-enter", 0);
    const int result = player->play();
    videoError(silent ? "preview-start" : "start", result);
    return result;
}

void Bridge::videoError(const QString &stage, int code)
{
    if (stage == "source" || stage == "mute" || stage == "start" || stage == "error" ||
        stage == "resume" || stage == "system-open" || stage == "capture" || stage == "preview-start" ||
        stage == "preview-error" || stage == "preview-play-enter" || stage == "play-enter" ||
        stage == "reset-view" || stage == "reset-poster" || stage == "capture-enter")
        Diagnostics::event(QString("ui video stage=%1 code=%2").arg(stage).arg(code));
}

QString Bridge::captureVideoFrame(QObject *object, const QSize &dimensions)
{
    ForeignWindowControl *surface = qobject_cast<ForeignWindowControl *>(object);
    if (!surface || !surface->isBoundToWindow() || !dimensions.isValid() || dimensions.isEmpty() ||
        (!surface->windowId().startsWith("signalBerryVideo-") && !surface->windowId().startsWith("signalBerryPoster-")))
        return QString();

    screen_window_t window = surface->windowHandle();
    screen_context_t context = 0;
    if (!window || screen_get_window_property_pv(window, SCREEN_PROPERTY_CONTEXT,
                                                 reinterpret_cast<void **>(&context)) != 0 || !context)
        return QString();

    QSize scaled = dimensions;
    scaled.scale(QSize(240, 180), Qt::KeepAspectRatio);
    const int size[] = {qMax(1, scaled.width()), qMax(1, scaled.height())};
    const int usage = SCREEN_USAGE_NATIVE | SCREEN_USAGE_READ;
    const int format = SCREEN_FORMAT_RGBX8888;
    videoError("capture-enter", 0);
    screen_pixmap_t pixmap = 0;
    if (screen_create_pixmap(&pixmap, context) != 0)
        return QString();

    screen_buffer_t pixels = 0;
    unsigned char *data = 0;
    int stride = 0;
    QImage image;
    if (screen_set_pixmap_property_iv(pixmap, SCREEN_PROPERTY_USAGE, &usage) == 0 &&
        screen_set_pixmap_property_iv(pixmap, SCREEN_PROPERTY_FORMAT, &format) == 0 &&
        screen_set_pixmap_property_iv(pixmap, SCREEN_PROPERTY_BUFFER_SIZE, size) == 0 &&
        screen_create_pixmap_buffer(pixmap) == 0 &&
        screen_get_pixmap_property_pv(pixmap, SCREEN_PROPERTY_RENDER_BUFFERS,
                                     reinterpret_cast<void **>(&pixels)) == 0 &&
        screen_read_window(window, pixels, 0, 0, 0) == 0 &&
        screen_get_buffer_property_pv(pixels, SCREEN_PROPERTY_POINTER,
                                     reinterpret_cast<void **>(&data)) == 0 &&
        screen_get_buffer_property_iv(pixels, SCREEN_PROPERTY_STRIDE, &stride) == 0 &&
        data && stride >= size[0] * 4) {
        image = QImage(size[0], size[1], QImage::Format_RGB32);
        bool nonempty = false;
        for (int y = 0; y < image.height(); ++y) {
            const unsigned char *src = data + y * stride;
            QRgb *dst = reinterpret_cast<QRgb *>(image.scanLine(y));
            for (int x = 0; x < image.width(); ++x, src += 4) {
                nonempty |= (src[0] | src[1] | src[2]) > 12;
                dst[x] = qRgb(src[0], src[1], src[2]);
            }
        }
        if (!nonempty)
            image = QImage();
    } else {
        videoError("capture", errno);
    }
    screen_destroy_pixmap(pixmap);
    if (image.isNull()) {
        videoError("capture", ENODATA);
        return QString();
    }

    QByteArray jpeg;
    QBuffer output(&jpeg);
    output.open(QIODevice::WriteOnly);
    if (!image.save(&output, "JPEG", 75))
        return QString();
    if (jpeg.size() > 24 * 1024) {
        output.close();
        output.open(QIODevice::WriteOnly | QIODevice::Truncate);
        if (!image.scaled(QSize(160, 120), Qt::KeepAspectRatio).save(&output, "JPEG", 65) ||
            jpeg.size() > 24 * 1024)
            return QString();
    }
    videoError("capture", 0);
    return QString::fromLatin1(jpeg.toBase64());
}
