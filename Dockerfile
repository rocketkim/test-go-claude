# Multi-stage build for optimized image
FROM golang:1.21-alpine AS builder

# Install build dependencies
RUN apk add --no-cache git gcc musl-dev

# Set working directory
WORKDIR /build

# Copy go mod files
COPY go.mod go.sum ./

# Download dependencies
RUN go mod download

# Copy source code
COPY . .

# Build the consolidated application binary
RUN CGO_ENABLED=0 GOOS=linux go build -a -installsuffix cgo -o claude-app main.go

# Final stage - minimal runtime image
FROM alpine:latest

# Install runtime dependencies
RUN apk add --no-cache \
    ca-certificates \
    nodejs \
    npm \
    tini

# Install Claude CLI globally
RUN npm install -g @anthropic-ai/claude-cli

# Create non-root user
RUN addgroup -g 1000 claude && \
    adduser -u 1000 -G claude -s /bin/sh -D claude

# Copy binary from builder
COPY --from=builder /build/claude-app /usr/local/bin/

# Create necessary directories
RUN mkdir -p /var/log/claude-stream && \
    chown -R claude:claude /var/log/claude-stream

# Switch to non-root user
USER claude

# Expose port
EXPOSE 8080

# Use tini for proper signal handling
ENTRYPOINT ["/sbin/tini", "--"]

# Run the server in server mode
CMD ["claude-app", "-mode=server"]