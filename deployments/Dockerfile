FROM golang:1.27-alpine AS builder

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY cmd ./cmd
COPY internal ./internal

RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -o /out/gateway ./cmd/gateway \
    && CGO_ENABLED=0 GOOS=linux go build -trimpath -o /out/admin ./cmd/admin

FROM alpine:3.21

RUN adduser -D -H -u 10001 gatekeeper
USER gatekeeper

WORKDIR /app
COPY --from=builder /out/gateway /app/gateway
COPY --from=builder /out/admin /app/admin

EXPOSE 8080 8081
ENTRYPOINT ["/app/gateway"]
