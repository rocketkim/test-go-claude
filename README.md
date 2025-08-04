# Go Claude CLI Proxy & Streaming Server

A Go application that provides both a PTY proxy for enhanced Claude CLI terminal experience and a WebSocket/SSE streaming server for frontend applications.

## Features

- **Dual Mode Operation**: Run as PTY proxy or streaming server
- **Real-time Streaming**: Stream Claude CLI responses to web frontends via WebSocket
- **Full Terminal Emulation**: Proper handling of ANSI escape sequences and terminal controls
- **Session Management**: Multiple concurrent Claude CLI sessions
- **Enhanced Terminal Experience**: Arrow key navigation and permission prompt detection

## Installation

```bash
# Install dependencies
go mod download

# Build the application
go build -o claude-app main.go
```

## Usage

### PTY Proxy Mode (Terminal)

For an enhanced Claude CLI experience in your terminal:

```bash
./claude-app -mode=proxy
```

Features:
- Real-time character streaming
- Arrow key navigation in permission prompts
- Enhanced visual hints

### Streaming Server Mode (Frontend)

To stream Claude CLI to web applications:

```bash
./claude-app -mode=server -port=8080
```

Then open `terminal-demo.html` in your browser for a full terminal experience.

## API Endpoints

### WebSocket
- `ws://localhost:8080/ws/session` - Real-time bidirectional communication

### REST API
- `POST /api/session` - Create new Claude CLI session
- `DELETE /api/session/{id}` - Delete session
- `GET /api/session/{id}/status` - Get session status
- `POST /api/session/{id}/input` - Send input to session
- `GET /health` - Health check

### Server-Sent Events
- `GET /sse/stream/{id}` - One-way streaming (coming soon)

## WebSocket Protocol

### Client → Server Messages

```json
{
  "type": "input",
  "data": {
    "text": "your command here"
  }
}
```

### Server → Client Messages

```json
{
  "type": "output",
  "data": {
    "text": "Claude's response",
    "isStreaming": true
  }
}
```

## Docker Support

```bash
# Build Docker image
docker build -t claude-stream .

# Run with Docker Compose
docker-compose up -d
```

## Testing

```bash
# Test build
./test-build.sh

# Test server endpoints
./test-server.sh
```

## Requirements

- Go 1.21+
- Claude CLI installed (`npm install -g @anthropic-ai/claude-cli`)
- Unix-like system (macOS, Linux)

## License

MIT