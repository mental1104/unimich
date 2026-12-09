# 在冻结 worker 的 libc 基线上构建同版 ICU；只在临时 builder 中安装编译器，运行层不含 Node。
ARG BASE_IMAGE
FROM ${BASE_IMAGE} AS build
USER root
RUN apt-get update && apt-get install -y --no-install-recommends g++ make cmake pkg-config && rm -rf /var/lib/apt/lists/*
COPY icu4c-78.3-sources.tgz /tmp/icu.tgz
RUN printf '%s  %s\n' '3a2e7a47604ba702f345878308e6fefeca612ee895cf4a5f222e7955fabfe0c0' '/tmp/icu.tgz' | sha256sum -c - && mkdir /tmp/icu-build && tar -xzf /tmp/icu.tgz -C /tmp/icu-build
WORKDIR /tmp/icu-build/icu/source
RUN ./runConfigureICU Linux/gcc --prefix=/opt/icu78 --enable-static --disable-shared --with-data-packaging=static --disable-tests --disable-samples --disable-extras --disable-icuio && make -j2 && make install
COPY main.cpp CMakeLists.txt /tmp/unimich-unicode/
RUN cmake -S /tmp/unimich-unicode -B /tmp/unimich-unicode/build -DCMAKE_BUILD_TYPE=Release -DCMAKE_PREFIX_PATH=/opt/icu78 && cmake --build /tmp/unimich-unicode/build -j2 && cmake --install /tmp/unimich-unicode/build --prefix=/opt/unimich-unicode
RUN mkdir -p /opt/unimich-unicode/doc && cp /tmp/icu-build/icu/LICENSE /opt/unimich-unicode/doc/ICU-LICENSE.txt && printf '%s\n' 'ICU 78.3' 'https://github.com/unicode-org/icu/releases/download/release-78.3/icu4c-78.3-sources.tgz' 'SHA-256 3a2e7a47604ba702f345878308e6fefeca612ee895cf4a5f222e7955fabfe0c0' > /opt/unimich-unicode/doc/ICU-SOURCE.txt

# 独立工件镜像供同一黑盒客户端核对文本结果；API 只需复制工具及通知，继续复用已有 libc 层。
FROM scratch AS runtime
COPY --from=build /opt/unimich-unicode/bin/unimich-search-unicode /usr/local/bin/unimich-search-unicode
COPY --from=build /opt/unimich-unicode/doc/ /usr/share/doc/unimich/
COPY --from=build /lib/x86_64-linux-gnu/libm.so.6 /lib/x86_64-linux-gnu/libm.so.6
COPY --from=build /lib/x86_64-linux-gnu/libc.so.6 /lib/x86_64-linux-gnu/libc.so.6
COPY --from=build /lib64/ld-linux-x86-64.so.2 /lib64/ld-linux-x86-64.so.2
ENTRYPOINT ["/usr/local/bin/unimich-search-unicode"]
