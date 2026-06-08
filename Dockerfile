FROM golang:1.25-alpine AS builder

RUN apk add --no-cache ca-certificates

WORKDIR /build
COPY go.mod go.sum main.go ./
COPY web ./web
RUN CGO_ENABLED=0 go build -o libretts .

FROM alpine:3.19

RUN apk add --no-cache ca-certificates

WORKDIR /app
COPY --from=builder /build/libretts .
COPY --from=builder /build/web ./web

EXPOSE 8080

ENTRYPOINT ["/app/libretts"]