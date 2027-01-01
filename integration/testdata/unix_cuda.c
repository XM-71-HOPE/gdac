// Small, auditable CUDA Driver API fixture. Requires only a C compiler,
// libc and libdl at build time. There is no fallback if the driver fails.
#define _GNU_SOURCE
#include <dlfcn.h>
#include <errno.h>
#include <fcntl.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/prctl.h>
#include <unistd.h>

#define LOAD(name, ...) \
    int (*name)(__VA_ARGS__) = (int (*)(__VA_ARGS__))dlsym(lib, #name); \
    if (!name) { fprintf(stderr, "missing %s\n", #name); return 2; }
#define RUN(call) do { \
    int code = (call); \
    if (code) { fprintf(stderr, "%s failed with CUDA error %d\n", #call, code); return 3; } \
} while (0)

static const char ptx[] =
    ".version 7.0\n.target sm_70\n.address_size 64\n"
    ".visible .entry add(.param .u64 out, .param .u32 a, .param .u32 b) {\n"
    ".reg .u64 p;\n.reg .u32 x,y;\n"
    "ld.param.u64 p,[out];\nld.param.u32 x,[a];\nld.param.u32 y,[b];\n"
    "add.u32 x,x,y;\nst.global.u32 [p],x;\nret;\n}\n";

int main(int argc, char **argv) {
    if (getuid() != 45101 || getgid() != 45101 || geteuid() != getuid() ||
        prctl(PR_GET_NO_NEW_PRIVS, 0, 0, 0, 0) != 1) {
        fputs("missing test identity or no_new_privs\n", stderr);
        return 1;
    }
    // Never print mappings. Check only that this PID can read its own
    // maps after the two execs, while unrelated process metadata is denied.
    int maps = open("/proc/self/maps", O_RDONLY | O_CLOEXEC);
    char first;
    if (maps < 0 || read(maps, &first, 1) != 1) { perror("self maps"); return 1; }
    close(maps);
    if (setenv("CUDA_LOG_FILE", "stderr", 1)) return 1;
    fprintf(stderr, "GPU launcher: self maps readable\n");
    const char *assigned = getenv("CUDA_VISIBLE_DEVICES");
    if (!assigned || strlen(assigned) != 40 || strncmp(assigned, "GPU-", 4))
        return 1;

    // Make direct open attempts independent of the CUDA visibility hint.
    // Do not initialize a context on any other card.
    char wanted[41];
    memcpy(wanted, assigned, sizeof wanted);
    if (unsetenv("CUDA_VISIBLE_DEVICES")) return 1;
    int opened = 0;
    const char *device = NULL;
    for (int i = 1; i < argc; i++) {
        if (strncmp(argv[i], "/dev/nvidia", 11) ||
            !argv[i][11] || strspn(argv[i] + 11, "0123456789") != strlen(argv[i] + 11))
            return 1;
        int fd = open(argv[i], O_RDWR | O_CLOEXEC | O_NONBLOCK);
        if (fd >= 0) { close(fd); device = argv[i]; ++opened; continue; }
        if (errno != EACCES && errno != EPERM) {
            fprintf(stderr, "inconclusive direct open %s: %s\n", argv[i], strerror(errno));
            return 1;
        }
        fprintf(stderr, "denied direct open %s: %s\n", argv[i], strerror(errno));
    }
    if (opened != 1) { fprintf(stderr, "directly opened %d device nodes, expected one\n", opened); return 1; }
    if (setenv("CUDA_VISIBLE_DEVICES", wanted, 1)) return 1;
    void *lib = dlopen("libcuda.so.1", RTLD_NOW | RTLD_LOCAL);
    if (!lib) { fprintf(stderr, "CUDA driver: %s\n", dlerror()); return 2; }
    LOAD(cuInit, unsigned);
    LOAD(cuDeviceGetCount, int *);
    LOAD(cuDeviceGet, int *, int);
    LOAD(cuDeviceGetUuid, unsigned char *, int);
    LOAD(cuDevicePrimaryCtxRetain, void **, int);
    LOAD(cuCtxSetCurrent, void *);
    LOAD(cuModuleLoadData, void **, const void *);
    LOAD(cuModuleGetFunction, void **, void *, const char *);
    LOAD(cuMemAlloc_v2, uint64_t *, size_t);
    LOAD(cuLaunchKernel, void *, unsigned, unsigned, unsigned, unsigned, unsigned,
         unsigned, unsigned, void *, void **, void **);
    LOAD(cuCtxSynchronize, void);
    LOAD(cuMemcpyDtoH_v2, void *, uint64_t, size_t);
    LOAD(cuMemFree_v2, uint64_t);
    LOAD(cuModuleUnload, void *);
    LOAD(cuDevicePrimaryCtxRelease_v2, int);
    RUN(cuInit(0));
    int count = 0, dev = -1;
    RUN(cuDeviceGetCount(&count));
    if (count != 1) { fprintf(stderr, "expected one CUDA card, found %d\n", count); return 3; }
    RUN(cuDeviceGet(&dev, 0));
    unsigned char uuid[16];
    RUN(cuDeviceGetUuid(uuid, dev));
    char actual[41] = "GPU-";
    char *s = actual + 4;
    for (int i = 0; i < 16; i++) {
        if (i == 4 || i == 6 || i == 8 || i == 10) *s++ = '-';
        s += sprintf(s, "%02x", uuid[i]);
    }
    if (strcmp(actual, wanted)) { fprintf(stderr, "CUDA UUID mismatch %s vs %s\n", actual, wanted); return 3; }
    void *ctx = NULL, *mod = NULL, *fn = NULL;
    RUN(cuDevicePrimaryCtxRetain(&ctx, dev));
    RUN(cuCtxSetCurrent(ctx));
    RUN(cuModuleLoadData(&mod, ptx));
    RUN(cuModuleGetFunction(&fn, mod, "add"));
    uint64_t ptr = 0;
    uint32_t a = 20, b = 22, result = 0;
    RUN(cuMemAlloc_v2(&ptr, sizeof result));
    void *args[] = {&ptr, &a, &b};
    RUN(cuLaunchKernel(fn, 1, 1, 1, 1, 1, 1, 0, NULL, args, NULL));
    RUN(cuCtxSynchronize());
    RUN(cuMemcpyDtoH_v2(&result, ptr, sizeof result));
    RUN(cuMemFree_v2(ptr));
    RUN(cuModuleUnload(mod));
    RUN(cuCtxSetCurrent(NULL));
    RUN(cuDevicePrimaryCtxRelease_v2(dev));
    if (result != a + b) return 4;
    printf("%s %u uid=%u allowed=%s denied=%d\n", actual, result, (unsigned)getuid(), device, argc - 2);
    return 0;
}
