# Claude CLI Docker Streaming Architecture

## Overview
A containerized Go service that provides WebSocket/SSE streaming interface for frontend applications to interact with Claude CLI.

## Architecture Components

### 1. Core Service Layer
```
┌─────────────────────────────────────────┐
│         Docker Container                 │
│                                         │
│  ┌─────────────────────────────────┐   │
│  │     Go HTTP/WebSocket Server    │   │
│  │                                 │   │
│  │  - WebSocket Handler            │   │
│  │  - SSE Handler                  │   │
│  │  - REST API                     │   │
│  │  - Session Manager              │   │
│  └────────────┬────────────────────┘   │
│               │                         │
│  ┌────────────▼────────────────────┐   │
│  │      PTY Manager                 │   │
│  │                                 │   │
│  │  - Claude CLI Process           │   │
│  │  - PTY I/O Handling             │   │
│  │  - Stream Processing            │   │
│  └─────────────────────────────────┘   │
└─────────────────────────────────────────┘
```

### 2. API Design

#### WebSocket Endpoints
- `/ws/session` - Main WebSocket connection for bidirectional streaming
- `/ws/terminal` - Raw terminal access (optional)

#### SSE Endpoints
- `/sse/stream` - Server-sent events for output-only streaming

#### REST Endpoints
- `POST /api/session` - Create new Claude session
- `DELETE /api/session/:id` - Terminate session
- `GET /api/session/:id/status` - Get session status
- `POST /api/session/:id/input` - Send input (alternative to WebSocket)

### 3. WebSocket Protocol

```json
// Client -> Server
{
  "type": "input" | "command" | "resize" | "ping",
  "data": {
    "text": "user input",
    "rows": 24,
    "cols": 80
  },
  "sessionId": "uuid"
}

// Server -> Client
{
  "type": "output" | "error" | "status" | "enhancement",
  "data": {
    "text": "Claude response",
    "html": "<formatted output>",
    "isStreaming": true,
    "enhancement": {
      "type": "permission_prompt",
      "options": ["Yes", "No", "Cancel"]
    }
  },
  "timestamp": "2024-01-01T00:00:00Z"
}
```

### 4. Session Management

```go
type Session struct {
    ID          string
    PTY         *os.File
    Process     *exec.Cmd
    Created     time.Time
    LastActive  time.Time
    ClientConn  *websocket.Conn
    Buffer      *RingBuffer
}
```

### 5. Streaming Features

- **Real-time character streaming**: Byte-by-byte transmission
- **Buffering**: Intelligent buffering for performance
- **Compression**: Optional WebSocket compression
- **Heartbeat**: Keep-alive mechanism
- **Reconnection**: Session persistence on disconnect

### 6. Docker Configuration

```dockerfile
# Multi-stage build
FROM golang:1.21-alpine AS builder
RUN apk add --no-cache git
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go build -o claude-stream-server .

FROM alpine:latest
RUN apk add --no-cache ca-certificates nodejs npm
RUN npm install -g @anthropic-ai/claude-cli
COPY --from=builder /app/claude-stream-server /usr/local/bin/
EXPOSE 8080
CMD ["claude-stream-server"]
```

### 7. Environment Variables

```
CLAUDE_API_KEY=sk-xxx
PORT=8080
MAX_SESSIONS=100
SESSION_TIMEOUT=30m
CORS_ORIGINS=http://localhost:3000
AUTH_ENABLED=true
JWT_SECRET=xxx
```

### 8. Security Considerations

- JWT authentication for session creation
- Rate limiting per IP/user
- Input sanitization
- Session isolation
- Resource limits (CPU/Memory per session)

### 9. Frontend Integration Example

```javascript
// WebSocket connection
const ws = new WebSocket('ws://localhost:8080/ws/session');

ws.onopen = () => {
  ws.send(JSON.stringify({
    type: 'input',
    data: { text: 'Hello Claude' }
  }));
};

ws.onmessage = (event) => {
  const msg = JSON.parse(event.data);
  if (msg.type === 'output') {
    terminal.write(msg.data.text);
  }
};

// SSE for read-only streaming
const sse = new EventSource('/sse/stream');
sse.onmessage = (event) => {
  const data = JSON.parse(event.data);
  updateUI(data);
};
```

### 10. Deployment Options

#### Docker Compose
```yaml
version: '3.8'
services:
  claude-stream:
    build: .
    ports:
      - "8080:8080"
    environment:
      - CLAUDE_API_KEY=${CLAUDE_API_KEY}
    volumes:
      - ./data:/data
    restart: unless-stopped
```

#### Kubernetes
- Deployment with horizontal pod autoscaling
- Service with load balancer
- ConfigMap for environment variables
- Persistent volume for session data

### 11. Monitoring & Logging

- Prometheus metrics endpoint
- Structured logging (JSON)
- Session analytics
- Performance metrics
- Error tracking

### 12. Advanced Features

- **Multi-model support**: Switch between Claude models
- **Session recording**: Replay capabilities
- **Collaborative sessions**: Multiple users per session
- **Custom plugins**: Enhancement system
- **Webhooks**: Event notifications