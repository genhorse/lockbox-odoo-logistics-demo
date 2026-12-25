# Build stage with Go and embedded templates
FROM golang:1.26-alpine AS builder
WORKDIR /src

# Copy module file, source code, and embedded HTML templates
COPY go.mod main.go ./
COPY templates ./templates

# Fetch dependencies and build a static binary (no CGO)
RUN go get github.com/lib/pq@v1.10.9
RUN go mod tidy
RUN CGO_ENABLED=0 GOOS=linux go build -o /out/lb_logistics .

# Minimal runtime image
FROM alpine:latest
# Install CA certificates so HTTPS calls to OSRM work cleanly
RUN apk --no-cache add ca-certificates

WORKDIR /app
COPY --from=builder /out/lb_logistics /app/lb_logistics
COPY fleet_specs.json /app/fleet_specs.json

EXPOSE 8096
CMD ["/app/lb_logistics"]
