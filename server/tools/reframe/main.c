// 独立进程使用镜像中 libvips 42 的稳定 C ABI。输入与输出只借用父进程传入的文件描述符。
#include <stdlib.h>
#include <string.h>
#include <stdio.h>
typedef struct VipsImage Image;
extern int vips_init(const char *);
extern void vips_shutdown(void);
extern Image *vips_image_new_from_file(const char *, ...);
extern int vips_image_get_width(const Image *);
extern int vips_image_get_height(const Image *);
extern int vips_image_get_n_pages(Image *);
extern int vips_autorot(Image *, Image **, ...);
extern int vips_extract_area(Image *, Image **, int, int, int, int, ...);
extern int vips_rot(Image *, Image **, int, ...);
extern int vips_flip(Image *, Image **, int, ...);
extern int vips_jpegsave(Image *, const char *, ...);
extern int vips_colourspace(Image *, Image **, int, ...);

int main(int argc, char **argv) {
    if (argc < 5 || argc > 8 || vips_init(argv[0])) return 1;
    Image *src = vips_image_new_from_file("/proc/self/fd/3", NULL), *frame, *out;
    if (!src || vips_image_get_n_pages(src) != 1 ||
        (long long)vips_image_get_width(src)*vips_image_get_height(src) > 120000000 ||
        vips_autorot(src, &frame, NULL)) return 2;
    int x = atoi(argv[1]), y = atoi(argv[2]), w = atoi(argv[3]), h = atoi(argv[4]);
    if (w < 1 || h < 1 || x < 0 || y < 0 || x > vips_image_get_width(frame)-w ||
        y > vips_image_get_height(frame)-h || vips_extract_area(frame, &out, x,y,w,h,NULL)) return 3;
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
    if (vips_colourspace(out,&rgb,22,NULL) ||
        vips_jpegsave(rgb,"/proc/self/fd/4","Q",96,"strip",1,NULL)) return 5;
    vips_shutdown();
    return 0;
}
