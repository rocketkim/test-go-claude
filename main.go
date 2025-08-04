package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/ioutil"
	"log"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"github.com/gorilla/websocket"
	"github.com/rs/cors"
	"golang.org/x/term"
)

// Application modes
const (
	ModeProxy  = "proxy"
	ModeServer = "server"
)

// Message types for WebSocket communication
const (
	MessageTypeInput       = "input"
	MessageTypeOutput      = "output"
	MessageTypeError       = "error"
	MessageTypeStatus      = "status"
	MessageTypeEnhancement = "enhancement"
	MessageTypeResize      = "resize"
	MessageTypePing        = "ping"
	MessageTypePong        = "pong"
)

// WebSocket message structures
type WSMessage struct {
	Type      string      `json:"type"`
	Data      interface{} `json:"data"`
	SessionID string      `json:"sessionId,omitempty"`
	Timestamp time.Time   `json:"timestamp"`
}

type InputData struct {
	Text string `json:"text"`
}

type OutputData struct {
	Text        string       `json:"text"`
	HTML        string       `json:"html,omitempty"`
	IsStreaming bool         `json:"isStreaming"`
	Enhancement *Enhancement `json:"enhancement,omitempty"`
}

type Enhancement struct {
	Type    string   `json:"type"`
	Options []string `json:"options,omitempty"`
}

type ResizeData struct {
	Rows int `json:"rows"`
	Cols int `json:"cols"`
}

// Session represents a Claude CLI session
type Session struct {
	ID         string
	PTY        *os.File
	Process    *exec.Cmd
	Created    time.Time
	LastActive time.Time
	ClientConn *websocket.Conn
	Buffer     *RingBuffer
	mu         sync.Mutex
}

// SessionManager manages all active sessions
type SessionManager struct {
	sessions map[string]*Session
	mu       sync.RWMutex
}

// RingBuffer for session output buffering
type RingBuffer struct {
	data []byte
	size int
	head int
	mu   sync.Mutex
}

// Server configuration
type Server struct {
	sessionManager *SessionManager
	upgrader       websocket.Upgrader
	router         *mux.Router
}

// ProxyState for PTY proxy mode
type ProxyState struct {
	ptmx            *os.File
	oldTermState    *term.State
	outputBuffer    *bytes.Buffer
	bufferMutex     sync.Mutex
	inPermPrompt    bool
	permPromptLines []string
}

var (
	mode   = flag.String("mode", ModeProxy, "Application mode: 'proxy' for PTY proxy, 'server' for streaming server")
	port   = flag.String("port", "8080", "Port for server mode")
	server *Server
)

func main() {
	flag.Parse()

	switch *mode {
	case ModeProxy:
		runProxyMode()
	case ModeServer:
		runServerMode()
	default:
		log.Fatalf("Invalid mode: %s. Use 'proxy' or 'server'", *mode)
	}
}

// PTY Proxy Mode
func runProxyMode() {
	fmt.Println("🔌 Starting Claude CLI PTY Proxy...")
	proxy := &ProxyState{
		outputBuffer: bytes.NewBuffer(nil),
	}

	if err := proxy.run(); err != nil {
		log.Fatalf("Error: %v", err)
	}
}

func (p *ProxyState) run() error {
	// Create command
	c := exec.Command("claude")

	// Start the command with a pty
	var err error
	p.ptmx, err = pty.Start(c)
	if err != nil {
		return fmt.Errorf("failed to start pty: %w", err)
	}
	defer func() { _ = p.ptmx.Close() }()

	// Handle pty size
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGWINCH)
	go func() {
		for range ch {
			if err := pty.InheritSize(os.Stdin, p.ptmx); err != nil {
				log.Printf("error resizing pty: %s", err)
			}
		}
	}()
	ch <- syscall.SIGWINCH // Initial resize

	// Set stdin in raw mode
	p.oldTermState, err = term.MakeRaw(int(os.Stdin.Fd()))
	if err != nil {
		return fmt.Errorf("failed to set raw mode: %w", err)
	}
	defer func() { _ = term.Restore(int(os.Stdin.Fd()), p.oldTermState) }()

	// Handle signals
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	// Create done channel
	done := make(chan struct{})

	// Copy stdin to pty
	go p.handleInput(done)

	// Copy pty to stdout with enhancements
	go p.handleOutput(done)

	// Wait for signal or completion
	select {
	case <-sigCh:
		term.Restore(int(os.Stdin.Fd()), p.oldTermState)
		fmt.Println("\r\nShutting down...")
	case <-done:
		// Normal completion
	}

	return nil
}

func (p *ProxyState) handleInput(done chan struct{}) {
	buf := make([]byte, 1024)
	for {
		n, err := os.Stdin.Read(buf)
		if err != nil {
			if err != io.EOF {
				log.Printf("Error reading stdin: %v", err)
			}
			done <- struct{}{}
			return
		}

		// Check if we're in a permission prompt
		if p.inPermPrompt {
			// Handle arrow keys in permission prompt
			if n == 3 && buf[0] == 27 && buf[1] == 91 {
				switch buf[2] {
				case 65: // Up arrow
					// Send up arrow to Claude
					p.ptmx.Write(buf[:n])
					continue
				case 66: // Down arrow
					// Send down arrow to Claude
					p.ptmx.Write(buf[:n])
					continue
				}
			}
		}

		// Forward input to PTY
		if _, err := p.ptmx.Write(buf[:n]); err != nil {
			log.Printf("Error writing to pty: %v", err)
			done <- struct{}{}
			return
		}
	}
}

func (p *ProxyState) handleOutput(done chan struct{}) {
	buf := make([]byte, 4096)
	for {
		n, err := p.ptmx.Read(buf)
		if err != nil {
			if err != io.EOF {
				log.Printf("Error reading from pty: %v", err)
			}
			done <- struct{}{}
			return
		}

		// Process the output
		p.processOutput(buf[:n])

		// Write to stdout
		if _, err := os.Stdout.Write(buf[:n]); err != nil {
			log.Printf("Error writing to stdout: %v", err)
			done <- struct{}{}
			return
		}
	}
}

func (p *ProxyState) processOutput(data []byte) {
	p.bufferMutex.Lock()
	defer p.bufferMutex.Unlock()

	// Add to buffer
	p.outputBuffer.Write(data)

	// Get current buffer content
	content := p.outputBuffer.String()

	// Check for permission prompt patterns
	if !p.inPermPrompt && p.detectPermissionPrompt(content) {
		p.inPermPrompt = true
		p.showEnhancementHint()
	}

	// Check if permission prompt ended
	if p.inPermPrompt && strings.Contains(content, "╰") {
		p.inPermPrompt = false
		// Reset buffer after prompt
		p.outputBuffer.Reset()
	}

	// Keep buffer size reasonable
	if p.outputBuffer.Len() > 10000 {
		// Keep last 5000 bytes
		temp := p.outputBuffer.Bytes()
		p.outputBuffer.Reset()
		if len(temp) > 5000 {
			p.outputBuffer.Write(temp[len(temp)-5000:])
		}
	}
}

func (p *ProxyState) detectPermissionPrompt(content string) bool {
	// Look for Claude's permission prompt patterns
	patterns := []string{
		`╭─+╮`,
		`│.*command.*│`,
		`Do you want to proceed\?`,
		`❯.*Yes`,
	}

	for _, pattern := range patterns {
		if matched, _ := regexp.MatchString(pattern, content); matched {
			return true
		}
	}

	return false
}

func (p *ProxyState) showEnhancementHint() {
	// Show a subtle hint about enhanced navigation
	go func() {
		time.Sleep(100 * time.Millisecond) // Small delay to let prompt render

		// Save cursor position
		fmt.Print("\033[s")

		// Move to bottom of screen and show hint
		fmt.Print("\033[999B") // Move down
		fmt.Print("\033[2K")   // Clear line
		fmt.Print("\r\033[90m[Enhanced Mode: Use ↑/↓ arrows to navigate, Enter to select, 1-3 for direct selection]\033[0m")

		// Restore cursor position
		fmt.Print("\033[u")

		// Hide hint after 3 seconds
		time.Sleep(3 * time.Second)
		fmt.Print("\033[s")
		fmt.Print("\033[999B")
		fmt.Print("\033[2K")
		fmt.Print("\033[u")
	}()
}

// Server Mode
func runServerMode() {
	fmt.Printf("🚀 Starting Claude CLI Streaming Server on port %s...\n", *port)

	// Initialize server
	server = &Server{
		sessionManager: &SessionManager{
			sessions: make(map[string]*Session),
		},
		upgrader: websocket.Upgrader{
			CheckOrigin: func(r *http.Request) bool {
				// Configure CORS properly in production
				return true
			},
			ReadBufferSize:  1024,
			WriteBufferSize: 1024,
		},
	}

	// Setup routes
	server.setupRoutes()

	// Start server
	log.Printf("Claude Stream Server listening on :%s", *port)
	if err := http.ListenAndServe(":"+*port, server.router); err != nil {
		log.Fatal("Server failed:", err)
	}
}

func (s *Server) setupRoutes() {
	s.router = mux.NewRouter()

	// WebSocket endpoints
	s.router.HandleFunc("/ws/session", s.handleWebSocket)

	// REST API endpoints
	s.router.HandleFunc("/api/session", s.createSession).Methods("POST")
	s.router.HandleFunc("/api/session/{id}", s.deleteSession).Methods("DELETE")
	s.router.HandleFunc("/api/session/{id}/status", s.getSessionStatus).Methods("GET")
	s.router.HandleFunc("/api/session/{id}/input", s.sendInput).Methods("POST")

	// SSE endpoint
	s.router.HandleFunc("/sse/stream/{id}", s.handleSSE)

	// Health check
	s.router.HandleFunc("/health", s.healthCheck).Methods("GET")

	// File API endpoints
	s.router.HandleFunc("/api/files", s.listFiles).Methods("GET")
	s.router.HandleFunc("/api/file", s.getFile).Methods("GET")
	s.router.HandleFunc("/api/file", s.saveFile).Methods("POST")
	s.router.HandleFunc("/api/diff", s.getDiff).Methods("GET")
	
	// SSE for real-time diff updates
	s.router.HandleFunc("/api/sse/diff", s.handleDiffSSE)

	// Serve the main HTML file
	s.router.HandleFunc("/", s.serveHTML).Methods("GET")
	
	// Serve static files (this should be last)
	s.router.PathPrefix("/static/").Handler(http.StripPrefix("/static/", http.FileServer(http.Dir("."))))

	// Apply CORS
	c := cors.New(cors.Options{
		AllowedOrigins:   []string{"*"}, // Configure properly in production
		AllowedMethods:   []string{"GET", "POST", "DELETE", "OPTIONS"},
		AllowedHeaders:   []string{"*"},
		AllowCredentials: true,
	})

	// Wrap the router with CORS
	s.router.Use(func(next http.Handler) http.Handler {
		return c.Handler(next)
	})
}

func (s *Server) handleWebSocket(w http.ResponseWriter, r *http.Request) {
	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("WebSocket upgrade failed: %v", err)
		return
	}
	defer conn.Close()

	// Create or get session
	sessionID := r.URL.Query().Get("sessionId")
	var session *Session

	if sessionID != "" {
		session = s.sessionManager.GetSession(sessionID)
	}

	if session == nil {
		// Create new session
		session, err = s.sessionManager.CreateSession()
		if err != nil {
			conn.WriteJSON(WSMessage{
				Type:      MessageTypeError,
				Data:      map[string]string{"error": "Failed to create session"},
				Timestamp: time.Now(),
			})
			return
		}
	}

	session.ClientConn = conn

	// Send session ID to client
	conn.WriteJSON(WSMessage{
		Type: MessageTypeStatus,
		Data: map[string]string{
			"sessionId": session.ID,
			"status":    "connected",
		},
		Timestamp: time.Now(),
	})

	// Start PTY output handler
	go s.handlePTYOutput(session)

	// Set up ping/pong handlers for connection keep-alive
	conn.SetPongHandler(func(string) error {
		session.LastActive = time.Now()
		return nil
	})
	
	// Start periodic ping
	pingTicker := time.NewTicker(30 * time.Second)
	defer pingTicker.Stop()
	
	go func() {
		for {
			select {
			case <-pingTicker.C:
				if err := conn.WriteJSON(WSMessage{
					Type:      MessageTypePing,
					Timestamp: time.Now(),
				}); err != nil {
					log.Printf("Ping failed for session %s: %v", session.ID, err)
					return
				}
			}
		}
	}()

	// Handle incoming messages
	for {
		var msg WSMessage
		if err := conn.ReadJSON(&msg); err != nil {
			log.Printf("WebSocket read error for session %s: %v", session.ID, err)
			break
		}

		session.LastActive = time.Now()

		switch msg.Type {
		case MessageTypeInput:
			s.handleInput(session, msg)
		case MessageTypeResize:
			s.handleResize(session, msg)
		case MessageTypePing:
			conn.WriteJSON(WSMessage{
				Type:      MessageTypePong,
				Timestamp: time.Now(),
			})
		case MessageTypePong:
			// Pong received, connection is alive
			log.Printf("Pong received from session %s", session.ID)
		}
	}
	
	log.Printf("WebSocket handler exiting for session %s", session.ID)
}

func (s *Server) handleInput(session *Session, msg WSMessage) {
	inputData, ok := msg.Data.(map[string]interface{})
	if !ok {
		log.Printf("Invalid input data format for session %s", session.ID)
		return
	}

	text, ok := inputData["text"].(string)
	if !ok {
		log.Printf("Invalid text format for session %s", session.ID)
		return
	}

	// Write to PTY
	session.mu.Lock()
	defer session.mu.Unlock()

	if session.PTY != nil {
		// Don't modify the input - send it raw to the PTY
		// The terminal and Claude CLI will handle line endings and special characters
		
		log.Printf("Writing to PTY for session %s: %q (len=%d)", session.ID, text, len(text))
		n, err := session.PTY.Write([]byte(text))
		if err != nil {
			log.Printf("Error writing to PTY for session %s: %v", session.ID, err)
		} else {
			log.Printf("Wrote %d bytes to PTY for session %s", n, session.ID)
		}
	} else {
		log.Printf("PTY is nil for session %s", session.ID)
	}
}

func (s *Server) handleResize(session *Session, msg WSMessage) {
	resizeData, ok := msg.Data.(map[string]interface{})
	if !ok {
		return
	}

	rows, _ := resizeData["rows"].(float64)
	cols, _ := resizeData["cols"].(float64)

	if session.PTY != nil {
		pty.Setsize(session.PTY, &pty.Winsize{
			Rows: uint16(rows),
			Cols: uint16(cols),
		})
	}
}

func (s *Server) handlePTYOutput(session *Session) {
	buf := make([]byte, 4096)
	
	// Send initial connection message
	if session.ClientConn != nil {
		session.ClientConn.WriteJSON(WSMessage{
			Type: MessageTypeOutput,
			Data: OutputData{
				Text:        "Claude CLI session starting...\n",
				IsStreaming: true,
			},
			Timestamp: time.Now(),
		})
	}
	
	// Add a small delay to let Claude CLI initialize
	time.Sleep(100 * time.Millisecond)
	
	log.Printf("Starting PTY output handler for session %s", session.ID)
	
	consecutiveErrors := 0
	for {
		// Check if session is still valid
		session.mu.Lock()
		if session.PTY == nil {
			session.mu.Unlock()
			log.Printf("PTY is nil for session %s", session.ID)
			break
		}
		pty := session.PTY
		session.mu.Unlock()
		
		n, err := pty.Read(buf)
		if err != nil {
			
			if err == io.EOF {
				log.Printf("PTY EOF for session %s", session.ID)
				break
			}
			
			consecutiveErrors++
			log.Printf("PTY read error for session %s (error %d): %v", session.ID, consecutiveErrors, err)
			
			if consecutiveErrors > 10 {
				// Too many consecutive errors, exit
				if session.ClientConn != nil {
					session.ClientConn.WriteJSON(WSMessage{
						Type: MessageTypeError,
						Data: map[string]string{
							"error": "Claude CLI session ended",
						},
						Timestamp: time.Now(),
					})
				}
				break
			}
			
			// Wait a bit before retrying
			time.Sleep(100 * time.Millisecond)
			continue
		}
		
		// Reset error counter on successful read
		consecutiveErrors = 0

		if n > 0 {
			output := buf[:n]
			
			log.Printf("Read %d bytes from PTY for session %s: %q", n, session.ID, string(output))

			// Buffer the output
			session.Buffer.Write(output)

			// Send to client
			if session.ClientConn != nil {
				err := session.ClientConn.WriteJSON(WSMessage{
					Type: MessageTypeOutput,
					Data: OutputData{
						Text:        string(output),
						IsStreaming: true,
						Enhancement: s.detectEnhancement(output),
					},
					Timestamp: time.Now(),
				})
				if err != nil {
					log.Printf("WebSocket write error for session %s: %v", session.ID, err)
					break
				}
			}
		}
	}
	
	log.Printf("PTY output handler exiting for session %s", session.ID)
}

func (s *Server) detectEnhancement(output []byte) *Enhancement {
	// Detect permission prompts or other enhanceable content
	outputStr := string(output)

	if containsPermissionPrompt(outputStr) {
		return &Enhancement{
			Type:    "permission_prompt",
			Options: []string{"Yes", "No", "Cancel"},
		}
	}

	return nil
}

func containsPermissionPrompt(output string) bool {
	// Enhanced detection logic
	patterns := []string{
		`╭─+╮`,
		`│.*command.*│`,
		`Do you want to proceed\?`,
		`❯.*Yes`,
	}

	for _, pattern := range patterns {
		if matched, _ := regexp.MatchString(pattern, output); matched {
			return true
		}
	}
	return false
}

func (s *Server) createSession(w http.ResponseWriter, r *http.Request) {
	session, err := s.sessionManager.CreateSession()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{
		"sessionId": session.ID,
		"status":    "created",
	})
}

func (s *Server) deleteSession(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	sessionID := vars["id"]

	s.sessionManager.DeleteSession(sessionID)

	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) getSessionStatus(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	sessionID := vars["id"]

	session := s.sessionManager.GetSession(sessionID)
	if session == nil {
		http.Error(w, "Session not found", http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"sessionId":  session.ID,
		"created":    session.Created,
		"lastActive": session.LastActive,
		"connected":  session.ClientConn != nil,
	})
}

func (s *Server) sendInput(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	sessionID := vars["id"]

	session := s.sessionManager.GetSession(sessionID)
	if session == nil {
		http.Error(w, "Session not found", http.StatusNotFound)
		return
	}

	var input InputData
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	session.mu.Lock()
	defer session.mu.Unlock()

	if session.PTY != nil {
		session.PTY.Write([]byte(input.Text))
	}

	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) handleSSE(w http.ResponseWriter, r *http.Request) {
	// Server-Sent Events implementation
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	vars := mux.Vars(r)
	sessionID := vars["id"]

	session := s.sessionManager.GetSession(sessionID)
	if session == nil {
		fmt.Fprintf(w, "event: error\ndata: Session not found\n\n")
		return
	}

	// TODO: Implement SSE streaming
	fmt.Fprintf(w, "event: connected\ndata: {\"sessionId\": \"%s\"}\n\n", sessionID)
	w.(http.Flusher).Flush()
}

func (s *Server) healthCheck(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"status":    "healthy",
		"sessions":  s.sessionManager.CountSessions(),
		"timestamp": time.Now(),
	})
}

// SessionManager methods
func (sm *SessionManager) CreateSession() (*Session, error) {
	sm.mu.Lock()
	defer sm.mu.Unlock()

	// Start Claude CLI with PTY
	cmd := exec.Command("claude")
	
	// Set environment for Claude CLI
	cmd.Env = append(os.Environ(), 
		"TERM=xterm-256color",
		"CLAUDE_CLI_INTERACTIVE=true",
	)
	
	ptmx, err := pty.Start(cmd)
	if err != nil {
		return nil, fmt.Errorf("failed to start Claude CLI: %w", err)
	}

	// Set initial PTY size
	pty.Setsize(ptmx, &pty.Winsize{
		Rows: 24,
		Cols: 80,
	})

	session := &Session{
		ID:         uuid.New().String(),
		PTY:        ptmx,
		Process:    cmd,
		Created:    time.Now(),
		LastActive: time.Now(),
		Buffer:     NewRingBuffer(1024 * 1024), // 1MB buffer
	}

	sm.sessions[session.ID] = session
	
	log.Printf("Created new Claude CLI session: %s", session.ID)

	return session, nil
}

func (sm *SessionManager) GetSession(id string) *Session {
	sm.mu.RLock()
	defer sm.mu.RUnlock()
	return sm.sessions[id]
}

func (sm *SessionManager) DeleteSession(id string) {
	sm.mu.Lock()
	defer sm.mu.Unlock()

	if session, exists := sm.sessions[id]; exists {
		session.mu.Lock()
		if session.PTY != nil {
			session.PTY.Close()
		}
		if session.Process != nil {
			session.Process.Process.Kill()
		}
		if session.ClientConn != nil {
			session.ClientConn.Close()
		}
		session.mu.Unlock()

		delete(sm.sessions, id)
	}
}

func (sm *SessionManager) CountSessions() int {
	sm.mu.RLock()
	defer sm.mu.RUnlock()
	return len(sm.sessions)
}

// RingBuffer implementation
func NewRingBuffer(size int) *RingBuffer {
	return &RingBuffer{
		data: make([]byte, size),
		size: size,
	}
}

func (rb *RingBuffer) Write(p []byte) (n int, err error) {
	rb.mu.Lock()
	defer rb.mu.Unlock()

	n = len(p)
	for i := 0; i < n; i++ {
		rb.data[rb.head] = p[i]
		rb.head = (rb.head + 1) % rb.size
	}
	return n, nil
}

// File API structures
type FileInfo struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	Status string `json:"status,omitempty"` // modified, added, deleted
}

type FileContent struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

type DiffUpdate struct {
	File   string `json:"file"`
	Diff   string `json:"diff"`
	Status string `json:"status,omitempty"`
}

// File API handlers
func (s *Server) listFiles(w http.ResponseWriter, r *http.Request) {
	// Get git status to find modified files
	cmd := exec.Command("git", "status", "--porcelain")
	output, err := cmd.Output()
	if err != nil {
		http.Error(w, "Failed to get git status", http.StatusInternalServerError)
		return
	}

	statusMap := make(map[string]string)
	lines := strings.Split(string(output), "\n")
	for _, line := range lines {
		if len(line) > 3 {
			status := strings.TrimSpace(line[:2])
			filename := strings.TrimSpace(line[3:])
			
			switch status {
			case "M", "MM":
				statusMap[filename] = "modified"
			case "A", "AM":
				statusMap[filename] = "added"
			case "D":
				statusMap[filename] = "deleted"
			case "??":
				statusMap[filename] = "untracked"
			}
		}
	}

	// List all files in the current directory
	var files []FileInfo
	err = filepath.Walk(".", func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		// Skip hidden files and directories
		if strings.HasPrefix(filepath.Base(path), ".") {
			if info.IsDir() && path != "." {
				return filepath.SkipDir
			}
			return nil
		}

		// Skip directories and non-text files
		if info.IsDir() || isBinaryFile(path) {
			return nil
		}

		// Skip node_modules and other common directories
		if strings.Contains(path, "node_modules") || 
		   strings.Contains(path, "vendor") ||
		   strings.Contains(path, ".git") {
			return nil
		}

		file := FileInfo{
			Name: filepath.Base(path),
			Path: path,
		}

		if status, ok := statusMap[path]; ok {
			file.Status = status
		}

		files = append(files, file)
		return nil
	})

	if err != nil {
		http.Error(w, "Failed to list files", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(files)
}

func (s *Server) getFile(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	if path == "" {
		http.Error(w, "Path parameter required", http.StatusBadRequest)
		return
	}

	// Security check - prevent path traversal
	cleanPath := filepath.Clean(path)
	if strings.Contains(cleanPath, "..") {
		http.Error(w, "Invalid path", http.StatusBadRequest)
		return
	}

	content, err := ioutil.ReadFile(cleanPath)
	if err != nil {
		http.Error(w, "Failed to read file", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/plain")
	w.Write(content)
}

func (s *Server) saveFile(w http.ResponseWriter, r *http.Request) {
	var fileContent FileContent
	if err := json.NewDecoder(r.Body).Decode(&fileContent); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	// Security check - prevent path traversal
	cleanPath := filepath.Clean(fileContent.Path)
	if strings.Contains(cleanPath, "..") {
		http.Error(w, "Invalid path", http.StatusBadRequest)
		return
	}

	err := ioutil.WriteFile(cleanPath, []byte(fileContent.Content), 0644)
	if err != nil {
		http.Error(w, "Failed to save file", http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusOK)
}

func (s *Server) getDiff(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	if path == "" {
		http.Error(w, "Path parameter required", http.StatusBadRequest)
		return
	}

	// Get git diff for the file
	cmd := exec.Command("git", "diff", path)
	output, err := cmd.Output()
	if err != nil {
		// Try diff against HEAD if file is staged
		cmd = exec.Command("git", "diff", "--cached", path)
		output, err = cmd.Output()
		if err != nil {
			// If both fail, return empty diff (no changes)
			w.Header().Set("Content-Type", "text/plain")
			w.Write([]byte(""))
			return
		}
	}

	w.Header().Set("Content-Type", "text/plain")
	w.Write(output)
}

func (s *Server) handleDiffSSE(w http.ResponseWriter, r *http.Request) {
	// Set headers for SSE
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("Access-Control-Allow-Origin", "*")

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "Streaming unsupported", http.StatusInternalServerError)
		return
	}

	// Send initial connection message
	fmt.Fprintf(w, "event: connected\ndata: {\"status\": \"connected\"}\n\n")
	flusher.Flush()

	// Create a ticker for periodic diff updates
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	// Track client disconnect
	notify := r.Context().Done()

	// Keep track of last known file states
	lastStates := make(map[string]string)

	for {
		select {
		case <-ticker.C:
			// Get current git status
			cmd := exec.Command("git", "status", "--porcelain")
			output, err := cmd.Output()
			if err != nil {
				continue
			}

			// Parse modified files
			lines := strings.Split(string(output), "\n")
			for _, line := range lines {
				if len(line) > 3 && (strings.HasPrefix(line, " M") || strings.HasPrefix(line, "M ")) {
					filename := strings.TrimSpace(line[3:])
					
					// Get diff for this file
					diffCmd := exec.Command("git", "diff", filename)
					diffOutput, err := diffCmd.Output()
					if err != nil {
						continue
					}

					diffStr := string(diffOutput)
					
					// Check if diff has changed
					if lastDiff, ok := lastStates[filename]; !ok || lastDiff != diffStr {
						lastStates[filename] = diffStr
						
						// Send update
						update := DiffUpdate{
							File: filename,
							Diff: diffStr,
							Status: "modified",
						}
						
						data, _ := json.Marshal(update)
						fmt.Fprintf(w, "data: %s\n\n", data)
						flusher.Flush()
					}
				}
			}

		case <-notify:
			// Client disconnected
			return
		}
	}
}

// Helper function to check if a file is binary
func isBinaryFile(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	binaryExts := []string{
		".exe", ".dll", ".so", ".dylib", ".bin",
		".jpg", ".jpeg", ".png", ".gif", ".bmp", ".ico",
		".pdf", ".doc", ".docx", ".xls", ".xlsx",
		".zip", ".tar", ".gz", ".rar", ".7z",
		".mp3", ".mp4", ".avi", ".mov", ".wmv",
		".ttf", ".otf", ".woff", ".woff2",
		".pyc", ".pyo", ".class", ".o", ".a",
	}

	for _, binExt := range binaryExts {
		if ext == binExt {
			return true
		}
	}
	return false
}

func (s *Server) serveHTML(w http.ResponseWriter, r *http.Request) {
	http.ServeFile(w, r, "terminal-demo.html")
}
