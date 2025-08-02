package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"
)

func main() {
	if err := runClaudeCodeCLI(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func runClaudeCodeCLI() error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)

	go func() {
		<-sigChan
		fmt.Println("\nReceived interrupt signal, shutting down...")
		cancel()
	}()


	fmt.Println("Claude Code CLI Runner - Enter your prompts below:")
	fmt.Println("Type 'exit' or 'quit' to exit, Ctrl+C to force quit")
	fmt.Println("----------------------------------------")

	// Handle user input
	go func() {
		scanner := bufio.NewScanner(os.Stdin)
		for {
			select {
			case <-ctx.Done():
				return
			default:
				fmt.Print("\n> ")
				if !scanner.Scan() {
					if scanner.Err() != nil {
						fmt.Fprintf(os.Stderr, "Error reading input: %v\n", scanner.Err())
					}
					return
				}
				
				input := strings.TrimSpace(scanner.Text())
				if input == "exit" || input == "quit" {
					cancel()
					return
				}
				
				if input == "" {
					continue
				}
				
				fmt.Printf("INPUT: %s\n", input)
				
				// Start claude process for this input
				go func(prompt string) {
					runSinglePrompt(ctx, prompt)
				}(input)
			}
		}
	}()

	// Wait for context cancellation
	<-ctx.Done()
	return nil
}

func runSinglePrompt(ctx context.Context, prompt string) {
	// Start loading animation
	stopLoading := make(chan bool)
	var wg sync.WaitGroup
	wg.Add(1)
	
	go func() {
		defer wg.Done()
		showLoadingIndicator(stopLoading)
	}()

	// Try stream-json first, fallback to regular text if it fails
	useStreaming := true
	var cmd *exec.Cmd
	
	if useStreaming {
		cmd = exec.CommandContext(ctx, "claude", "--print", "--output-format", "stream-json", "--verbose", prompt)
	} else {
		cmd = exec.CommandContext(ctx, "claude", "--print", prompt)
	}
	
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		stopLoading <- true
		wg.Wait()
		fmt.Fprintf(os.Stderr, "Error creating stdout pipe: %v\n", err)
		return
	}
	
	stderr, err := cmd.StderrPipe()
	if err != nil {
		stopLoading <- true
		wg.Wait()
		fmt.Fprintf(os.Stderr, "Error creating stderr pipe: %v\n", err)
		return
	}

	if err := cmd.Start(); err != nil {
		stopLoading <- true
		wg.Wait()
		fmt.Fprintf(os.Stderr, "Error starting claude: %v\n", err)
		return
	}

	// Stop loading and start streaming output
	stopLoading <- true
	wg.Wait()
	
	fmt.Printf("\n🤖 Claude is responding:\n")
	fmt.Println("─────────────────────────")

	// Stream output based on mode
	if useStreaming {
		go streamJSONOutput(stdout)
	} else {
		go streamTextOutput(stdout)
	}
	go streamOutput(stderr, "ERROR")

	if err := cmd.Wait(); err != nil {
		if ctx.Err() == nil {
			fmt.Fprintf(os.Stderr, "\nClaude command failed: %v\n", err)
			// If streaming failed, try again with regular text mode
			if useStreaming {
				fmt.Println("Retrying with text mode...")
				runSinglePromptText(ctx, prompt)
				return
			}
		}
	}
	
	fmt.Println("\n─────────────────────────")
	fmt.Printf("✅ Response complete at %s\n", time.Now().Format("15:04:05"))
}

func runSinglePromptText(ctx context.Context, prompt string) {
	cmd := exec.CommandContext(ctx, "claude", "--print", prompt)
	
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error creating stdout pipe: %v\n", err)
		return
	}
	
	stderr, err := cmd.StderrPipe()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error creating stderr pipe: %v\n", err)
		return
	}

	if err := cmd.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "Error starting claude: %v\n", err)
		return
	}

	fmt.Printf("\n🤖 Claude is responding (text mode):\n")
	fmt.Println("─────────────────────────")

	go streamTextOutput(stdout)
	go streamOutput(stderr, "ERROR")

	if err := cmd.Wait(); err != nil {
		if ctx.Err() == nil {
			fmt.Fprintf(os.Stderr, "\nClaude command failed: %v\n", err)
		}
	}
	
	fmt.Println("\n─────────────────────────")
	fmt.Printf("✅ Response complete at %s\n", time.Now().Format("15:04:05"))
}

func showLoadingIndicator(stop chan bool) {
	frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
	i := 0
	
	fmt.Printf("\n%s Claude is thinking", frames[i])
	
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	
	for {
		select {
		case <-stop:
			fmt.Printf("\r                                    \r") // Clear the loading line
			return
		case <-ticker.C:
			i = (i + 1) % len(frames)
			fmt.Printf("\r%s Claude is thinking", frames[i])
		}
	}
}

func streamJSONOutput(reader io.Reader) {
	scanner := bufio.NewScanner(reader)
	
	for scanner.Scan() {
		line := scanner.Text()
		if strings.TrimSpace(line) == "" {
			continue
		}
		
		// Parse the streaming JSON from Claude CLI
		var streamData map[string]interface{}
		if err := json.Unmarshal([]byte(line), &streamData); err != nil {
			// If it's not JSON, print as-is
			fmt.Print(line)
			continue
		}
		
		// Handle different types of JSON messages from Claude CLI
		if msgType, ok := streamData["type"].(string); ok {
			switch msgType {
			case "assistant":
				// Extract content from assistant message
				if message, ok := streamData["message"].(map[string]interface{}); ok {
					if content, ok := message["content"].([]interface{}); ok {
						for _, item := range content {
							if contentItem, ok := item.(map[string]interface{}); ok {
								if text, ok := contentItem["text"].(string); ok {
									fmt.Print(text)
								}
							}
						}
					}
				}
			case "result":
				// Final result - we can extract the result text if needed
				if result, ok := streamData["result"].(string); ok {
					// Only print if we haven't already printed from assistant message
					if !strings.Contains(result, "\n") {
						fmt.Print(result)
					}
				}
			case "system":
				// System messages - usually initialization, skip for cleaner output
				continue
			default:
				// Unknown type, skip
				continue
			}
		}
	}
	
	if err := scanner.Err(); err != nil {
		fmt.Fprintf(os.Stderr, "\nError reading JSON stream: %v\n", err)
	}
}

func streamTextOutput(reader io.Reader) {
	scanner := bufio.NewScanner(reader)
	for scanner.Scan() {
		line := scanner.Text()
		fmt.Println(line)
	}
	if err := scanner.Err(); err != nil {
		fmt.Fprintf(os.Stderr, "\nError reading text stream: %v\n", err)
	}
}

func streamOutput(reader io.Reader, prefix string) {
	scanner := bufio.NewScanner(reader)
	for scanner.Scan() {
		line := scanner.Text()
		timestamp := time.Now().Format("15:04:05")
		fmt.Printf("[%s] %s: %s\n", timestamp, prefix, line)
	}
	if err := scanner.Err(); err != nil {
		fmt.Fprintf(os.Stderr, "Error reading %s: %v\n", prefix, err)
	}
}