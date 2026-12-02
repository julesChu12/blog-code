#include <poll.h>
#include <stdio.h>
#include <stdlib.h>
#include <sys/select.h>
#include <sys/socket.h>
#include <unistd.h>

#ifdef __linux__
#include <sys/epoll.h>
#endif

static void check(int ok, const char *operation) {
    if (!ok) {
        perror(operation);
        exit(EXIT_FAILURE);
    }
}

int main(void) {
    int sockets[2];
    check(socketpair(AF_UNIX, SOCK_STREAM, 0, sockets) == 0, "socketpair");

    int reader = sockets[0];
    if (reader >= FD_SETSIZE) {
        fputs("socket fd exceeds select's FD_SETSIZE\n", stderr);
        return EXIT_FAILURE;
    }

#ifdef __linux__
    int epoll_fd = epoll_create1(EPOLL_CLOEXEC);
    check(epoll_fd >= 0, "epoll_create1");
    struct epoll_event registered = {.events = EPOLLIN, .data.fd = reader};
    check(epoll_ctl(epoll_fd, EPOLL_CTL_ADD, reader, &registered) == 0, "epoll_ctl");
#endif

    // 三次检查期间保留同一个字节，便于比较各接口如何报告可读状态。
    check(write(sockets[1], "G", 1) == 1, "write");

    fd_set readable;
    FD_ZERO(&readable);
    FD_SET(reader, &readable);
    check(select(reader + 1, &readable, NULL, NULL, NULL) >= 0, "select");
    printf("select: readable=%d\n", FD_ISSET(reader, &readable) != 0);

    struct pollfd watched = {.fd = reader, .events = POLLIN};
    check(poll(&watched, 1, -1) >= 0, "poll");
    printf("poll: readable=%d\n", (watched.revents & POLLIN) != 0);

#ifdef __linux__
    struct epoll_event ready;
    check(epoll_wait(epoll_fd, &ready, 1, -1) == 1, "epoll_wait");
    printf("epoll: readable=%d\n", ready.data.fd == reader && (ready.events & EPOLLIN) != 0);
    close(epoll_fd);
#endif

    char byte;
    check(read(reader, &byte, 1) == 1, "read");
    printf("read: %c\n", byte);

    close(sockets[0]);
    close(sockets[1]);
}
