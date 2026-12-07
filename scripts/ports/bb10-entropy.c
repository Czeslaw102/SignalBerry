#include "bb10-entropy.h"
#include <errno.h>
#include <fcntl.h>
#include <unistd.h>

/* BoringSSL's getentropy backend asks for at most 256 bytes. Use the same
 * random resource manager as crypto/rand in go-qnx. Propagate every failure. */
int signalberry_getentropy(void *buffer, size_t length) {
    unsigned char *dest = buffer;
    int fd;
    if (length > 256) { errno = EIO; return -1; }
    if (length == 0) return 0;
    do { fd = open("/dev/urandom", O_RDONLY | O_CLOEXEC); } while (fd < 0 && errno == EINTR);
    if (fd < 0) return -1;
    while (length) {
        ssize_t n = read(fd, dest, length);
        if (n < 0 && errno == EINTR) continue;
        if (n <= 0) {
            int cause = n == 0 ? EIO : errno;
            close(fd);
            errno = cause;
            return -1;
        }
        dest += n;
        length -= (size_t)n;
    }
    return close(fd);
}
