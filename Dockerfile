FROM golang:1.25-alpine AS builder
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o pfa ./cmd/pfa

FROM alpine:latest
WORKDIR /app
RUN apk add --no-cache ca-certificates
# Templates and SQL migrations are embedded in the binary (embed.FS), so no
# extra COPY is needed. Uploaded images live under PFA_IMAGE_DIR; on Railway
# this is ephemeral unless a volume is mounted there.
COPY --from=builder /app/pfa .
ENV PORT=8080
ENV PFA_IMAGE_DIR=/data/img
CMD ["./pfa", "serve"]
