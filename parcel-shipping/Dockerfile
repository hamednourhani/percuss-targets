FROM golang:1.24-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/server ./cmd/server
COPY internal/service ./internal/service
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /out/server ./cmd/server

FROM alpine:3.21
WORKDIR /app
COPY --from=builder /out/server /app/server
EXPOSE 8080 8081
ENTRYPOINT ["/app/server"]
