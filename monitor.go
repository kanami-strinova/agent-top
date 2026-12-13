package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/shirou/gopsutil/v4/process"
)

type Agent struct {
	PID     int32
	Name    string
	Started int64
	RSSMiB  uint64
	InRepo  bool
	Paused  bool
}

func tool(exe string, args []string) string {
	base := strings.TrimSuffix(strings.ToLower(filepath.Base(exe)), ".exe")
	if len(args) == 0 {
		return ""
	}
	for _, arg := range args[1:] {
		if arg == "app-server" || arg == "mcp-server" || strings.HasPrefix(arg, "--type=") {
			return ""
		}
	}
	switch base {
	case "codex", "claude", "gemini", "aider", "opencode":
		// Ignore common desktop app launchers and their bundled helpers.
		if strings.Contains(strings.ToLower(exe), ".app/contents/macos/") ||
			strings.EqualFold(filepath.Base(filepath.Dir(exe)), "resources") ||
			(strings.EqualFold(filepath.Ext(exe), ".exe") && filepath.Base(exe) != strings.ToLower(filepath.Base(exe))) {
			return ""
		}
		return base
	case "node", "nodejs":
		if len(args) < 2 {
			return ""
		}
		script := strings.ReplaceAll(strings.ToLower(args[1]), "\\", "/")
		for _, name := range []string{"codex", "claude", "gemini", "opencode"} {
			if strings.HasSuffix(script, "/"+name+".js") || strings.HasSuffix(script, "/"+name) {
				return name
			}
		}
		if strings.HasSuffix(script, "/@anthropic-ai/claude-code/cli.js") {
			return "claude"
		}
		if strings.HasSuffix(script, "/@google/gemini-cli/dist/index.js") {
			return "gemini"
		}
	}
	return ""
}

func inspect(p *process.Process, root string) (Agent, bool) {
	name, _ := p.Name()
	switch strings.TrimSuffix(strings.ToLower(name), ".exe") {
	case "codex", "claude", "gemini", "aider", "opencode", "node", "nodejs":
	default:
		return Agent{}, false
	}
	exe, _ := p.Exe()
	args, _ := p.CmdlineSlice()
	id := tool(exe, args)
	if id == "" {
		return Agent{}, false
	}
	a := Agent{PID: p.Pid, Name: id}
	a.Started, _ = p.CreateTime()
	if m, err := p.MemoryInfo(); err == nil {
		a.RSSMiB = m.RSS >> 20
	}
	if cwd, err := p.Cwd(); err == nil && cwd != "" {
		rel, err := filepath.Rel(root, cwd)
		a.InRepo = err == nil && filepath.IsLocal(rel)
	}
	return a, true
}

func discover(root string, paused map[int32]Agent) ([]Agent, error) {
	ps, err := process.Processes()
	if err != nil {
		return nil, err
	}
	list := []Agent{}
	for _, p := range ps {
		a, ok := inspect(p, root)
		if !ok {
			continue
		}
		if saved, ok := paused[a.PID]; ok && saved.Started == a.Started {
			a.Paused = true
		}
		list = append(list, a)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].PID < list[j].PID })
	return list, nil
}

func toggle(root string, a Agent, paused map[int32]Agent) error {
	p, err := process.NewProcess(a.PID)
	if err != nil {
		return err
	}
	b, ok := inspect(p, root)
	if !ok || a.Started <= 0 || b.Started != a.Started || b.Name != a.Name {
		return errors.New("process identity changed")
	}
	if saved, ok := paused[a.PID]; ok && saved.Started == a.Started {
		if err = p.Resume(); err == nil {
			delete(paused, a.PID)
		}
		return err
	}
	if !a.InRepo || !b.InRepo {
		return errors.New("pause requires a known working directory inside this repository")
	}
	if err = p.Suspend(); err == nil {
		paused[a.PID] = a
	}
	return err
}

type Log struct {
	Label   string
	Streak  int
	Alert   bool
	Problem string
}

var escape = regexp.MustCompile("\x1b\\[[0-9;?]*[ -/]*[@-~]")
var failure = regexp.MustCompile("(?i)\\b(error|failed|failure|fatal|panic|exception)\\b")
var zero = regexp.MustCompile("(?i)\\b(0|no) (error|failure)s?\\b")

// Only examine the end of each explicitly supplied log. Never expose its text.
func tail(label, path string, limit int) Log {
	l := Log{Label: label}
	if st, err := os.Stat(path); err != nil || !st.Mode().IsRegular() {
		l.Problem = "expected a regular file"
		return l
	}
	f, err := os.Open(path)
	if err != nil {
		l.Problem = "cannot open"
		return l
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		l.Problem = "expected a regular file"
		return l
	}
	start := max(st.Size()-65536, 0)
	buf := make([]byte, st.Size()-start)
	if _, err = f.ReadAt(buf, start); err != nil {
		l.Problem = fmt.Sprintf("read: %v", err)
		return l
	}
	lines := strings.Split(string(buf), "\n")
	if start > 0 {
		lines = lines[1:]
	}
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(escape.ReplaceAllString(lines[i], ""))
		if line == "" {
			continue
		}
		if !failure.MatchString(line) || zero.MatchString(line) {
			break
		}
		l.Streak++
	}
	l.Alert = l.Streak >= limit
	return l
}
