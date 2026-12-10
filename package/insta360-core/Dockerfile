FROM ubuntu:24.04 AS build
RUN apt-get update && apt-get install -y --no-install-recommends \
    build-essential cmake pkg-config ffmpeg libavformat-dev libavcodec-dev libavutil-dev libswscale-dev libgtest-dev \
    && rm -rf /var/lib/apt/lists/*
WORKDIR /src
COPY . .
RUN cmake -S . -B /build -DCMAKE_BUILD_TYPE=Release -DINSTA360_BUILD_MEDIA_TOOLS=ON \
    && cmake --build /build -j2 && ctest --test-dir /build --output-on-failure

FROM ubuntu:24.04
RUN apt-get update && apt-get install -y --no-install-recommends libavformat60 libavcodec60 libavutil58 libswscale7 libstdc++6 \
    && rm -rf /var/lib/apt/lists/*
COPY --from=build /build/insta360-export /usr/local/bin/insta360-export
ENTRYPOINT ["insta360-export"]
