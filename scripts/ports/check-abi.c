#include <netinet/in.h>
#include <netinet/tcp.h>
#include <pthread.h>
#include <signal.h>
#include <stddef.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <time.h>

_Static_assert(AF_INET6 == 24 && MSG_NOSIGNAL == 0x800, "BB10 socket constants");
_Static_assert(TCP_KEEPALIVE == 4, "BB10 TCP_KEEPALIVE option");
_Static_assert(sizeof(struct stat) == 72, "BB10 stat");
_Static_assert(offsetof(struct stat, st_size) == 8, "BB10 st_size");
_Static_assert(sizeof(struct sigaction) == 16, "BB10 sigaction");
_Static_assert(sizeof(struct sockaddr_in6) == 28, "BB10 sockaddr_in6");
_Static_assert(sizeof(pthread_mutex_t) == 8, "BB10 pthread_mutex_t");
_Static_assert(sizeof(struct timespec) == 8, "BB10 timespec");
