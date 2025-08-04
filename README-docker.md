# Claude CLI Docker Streaming Server

A containerized Go server that provides real-time streaming interface for frontend applications to interact with Claude CLI.

## Features

- 🚀 **Real-time Streaming**: WebSocket and SSE support for live Claude responses
- 🔄 **Session Management**: Multiple concurrent Claude sessions
- 🔒 **Secure**: JWT authentication ready, rate limiting, input sanitization
- 📊 **Monitoring**: Health checks, metrics, structured logging
- 🎨 **Frontend Ready**: Simple integration with any frontend framework
- 🐳 **Docker Native**: Optimized container with multi-stage builds

## Quick Start

### Prerequisites
- Docker and Docker Compose
- Claude API key (set as environment variable)

### 1. Build and Run

```bash
# Set your Claude API key
export CLAUDE_API_KEY=sk-your-api-key

# Build and start the server
docker-compose up -d

# Check logs
docker-compose logs -f claude-stream

# Check health
curl http://localhost:8080/health
```

### 2. Test with Frontend

Open `frontend-example.html` in your browser and click "Connect" to start interacting with Claude.

## API Documentation

### WebSocket Endpoint

**URL**: `ws://localhost:8080/ws/session`

**Client → Server Messages**:
```json
{
  "type": "input",
  "data": {
    "text": "Hello Claude"
  }
}
```

**Server → Client Messages**:
```json
{
  "type": "output",
  "data": {
    "text": "Claude's response...",
    "isStreaming": true
  },
  "timestamp": "2024-01-01T00:00:00Z"
}
```

### REST API Endpoints

| Method | Endpoint | Description |
|--------|----------|-------------|
| POST | `/api/session` | Create new session |
| DELETE | `/api/session/:id` | Delete session |
| GET | `/api/session/:id/status` | Get session status |
| POST | `/api/session/:id/input` | Send input (alternative to WS) |

### SSE Endpoint

**URL**: `http://localhost:8080/sse/stream/:sessionId`

Server-sent events for read-only streaming.

## Configuration

### Environment Variables

| Variable | Default | Description |
|----------|---------|-------------|
| `CLAUDE_API_KEY` | - | Your Claude API key (required) |
| `PORT` | 8080 | Server port |
| `MAX_SESSIONS` | 100 | Maximum concurrent sessions |
| `SESSION_TIMEOUT` | 30m | Session idle timeout |
| `CORS_ORIGINS` | http://localhost:3000 | Allowed CORS origins |
| `LOG_LEVEL` | info | Logging level |

### Docker Compose Options

```yaml
# Scale horizontally
docker-compose up -d --scale claude-stream=3

# Use with external network
docker-compose -f docker-compose.yml -f docker-compose.prod.yml up -d
```

## Frontend Integration

### JavaScript/TypeScript

```javascript
// WebSocket connection
const ws = new WebSocket('ws://localhost:8080/ws/session');

ws.onmessage = (event) => {
  const msg = JSON.parse(event.data);
  console.log('Claude:', msg.data.text);
};

// Send message
ws.send(JSON.stringify({
  type: 'input',
  data: { text: 'Hello Claude' }
}));
```

### React Example

```jsx
import { useWebSocket } from 'react-websocket-hook';

function ClaudeChat() {
  const { sendMessage, lastMessage } = useWebSocket('ws://localhost:8080/ws/session');
  
  const handleSend = (text) => {
    sendMessage(JSON.stringify({
      type: 'input',
      data: { text }
    }));
  };
  
  return (
    <div>
      {lastMessage && JSON.parse(lastMessage.data).data.text}
    </div>
  );
}
```

## Production Deployment

### 1. Build Production Image

```bash
docker build -t claude-stream:prod -f Dockerfile .
```

### 2. Deploy to Kubernetes

```yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: claude-stream
spec:
  replicas: 3
  selector:
    matchLabels:
      app: claude-stream
  template:
    metadata:
      labels:
        app: claude-stream
    spec:
      containers:
      - name: claude-stream
        image: claude-stream:prod
        ports:
        - containerPort: 8080
        env:
        - name: CLAUDE_API_KEY
          valueFrom:
            secretKeyRef:
              name: claude-secret
              key: api-key
```

### 3. SSL/TLS Setup

Use the included nginx service in docker-compose for SSL termination:

```bash
# Generate SSL certificates
openssl req -x509 -nodes -days 365 -newkey rsa:2048 \
  -keyout ssl/server.key -out ssl/server.crt

# Start with SSL
docker-compose up -d nginx
```

## Monitoring

### Prometheus Metrics

Available at `http://localhost:8080/metrics`:
- `claude_sessions_total`: Total number of sessions
- `claude_messages_total`: Total messages processed
- `claude_errors_total`: Total errors

### Logging

Structured JSON logs are written to `/var/log/claude-stream/`:
```json
{
  "level": "info",
  "timestamp": "2024-01-01T00:00:00Z",
  "message": "Session created",
  "sessionId": "uuid",
  "clientIp": "127.0.0.1"
}
```

## Security

- JWT authentication ready (enable with `AUTH_ENABLED=true`)
- Rate limiting per IP
- Input sanitization
- Session isolation
- Non-root container user
- Resource limits enforced

## Troubleshooting

### Connection Issues
```bash
# Check if server is running
docker-compose ps

# Check server logs
docker-compose logs claude-stream

# Test WebSocket connection
wscat -c ws://localhost:8080/ws/session
```

### Performance Tuning
```bash
# Increase session limit
export MAX_SESSIONS=500

# Adjust memory limits
docker-compose --compatibility up -d
```

## License

MIT License - See LICENSE file for details