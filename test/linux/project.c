// Tries, as an instance's user, to take files out of the project by which XFS counts the disk limit.
//   project refused <folder>         every spelling of the ways out must be refused, and no other ioctl command
//   project escape <folder> <bytes>  goes both ways out and prints how many bytes each let it write
#define _GNU_SOURCE
#include <errno.h>
#include <fcntl.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/ioctl.h>
#include <sys/mman.h>
#include <sys/syscall.h>
#include <unistd.h>
#include <linux/fs.h>

static const uint32_t commands[] = {0x401c5820, 0x40086602, 0x40046602};
static int failed;

static void want(int ok, const char *what, uint64_t command) {
	if (ok) return;
	printf("%s: ioctl %#llx answered %s\n", what, (unsigned long long)command, strerror(errno));
	failed = 1;
}

#ifdef __x86_64__
// The 32-bit system call, which a 64-bit program can make too.
static int ioctl32(int fd, uint32_t command, uint32_t arg) {
	int r;
	__asm__ volatile("int $0x80" : "=a"(r) : "a"(54), "b"(fd), "c"(command), "d"(arg) : "memory", "r8", "r9", "r10", "r11");
	if (r >= 0) return r;
	errno = -r;
	return -1;
}
#endif

static void refused(int folder) {
	int null = open("/dev/null", O_RDWR);
	static char zero[64];
	for (int c = 0; c < 3; c++) {
		for (int bit = 31; bit < 64; bit++) { // the kernel ignores the upper half
			uint64_t command = commands[c] | (bit == 31 ? 0 : 1ull << bit);
			errno = 0;
			want(syscall(SYS_ioctl, folder, command, zero) == -1 && errno == EPERM, "not refused", command);
		}
		want(syscall(SYS_ioctl, folder, 0xffffffff00000000 | commands[c], zero) == -1 && errno == EPERM, "not refused", commands[c]);
		for (int bit = 0; bit < 32; bit++) {
			uint32_t command = commands[c] ^ 1u << bit;
			errno = 0;
			syscall(SYS_ioctl, null, command, zero);
			want(errno != EPERM, "refused", command);
		}
#ifdef __x86_64__
		void *low = mmap(0, 4096, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS | MAP_32BIT, -1, 0);
		errno = 0;
		want(ioctl32(folder, commands[c], (uint32_t)(uintptr_t)low) == -1 && errno == EPERM, "not refused to 32-bit programs", commands[c]);
		errno = 0;
		ioctl32(null, commands[c] ^ 1, (uint32_t)(uintptr_t)low);
		want(errno != EPERM, "refused to 32-bit programs", commands[c] ^ 1);
#endif
	}
	errno = 0;
	want(syscall(469, folder, "", zero, 24, AT_EMPTY_PATH) == -1 && (errno == EPERM || errno == ENOSYS), "file_setattr", 0);
}

static long long fill(int fd, long long bytes) {
	static char block[1 << 20];
	long long done = 0;
	memset(block, 'x', sizeof block);
	for (ssize_t n; done < bytes && (n = write(fd, block, sizeof block)) > 0;) done += n;
	close(fd);
	return done;
}

int main(int argc, char **argv) {
	if (argc < 3 || chdir(argv[2])) return 2;
	int folder = open(".", O_RDONLY);
	if (argc == 3) {
		refused(folder);
		return failed;
	}
	struct fsxattr attr;
	int fd = open("moved", O_CREAT | O_RDWR | O_TRUNC, 0600);
	if (ioctl(fd, FS_IOC_FSGETXATTR, &attr)) return 2;
	attr.fsx_projid = 0;
	attr.fsx_xflags &= ~FS_XFLAG_PROJINHERIT;
	int r = ioctl(fd, FS_IOC_FSSETXATTR, &attr);
	fprintf(stderr, "another project for a file: %s\n", r ? strerror(errno) : "done");
	printf("%lld ", fill(fd, atoll(argv[3])));

	int flags;
	if (ioctl(folder, FS_IOC_GETFLAGS, &flags)) return 2;
	flags &= ~FS_PROJINHERIT_FL;
	r = ioctl(folder, FS_IOC_SETFLAGS, &flags);
	fprintf(stderr, "no project for what is made in a folder: %s\n", r ? strerror(errno) : "done");
	printf("%lld\n", fill(open("outside", O_CREAT | O_RDWR | O_TRUNC, 0600), atoll(argv[3])));
	return 0;
}
