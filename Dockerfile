# syntax=docker/dockerfile:1
#
# Run the image (do not compile in the image): Only install commonly used tools and put in the **precompiled Linux single binary**.
# Binaries are cross-compiled by CI's binaries job (pure Go, no QEMU) and placed according to the target architecture
# dist/<TARGETARCH>/artex of the build context. In this way, when building multiple architectures, arm64 only needs to simulate the apt layer.
# No more simulating Next/Go compilation, much faster.
#
# When manually building an image locally, prepare the binary yourself first:
#   cd web && npm run build:static && cd ..
#   cp -r web/out server/webui/dist
#   CGO_ENABLED=0 GOARCH=amd64 go build -tags embedui -o dist/amd64/artex ./cmd/artex
#   docker build -t artex:local .
FROM debian:bookworm-slim
ARG TARGETARCH
# The main service image only retains the minimum basic dependencies required to run the ARTEX Go control plane;
# The penetration toolchain and Playwright/Chromium have been split into a standalone sandbox image (Dockerfile.sandbox).
RUN apt-get update && apt-get install -y --no-install-recommends \
      ca-certificates curl tzdata \
    && rm -rf /var/lib/apt/lists/*
WORKDIR /app
ENV TZ=Asia/Shanghai
# Precompiled corresponding architecture binary (dist/amd64/artex or dist/arm64/artex)
COPY dist/${TARGETARCH}/artex /app/artex
# Guardian startup script: After the process exits, press the exit code to decide whether to restart it. One-click page update relies on it to complete the change.
# It is also responsible for forwarding SIGTERM to artex - docker stop only sends the signal to PID 1,
# If it is not forwarded, artex will not be able to receive or shut down gracefully, and will be hard-killed by SIGKILL after 10 seconds.
COPY start.sh /app/start.sh
RUN chmod +x /app/artex /app/start.sh
COPY skills/ /app/skills/
# The control plane runs as non-root (compose defaults to ARTEX_RUN_AS=1000:1000); /app is owned by this user,
# Only by "one-click update" of the page can the binary be replaced in the writable layer of the container. There is no longer a root process in the entire container,
# Therefore, even if the control plane is compromised and /app/artex is rewritten, root cannot be recovered.
RUN mkdir -p /app/data && chown -R 1000:1000 /app
# data/(SQLite + jwt.key) persistence point
VOLUME ["/app/data"]
EXPOSE 8787 8788
ENTRYPOINT ["/app/start.sh"]
CMD ["-addr", ":8787", "-proxy", ":8788"]
