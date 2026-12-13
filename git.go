package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type Change struct {
	Status    string
	Path      string
	Protected bool
}

func git(dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"--no-optional-locks", "--literal-pathspecs"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if e, ok := err.(*exec.ExitError); ok {
		return "", fmt.Errorf("git %s: %s", args[0], strings.TrimSpace(string(e.Stderr)))
	}
	return string(out), err
}

func changes(root string, watch []string) ([]Change, error) {
	// With renames split into additions and deletions, both paths get checked.
	out, err := git(root, "status", "--porcelain=v1", "--no-renames", "-z", "--untracked-files=all")
	if err != nil {
		return nil, err
	}
	files := []Change{}
	for _, line := range strings.Split(out, "\x00") {
		if len(line) < 4 {
			continue
		}
		c := Change{Status: line[:2], Path: line[3:]}
		for _, prefix := range watch {
			if c.Path == prefix || strings.HasPrefix(c.Path, prefix+"/") {
				c.Protected = true
			}
		}
		files = append(files, c)
	}
	return files, nil
}

type Baseline struct {
	head  string
	dirty map[string]bool
}

func baseline(root string, files []Change) Baseline {
	head, _ := git(root, "rev-parse", "--verify", "HEAD")
	b := Baseline{head, map[string]bool{}}
	for _, c := range files {
		b.dirty[c.Path] = true
	}
	return b
}

// Roll back just one modification. Stash keeps the work recoverable.
// No hard reset, clean, or index manipulation outside git stash.
func (b Baseline) stash(root, path string) (string, error) {
	if !filepath.IsLocal(path) || b.dirty[path] || b.head == "" {
		return "", errors.New("needs a tracked file clean at launch and a committed HEAD")
	}
	head, err := git(root, "rev-parse", "--verify", "HEAD")
	if err != nil || head != b.head {
		return "", errors.New("HEAD changed since launch")
	}
	files, err := changes(root, nil)
	if err != nil {
		return "", err
	}
	found := false
	for _, c := range files {
		if c.Status[0] != ' ' && c.Status != "??" {
			return "", errors.New("index has staged changes or conflicts")
		}
		if c.Path == path && c.Status == " M" {
			found = true
		}
	}
	info, err := os.Lstat(filepath.Join(root, path))
	if !found || err != nil || !info.Mode().IsRegular() {
		return "", errors.New("only unstaged edits to regular files can be stashed")
	}
	out, err := git(root, "stash", "push", "-m", "agent-top: "+path, "--", path)
	return strings.TrimSpace(out), err
}
