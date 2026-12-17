// 独立进程使用镜像中 libvips 42 的稳定 C ABI。输入与输出只借用父进程传入的文件描述符。
#include <sys/mman.h>
#include <sys/stat.h>
#include <unistd.h>
#include <turbojpeg.h>
#include <stdlib.h>
#include <string.h>
#include <stdio.h>
typedef struct VipsImage Image;
extern int vips_init(const char *);
extern Image *vips_image_new_from_file(const char *, ...);
extern int vips_image_get_width(const Image *);
extern int vips_image_get_height(const Image *);
extern int vips_image_get_n_pages(Image *);
extern int vips_autorot(Image *, Image **, ...);
extern int vips_extract_area(Image *, Image **, int, int, int, int, ...);
extern int vips_rot(Image *, Image **, int, ...);
extern int vips_flip(Image *, Image **, int, ...);
extern int vips_jpegsave_buffer(Image *, void **, size_t *, ...);
extern int vips_colourspace(Image *, Image **, int, ...);

extern int vips_image_get_orientation(Image *);
extern int vips_image_get_typeof(Image *, const char *);
extern int vips_image_get_blob(Image *, const char *, const void **, size_t *);

// 不复制旧缩略图和坐标。仅把 RGB 色彩配置按 ICC APP2 规范分段写回。
static int save_jpeg(Image *src, const unsigned char *data, size_t len) {
    const void *profile = NULL;
    size_t size = 0;
    if (len < 2 || len > (128UL << 20)) return 5;
    if (vips_image_get_typeof(src, "icc-profile-data") &&
        vips_image_get_blob(src, "icc-profile-data", &profile, &size)) return 5;
    const unsigned char *icc = profile;
    if (size < 128 || memcmp(icc + 16, "RGB ", 4)) size = 0;
    const size_t chunk = 65519;
    if (size > chunk * 255) return 5;
    FILE *file = fdopen(4, "wb");
    if (!file) return 5;
    fwrite(data, 1, 2, file);
    for (size_t offset = 0; offset < size; offset += chunk) {
        size_t n = size - offset < chunk ? size - offset : chunk;
        unsigned char header[] = {0xff, 0xe2, (n + 16) >> 8, (n + 16) & 255};
        fwrite(header, 1, 4, file);
        fwrite("ICC_PROFILE", 1, 12, file);
        fputc(offset / chunk + 1, file);
        fputc((size + chunk - 1) / chunk, file);
        fwrite(icc + offset, 1, n, file);
    }
    fwrite(data + 2, 1, len - 2, file);
    int failed = ferror(file);
    return fclose(file) || failed ? 5 : 0;
}

// 返回 -1 表示需按精确像素边界渲染。禁止把未对齐的起点向左上取整。
static int crop_jpeg(Image *src, int x, int y, int w, int h) {
    struct stat st;
    unsigned char magic[2];
    if (vips_image_get_orientation(src) != 1 || fstat(3, &st) || st.st_size < 2 ||
        st.st_size > (256L << 20) || pread(3, magic, 2, 0) != 2 ||
        magic[0] != 0xff || magic[1] != 0xd8) return -1;
    unsigned char *input = mmap(NULL, st.st_size, PROT_READ, MAP_PRIVATE, 3, 0);
    if (input == MAP_FAILED) return -1;
    tjhandle handle = tjInitTransform();
    int width, height, sampling, color, result = -1;
    unsigned char *output = NULL;
    unsigned long length = 0;
    tjtransform crop = {.r = {x, y, w, h}, .options = TJXOPT_CROP | TJXOPT_COPYNONE};
    if (handle && !tjDecompressHeader3(handle, input, st.st_size, &width, &height, &sampling, &color) &&
        width == vips_image_get_width(src) && height == vips_image_get_height(src) &&
        (color == TJCS_YCbCr || color == TJCS_GRAY) && sampling >= 0 && sampling < TJ_NUMSAMP &&
        x % tjMCUWidth[sampling] == 0 && y % tjMCUHeight[sampling] == 0) {
        result = 5;
        if (!tjTransform(handle, input, st.st_size, 1, &output, &length, &crop, TJFLAG_STOPONWARNING) &&
            !tjDecompressHeader3(handle, output, length, &width, &height, &sampling, &color) &&
            width == w && height == h) result = save_jpeg(src, output, length);
    }
    tjFree(output);
    if (handle) tjDestroy(handle);
    munmap(input, st.st_size);
    return result;
}

int main(int argc, char **argv) {
    if (argc < 5 || argc > 8 || vips_init(argv[0])) return 1;
    Image *src = vips_image_new_from_file("/proc/self/fd/3", NULL), *frame, *out;
    if (!src || vips_image_get_n_pages(src) != 1 ||
        (long long)vips_image_get_width(src)*vips_image_get_height(src) > 120000000 ||
        vips_autorot(src, &frame, NULL)) return 2;
    int x = atoi(argv[1]), y = atoi(argv[2]), w = atoi(argv[3]), h = atoi(argv[4]);
    if (w < 1 || h < 1 || x < 0 || y < 0 || x > vips_image_get_width(frame)-w ||
        y > vips_image_get_height(frame)-h || vips_extract_area(frame, &out, x,y,w,h,NULL)) return 3;
    if (argc == 5) {
        int result = crop_jpeg(src, x, y, w, h);
        if (result >= 0) return result;
    }
    // 将用户操作按原顺序作用于方向校正后的裁剪区域。
    for (int i=5; i<argc; i++) {
        Image *next;
        const char *op = argv[i];
        if (!strcmp(op,"horizontal") || !strcmp(op,"vertical")) {
            if (vips_flip(out, &next, !strcmp(op,"vertical"), NULL)) return 4;
        } else {
            int angle = atoi(op);
            if (angle < 0 || angle > 270 || angle%90 || vips_rot(out,&next,angle/90,NULL)) return 4;
        }
        out = next;
    }
    // 输出独立 JPEG，去除旧缩略图、方向和旧坐标，再由调用者白名单复制拍摄信息。
    Image *rgb;
    void *data = NULL;
    size_t len = 0;
    if (vips_colourspace(out,&rgb,22,NULL) ||
        vips_jpegsave_buffer(rgb, &data, &len, "Q", 100, "subsample-mode", 2, "strip", 1, NULL)) return 5;
    return save_jpeg(src, data, len);
}
