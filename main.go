package main

import (
	"bytes"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
	"golang.org/x/term"
)

type ProxyState struct {
	ptmx            *os.File
	oldTermState    *term.State
	outputBuffer    *bytes.Buffer
	bufferMutex     sync.Mutex
	inPermPrompt    bool
	permPromptLines []string
}

func main() {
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