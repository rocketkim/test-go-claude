package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

type GitCLI struct {
	workDir string
	verbose bool
}

func main() {
	cli := &GitCLI{}
	if err := cli.Run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func (g *GitCLI) Run(args []string) error {
	if len(args) == 0 {
		return g.showHelp()
	}

	// Parse global flags
	fs := flag.NewFlagSet("git-cli", flag.ContinueOnError)
	fs.StringVar(&g.workDir, "C", ".", "Run as if git was started in <path>")
	fs.BoolVar(&g.verbose, "v", false, "Verbose output")
	
	// Find where command starts (after flags)
	cmdIndex := 0
	for i, arg := range args {
		if !strings.HasPrefix(arg, "-") {
			cmdIndex = i
			break
		}
	}
	
	// Parse flags up to command
	if cmdIndex > 0 {
		fs.Parse(args[:cmdIndex])
		args = args[cmdIndex:]
	}

	if len(args) == 0 {
		return g.showHelp()
	}

	command := args[0]
	cmdArgs := args[1:]

	switch command {
	case "help", "--help", "-h":
		return g.showHelp()
	case "status", "st":
		return g.status(cmdArgs)
	case "add":
		return g.add(cmdArgs)
	case "commit":
		return g.commit(cmdArgs)
	case "push":
		return g.push(cmdArgs)
	case "pull":
		return g.pull(cmdArgs)
	case "log":
		return g.log(cmdArgs)
	case "diff":
		return g.diff(cmdArgs)
	case "branch":
		return g.branch(cmdArgs)
	case "checkout":
		return g.checkout(cmdArgs)
	case "merge":
		return g.merge(cmdArgs)
	case "fetch":
		return g.fetch(cmdArgs)
	case "remote":
		return g.remote(cmdArgs)
	case "init":
		return g.init(cmdArgs)
	case "clone":
		return g.clone(cmdArgs)
	case "stash":
		return g.stash(cmdArgs)
	case "tag":
		return g.tag(cmdArgs)
	case "reset":
		return g.reset(cmdArgs)
	case "rebase":
		return g.rebase(cmdArgs)
	default:
		// Pass through to git directly
		return g.execGit(append([]string{command}, cmdArgs...)...)
	}
}

func (g *GitCLI) showHelp() error {
	help := `Git CLI - Native Git integration for Go

Usage: git-cli [options] <command> [<args>]

Options:
  -C <path>    Run as if git was started in <path>
  -v           Verbose output

Common commands:
  status       Show the working tree status
  add          Add file contents to the index
  commit       Record changes to the repository
  push         Update remote refs along with associated objects
  pull         Fetch from and integrate with another repository
  log          Show commit logs
  diff         Show changes between commits, commit and working tree, etc
  branch       List, create, or delete branches
  checkout     Switch branches or restore working tree files
  merge        Join two or more development histories together
  fetch        Download objects and refs from another repository
  remote       Manage set of tracked repositories
  init         Create an empty Git repository
  clone        Clone a repository into a new directory
  stash        Stash changes in a dirty working directory
  tag          Create, list, delete or verify a tag
  reset        Reset current HEAD to the specified state
  rebase       Reapply commits on top of another base tip

All other git commands are passed through directly.`

	fmt.Println(help)
	return nil
}

func (g *GitCLI) execGit(args ...string) error {
	cmd := exec.Command("git", args...)
	if g.workDir != "." {
		cmd.Dir = g.workDir
	}
	
	if g.verbose {
		fmt.Fprintf(os.Stderr, "Executing: git %s\n", strings.Join(args, " "))
	}

	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	return cmd.Run()
}

func (g *GitCLI) execGitOutput(args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	if g.workDir != "." {
		cmd.Dir = g.workDir
	}

	if g.verbose {
		fmt.Fprintf(os.Stderr, "Executing: git %s\n", strings.Join(args, " "))
	}

	output, err := cmd.CombinedOutput()
	return string(output), err
}

func (g *GitCLI) status(args []string) error {
	// Enhanced status with formatting
	output, err := g.execGitOutput(append([]string{"status", "--porcelain=v1", "--branch"}, args...)...)
	if err != nil {
		return g.execGit(append([]string{"status"}, args...)...)
	}

	return g.formatStatus(output)
}

func (g *GitCLI) formatStatus(output string) error {
	scanner := bufio.NewScanner(strings.NewReader(output))
	
	var staged, unstaged, untracked []string
	var branch string

	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "##") {
			branch = strings.TrimPrefix(line, "## ")
			continue
		}

		if len(line) < 3 {
			continue
		}

		status := line[:2]
		file := line[3:]

		switch {
		case status[0] != ' ' && status[0] != '?':
			staged = append(staged, fmt.Sprintf("  %c  %s", status[0], file))
		case status[1] != ' ':
			unstaged = append(unstaged, fmt.Sprintf("  %c  %s", status[1], file))
		case status == "??":
			untracked = append(untracked, fmt.Sprintf("     %s", file))
		}
	}

	// Print formatted output
	if branch != "" {
		fmt.Printf("On branch %s\n\n", branch)
	}

	if len(staged) > 0 {
		fmt.Println("\033[32mChanges to be committed:\033[0m")
		fmt.Println("  (use \"git reset HEAD <file>...\" to unstage)")
		fmt.Println()
		for _, file := range staged {
			fmt.Println("\033[32m" + file + "\033[0m")
		}
		fmt.Println()
	}

	if len(unstaged) > 0 {
		fmt.Println("\033[31mChanges not staged for commit:\033[0m")
		fmt.Println("  (use \"git add <file>...\" to update what will be committed)")
		fmt.Println("  (use \"git checkout -- <file>...\" to discard changes)")
		fmt.Println()
		for _, file := range unstaged {
			fmt.Println("\033[31m" + file + "\033[0m")
		}
		fmt.Println()
	}

	if len(untracked) > 0 {
		fmt.Println("\033[31mUntracked files:\033[0m")
		fmt.Println("  (use \"git add <file>...\" to include in what will be committed)")
		fmt.Println()
		for _, file := range untracked {
			fmt.Println("\033[31m" + file + "\033[0m")
		}
		fmt.Println()
	}

	if len(staged) == 0 && len(unstaged) == 0 && len(untracked) == 0 {
		fmt.Println("nothing to commit, working tree clean")
	}

	return nil
}

func (g *GitCLI) add(args []string) error {
	if len(args) == 0 {
		fmt.Println("Usage: git-cli add <pathspec>...")
		return nil
	}
	
	// Show what will be added
	if g.verbose {
		for _, path := range args {
			fmt.Printf("Adding: %s\n", path)
		}
	}
	
	return g.execGit(append([]string{"add"}, args...)...)
}

func (g *GitCLI) commit(args []string) error {
	// Interactive commit if no message provided
	hasMessage := false
	for i, arg := range args {
		if arg == "-m" && i+1 < len(args) {
			hasMessage = true
			break
		}
	}

	if !hasMessage && len(args) == 0 {
		// Show status before commit
		fmt.Println("Changes to be committed:")
		g.execGit("status", "--short")
		fmt.Println()
	}

	return g.execGit(append([]string{"commit"}, args...)...)
}

func (g *GitCLI) push(args []string) error {
	// Show what will be pushed if verbose
	if g.verbose {
		fmt.Println("Pushing to remote...")
		g.execGit("remote", "-v")
		fmt.Println()
	}
	
	return g.execGit(append([]string{"push"}, args...)...)
}

func (g *GitCLI) pull(args []string) error {
	// Show current branch and remote if verbose
	if g.verbose {
		branch, _ := g.execGitOutput("branch", "--show-current")
		fmt.Printf("Pulling branch: %s\n", strings.TrimSpace(branch))
	}
	
	return g.execGit(append([]string{"pull"}, args...)...)
}

func (g *GitCLI) log(args []string) error {
	// Enhanced log formatting if no format specified
	hasFormat := false
	for _, arg := range args {
		if strings.HasPrefix(arg, "--pretty") || strings.HasPrefix(arg, "--format") {
			hasFormat = true
			break
		}
	}

	if !hasFormat {
		args = append([]string{"--pretty=format:%C(auto)%h %C(blue)%ad %C(green)%an%C(auto)%d %s", "--date=short"}, args...)
	}

	return g.execGit(append([]string{"log"}, args...)...)
}

func (g *GitCLI) diff(args []string) error {
	// Enable color by default
	colorArgs := []string{"--color=auto"}
	return g.execGit(append(append([]string{"diff"}, colorArgs...), args...)...)
}

func (g *GitCLI) branch(args []string) error {
	// Enhanced branch display if no args
	if len(args) == 0 {
		return g.execGit("branch", "-vv")
	}
	return g.execGit(append([]string{"branch"}, args...)...)
}

func (g *GitCLI) checkout(args []string) error {
	if len(args) == 0 {
		fmt.Println("Usage: git-cli checkout <branch> or <paths>...")
		return nil
	}
	
	// Show branch info after checkout
	err := g.execGit(append([]string{"checkout"}, args...)...)
	if err == nil && g.verbose {
		g.execGit("branch", "--show-current")
	}
	return err
}

func (g *GitCLI) merge(args []string) error {
	if len(args) == 0 {
		fmt.Println("Usage: git-cli merge <branch>")
		return nil
	}
	
	return g.execGit(append([]string{"merge"}, args...)...)
}

func (g *GitCLI) fetch(args []string) error {
	// Show fetch progress
	fetchArgs := append([]string{"fetch", "--progress"}, args...)
	return g.execGit(fetchArgs...)
}

func (g *GitCLI) remote(args []string) error {
	// Show verbose by default if no args
	if len(args) == 0 {
		return g.execGit("remote", "-v")
	}
	return g.execGit(append([]string{"remote"}, args...)...)
}

func (g *GitCLI) init(args []string) error {
	err := g.execGit(append([]string{"init"}, args...)...)
	if err == nil {
		fmt.Println("Initialized empty Git repository")
	}
	return err
}

func (g *GitCLI) clone(args []string) error {
	if len(args) == 0 {
		fmt.Println("Usage: git-cli clone <repository> [<directory>]")
		return nil
	}
	
	return g.execGit(append([]string{"clone", "--progress"}, args...)...)
}

func (g *GitCLI) stash(args []string) error {
	// Enhanced stash list if no args
	if len(args) == 0 {
		return g.execGit("stash", "list")
	}
	return g.execGit(append([]string{"stash"}, args...)...)
}

func (g *GitCLI) tag(args []string) error {
	// List tags with info if no args
	if len(args) == 0 {
		return g.execGit("tag", "-n")
	}
	return g.execGit(append([]string{"tag"}, args...)...)
}

func (g *GitCLI) reset(args []string) error {
	if len(args) == 0 {
		fmt.Println("Usage: git-cli reset [<mode>] [<commit>]")
		fmt.Println("Modes: --soft, --mixed (default), --hard")
		return nil
	}
	
	return g.execGit(append([]string{"reset"}, args...)...)
}

func (g *GitCLI) rebase(args []string) error {
	return g.execGit(append([]string{"rebase"}, args...)...)
}