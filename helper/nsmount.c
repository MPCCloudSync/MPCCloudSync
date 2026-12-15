// mpccloudsync-nsmount: mount (or unmount) a FUSE file system inside MPC's mount namespace and hand the /dev/fuse
// descriptor back to the daemon. The daemon is a Go program, and Go can't join another mount namespace (its threads
// share one fs_struct, so setns(CLONE_NEWNS) fails), so this small single-threaded helper does that part.
//
//   mpccloudsync-nsmount <pid> <mountpoint> <sockfd>   mount; the /dev/fuse fd goes back over unix socket <sockfd>
//   mpccloudsync-nsmount -u <pid> <mountpoint>         lazy unmount
//
// Exit status 0 on success; one line on stderr otherwise.
#define _GNU_SOURCE
#include <errno.h>
#include <fcntl.h>
#include <sched.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mount.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <unistd.h>

static int die(const char *what)
{
    fprintf(stderr, "mpccloudsync-nsmount: %s: %s\n", what, strerror(errno));
    return 1;
}

static int join(const char *pid)
{
    char p[64];
    snprintf(p, sizeof p, "/proc/%s/ns/mnt", pid);
    int fd = open(p, O_RDONLY | O_CLOEXEC);
    if (fd < 0) return die(p);
    if (setns(fd, CLONE_NEWNS) != 0) return die("setns");
    close(fd);
    return 0;
}

static int send_fd(int sock, int fd)
{
    char byte = 'F';
    struct iovec iov = {.iov_base = &byte, .iov_len = 1};
    char ctl[CMSG_SPACE(sizeof(int))];
    memset(ctl, 0, sizeof ctl);
    struct msghdr m = {.msg_iov = &iov, .msg_iovlen = 1, .msg_control = ctl, .msg_controllen = sizeof ctl};
    struct cmsghdr *c = CMSG_FIRSTHDR(&m);
    c->cmsg_level = SOL_SOCKET;
    c->cmsg_type = SCM_RIGHTS;
    c->cmsg_len = CMSG_LEN(sizeof(int));
    memcpy(CMSG_DATA(c), &fd, sizeof(int));
    return sendmsg(sock, &m, 0) == 1 ? 0 : -1;
}

int main(int argc, char **argv)
{
    if (argc == 4 && !strcmp(argv[1], "-u")) {
        if (join(argv[2])) return 1;
        if (umount2(argv[3], MNT_DETACH) != 0 && errno != EINVAL && errno != ENOENT) return die("umount");
        return 0;
    }
    if (argc != 4) {
        fprintf(stderr, "usage: %s <pid> <mountpoint> <sockfd> | -u <pid> <mountpoint>\n", argv[0]);
        return 2;
    }
    int sock = atoi(argv[3]);
    if (join(argv[1])) return 1;
    struct stat st;
    if (stat(argv[2], &st) != 0) return die(argv[2]);
    int fd = open("/dev/fuse", O_RDWR | O_CLOEXEC);
    if (fd < 0) return die("/dev/fuse");
    char opts[200];
    snprintf(opts, sizeof opts, "fd=%d,rootmode=%o,user_id=0,group_id=0,allow_other,max_read=131072", fd,
             st.st_mode & S_IFMT);
    if (mount("mpccloudsync", argv[2], "fuse.mpccloudsync", MS_NOSUID | MS_NODEV, opts) != 0) return die("mount");
    if (send_fd(sock, fd) != 0) {
        umount2(argv[2], MNT_DETACH);
        return die("send");
    }
    return 0;
}
