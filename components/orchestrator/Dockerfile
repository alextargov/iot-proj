## Build from the repository root:
## docker build -f components/orchestrator/Dockerfile -t iot-orchestrator .
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS builder

WORKDIR /src/components/orchestrator

#
# Download dependencies
#

COPY components/orchestrator/go.mod components/orchestrator/go.sum ./
COPY components/controller/go.mod components/controller/go.sum ../controller/
# cache deps before building and copying source so that we don't need to re-download as much
# and so that source changes don't invalidate our downloaded layer
RUN go mod download -x

#
# Copy files
#

COPY components/controller ../controller
COPY components/orchestrator .

#
# Build app
#

ARG TARGETOS TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -mod=readonly -v -o /app/orchestrator ./cmd/orchestrator

FROM alpine:3.19
WORKDIR /app

#
# Copy binary
#

RUN apk --no-cache add curl ca-certificates
USER 1000:1000

COPY --from=builder /app /app
#
# Run app
#

CMD ["/app/orchestrator"]
