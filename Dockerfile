# Компилятор всегда работает на архитектуре сборочной машины, а бинарник
# собирается под целевую: образ для сервера (linux/amd64) можно быстро
# собрать на Mac с Apple Silicon.
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
# Пакет github.com/gotd/td/tg (всё API Telegram) требует при компиляции
# около 3 ГБ памяти; GOGC=25 немного снижает пик ценой скорости.
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH GOGC=25 \
    go build -trimpath -ldflags="-s -w" -o /out/blocker ./cmd/blocker

FROM alpine:3
# sqlite — чтобы смотреть базу прямо в контейнере, tzdata — время в отчётах.
RUN apk add --no-cache ca-certificates tzdata sqlite \
    && adduser -D -u 10001 blocker \
    && mkdir -p /data && chown blocker:blocker /data
COPY --from=build /out/blocker /usr/local/bin/blocker
COPY config.yaml /config/config.yaml
USER blocker
ENV CONFIG=/config/config.yaml \
    DATA_DIR=/data
ENTRYPOINT ["blocker"]
CMD ["run"]
