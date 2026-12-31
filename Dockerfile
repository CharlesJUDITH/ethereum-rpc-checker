FROM --platform=$BUILDPLATFORM golang:1.27.5 AS builder

WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
ARG COMMIT=none
ARG DATE=unknown
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w -X main.version=$VERSION -X main.commit=$COMMIT -X main.date=$DATE" -o /ethereum-rpc-checker ./cmd/ethereum-rpc-checker

FROM gcr.io/distroless/static-debian12:nonroot

# The configuration is read from /config.yaml by default.
WORKDIR /

COPY --from=builder /ethereum-rpc-checker /ethereum-rpc-checker

EXPOSE 8080

ENTRYPOINT ["/ethereum-rpc-checker"]
