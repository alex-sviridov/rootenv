# Compiles on the machine that builds the image: Go is unstable in an emulator.
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG TARGETARCH
RUN CGO_ENABLED=0 GOARCH=$TARGETARCH go build -o /attempt-controller ./cmd/main.go

FROM gcr.io/distroless/static:nonroot
USER nonroot
COPY --from=builder /attempt-controller /attempt-controller
EXPOSE 8081
HEALTHCHECK --interval=30s --timeout=5s --start-period=30s --retries=3 \
    CMD ["/attempt-controller", "--healthcheck"]
ENTRYPOINT ["/attempt-controller"]
