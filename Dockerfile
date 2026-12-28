FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
ARG TARGETOS TARGETARCH VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o /out/cookbook .

FROM alpine:3.22
RUN apk add --no-cache ca-certificates poppler-utils tini \
 && adduser -D -H -u 1000 cookbook \
 && mkdir /data && chown cookbook /data
COPY --from=build /out/cookbook /usr/local/bin/cookbook
USER cookbook
ENV COOKBOOK_DATA=/data COOKBOOK_LISTEN=:8080
EXPOSE 8080
VOLUME ["/data"]
HEALTHCHECK --interval=1m --timeout=10s CMD ["cookbook", "health"]
ENTRYPOINT ["/sbin/tini", "--", "/usr/local/bin/cookbook"]
CMD ["serve"]
