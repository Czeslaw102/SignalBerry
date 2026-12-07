#include "NativeImage.h"

#include <QImage>
#include <bb/ImageData>
#include <bb/PixelFormat>
#include <bb/cascades/Image>

QVariant cascadesImage(const QImage &source)
{
    if (source.isNull()) return QVariant();
    const QImage image = source.convertToFormat(QImage::Format_ARGB32_Premultiplied);
    bb::ImageData data(bb::PixelFormat::RGBA_Premultiplied, image.width(), image.height());
    if (!data.isValid()) return QVariant();
    for (int y = 0; y < image.height(); ++y) {
        const QRgb *src = reinterpret_cast<const QRgb *>(image.constScanLine(y));
        unsigned char *out = data.pixels() + y * data.bytesPerLine();
        for (int x = 0; x < image.width(); ++x) {
            *out++ = qRed(src[x]);
            *out++ = qGreen(src[x]);
            *out++ = qBlue(src[x]);
            *out++ = qAlpha(src[x]);
        }
    }
    return QVariant::fromValue(bb::cascades::Image(data));
}
