// Compile as a library for armv7-unknown-nto-qnx650 with the patched libc.
use std::mem::{offset_of, size_of};

const _: () = {
    assert!(libc::AF_INET6 == 24 && libc::MSG_NOSIGNAL == 0x800);
    assert!(libc::TCP_KEEPALIVE == 4);
    assert!(size_of::<libc::stat>() == 72);
    assert!(offset_of!(libc::stat, st_size) == 8);
    assert!(size_of::<libc::sigaction>() == 16);
    assert!(size_of::<libc::sockaddr_in6>() == 28);
    assert!(size_of::<libc::pthread_mutex_t>() == 8);
    assert!(size_of::<libc::timespec>() == 8);
};
