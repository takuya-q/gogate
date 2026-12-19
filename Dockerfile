FROM golang:1.27-alpine AS builder

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o /out/gogate ./cmd/gateway

FROM alpine:3.21

RUN adduser -D -u 10001 appuser
WORKDIR /app

COPY --from=builder /out/gogate /app/gogate
COPY config.yaml /app/config.yaml

USER appuser
EXPOSE 8080

ENTRYPOINT ["/app/gogate"]
