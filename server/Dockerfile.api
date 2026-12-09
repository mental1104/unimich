# 构建上下文为仓库外的冻结工具目录与静态 Go 二进制；不在运行镜像安装或编译依赖。
# 稳定原生依赖在前，公开资源/版本清单随后，Web 与业务程序最后复制。
FROM scratch
WORKDIR /usr/src/app
# 稳定工具层：只有实际工具或依赖升级才重新打包，不随提交号、分支名或当前时间改变。
COPY postgres-runtime/ /
COPY compression-runtime/ /
COPY profile-image-runtime/ /
COPY panorama-runtime/ /
COPY search-unicode-runtime/ /
COPY photo-edit-metadata-runtime/ /
COPY photo-edit-image-runtime/ /
COPY restic-runtime/ /
COPY restic-proxy-runtime/ /
# 保留当前生产镜像已有的内容索引维护工具；它不随API进程自动执行。
COPY content-inventory /content-inventory
# 保留安装身份、GeoNames、CA、版权与真实工具版本；放在大工具层之后避免证书/通知更新使其失效。
COPY geodata/ /build/geodata/
COPY identity/ /
COPY certs/ /etc/ssl/certs/
COPY notices/ /usr/share/doc/unimich/
COPY build-versions/ /build/
ENV PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin \
    MAGICK_CONFIGURE_PATH=/etc/ImageMagick \
    IMMICH_FORK_INSTA360_ENABLED=true \
    VK_DRIVER_FILES=/usr/lib/jellyfin-ffmpeg/share/vulkan/icd.d/intel_icd.x86_64.json \
    LD_LIBRARY_PATH=/usr/lib/wsl/lib
# 经常变化的静态页面和 API 二进制独立放在最后；不使用 COPY . . 引入无关源码或状态。
COPY web-runtime/ /build/www/
COPY binary /immich-api
# 来源提交放在业务层之后，不因版本标记变化使稳定工具层失效。
ARG UNIMICH_SOURCE_REVISION=unknown
LABEL org.opencontainers.image.revision="${UNIMICH_SOURCE_REVISION}"
ENTRYPOINT ["/immich-api"]
