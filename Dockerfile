FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/blocker ./cmd/blocker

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
