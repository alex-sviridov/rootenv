FROM alpine:3.21

# After changing the version, copy its lines from checksums.txt of the release to pocketbase.sha256.
ARG PB_VERSION=0.43.3
ARG TARGETARCH

ADD https://ganigeorgiev.com/meta/pocketbase/pocketbase/download/v${PB_VERSION}/pocketbase_${PB_VERSION}_linux_${TARGETARCH}.zip /tmp/
COPY pocketbase.sha256 /tmp/
RUN cd /tmp && grep "pocketbase_${PB_VERSION}_linux_${TARGETARCH}.zip" pocketbase.sha256 | sha256sum -c && \
    apk upgrade --no-cache && \
    apk add --no-cache unzip ca-certificates && \
    unzip /tmp/pocketbase_*.zip -d /app/ && \
    apk del unzip && \
    rm /tmp/pocketbase* && \
    addgroup -S -g 10001 backend && adduser -S -u 10001 -G backend backend

WORKDIR /app

COPY --chown=backend:backend ./pb_migrations ./pb_migrations
COPY --chown=backend:backend ./pb_hooks ./pb_hooks

EXPOSE 8090
HEALTHCHECK --interval=30s --timeout=5s --start-period=30s --retries=3 \
    CMD wget -qO /dev/null http://localhost:8090/api/health

USER backend

CMD ["/bin/sh", "-c", "/app/pocketbase serve --http=0.0.0.0:8090 --origins=\"${PB_ORIGINS:-*}\""]
