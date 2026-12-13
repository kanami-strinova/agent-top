package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	"golang.org/x/term"
)

type Config struct {
	dir                                string
	watch                              []string
	logs                               map[string]string
	threshold                          int
	control, restore, demo, json, once bool
	interval                           time.Duration
}

func config() Config {
	c := Config{logs: map[string]string{}}
	flag.StringVar(&c.dir, "repo", ".", "Git working tree or subdirectory")
	flag.Func("watch", "protected repository-relative path (repeatable)", func(s string) error {
		s = filepath.ToSlash(filepath.Clean(s))
		if !filepath.IsLocal(s) || s == "." {
			return errors.New("provide a relative path inside the repository")
		}
		c.watch = append(c.watch, s)
		return nil
	})
	flag.Func("log", "tail LABEL=FILE for errors (repeatable)", func(s string) error {
		name, file, ok := strings.Cut(s, "=")
		if !ok || name == "" || file == "" {
			return errors.New("use LABEL=FILE")
		}
		c.logs[name] = file
		return nil
	})
	flag.IntVar(&c.threshold, "threshold", 4, "consecutive error lines for an alert")
	flag.DurationVar(&c.interval, "interval", 2*time.Second, "refresh interval (min 500ms)")
	flag.BoolVar(&c.control, "control", false, "enable pause/resume for local agents")
	flag.BoolVar(&c.restore, "restore", false, "enable stashing one selected edit with confirmation")
	flag.BoolVar(&c.demo, "demo", false, "show fictional data with controls disabled")
	flag.BoolVar(&c.once, "once", false, "print one snapshot")
	flag.BoolVar(&c.json, "json", false, "print one JSON snapshot")
	flag.Parse()
	if flag.NArg() != 0 || c.threshold < 1 || c.interval < 500*time.Millisecond {
		flag.Usage()
		os.Exit(2)
	}
	if len(c.watch) == 0 {
		c.watch = []string{".github", "infra", "migrations"}
	}
	return c
}

type Snapshot struct {
	Root     string
	Agents   []Agent
	Logs     []Log
	Changes  []Change
	Problems []string
}

func (c Config) sample(paused map[int32]Agent) Snapshot {
	if c.demo {
		return Snapshot{Root: "~/demo/atlas", Agents: []Agent{
			{PID: 1425, Name: "codex", InRepo: true, RSSMiB: 183},
			{PID: 2871, Name: "claude", InRepo: true, RSSMiB: 332},
			{PID: 4550, Name: "gemini", RSSMiB: 240}},
			Logs:     []Log{{Label: "build", Streak: 5, Alert: true}, {Label: "lint"}},
			Changes:  []Change{{" M", "infra/prod.tf", true}, {" M", "src/index.ts", false}, {"??", "tests/index.test.ts", false}},
			Problems: []string{}}
	}
	s := Snapshot{Root: c.dir, Logs: []Log{}, Problems: []string{}}
	var err error
	s.Changes, err = changes(c.dir, c.watch)
	if err != nil {
		s.Problems = append(s.Problems, err.Error())
	}
	s.Agents, err = discover(c.dir, paused)
	if err != nil {
		s.Problems = append(s.Problems, err.Error())
	}
	for name, file := range c.logs {
		s.Logs = append(s.Logs, tail(name, file, c.threshold))
	}
	sort.Slice(s.Logs, func(i, j int) bool { return s.Logs[i].Label < s.Logs[j].Label })
	return s
}

func safe(s string) string {
	return strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return '?'
		}
		return r
	}, s)
}

type view struct {
	agents          bool
	pos             int
	notice, pending string
}

func (v *view) clamp(s Snapshot) {
	n := len(s.Changes)
	if v.agents {
		n = len(s.Agents)
	}
	v.pos = max(0, min(n-1, v.pos))
}

func (v view) draw(s Snapshot, c Config, w, h int, color bool) string {
	rows := []string{}
	add := func(style, msg string) {
		msg = safe(msg)
		if w > 0 {
			used := 0
			for i, r := range msg {
				used++
				if r > 127 {
					used++
				}
				if used > w-2 {
					msg = msg[:i] + "…"
					break
				}
			}
		}
		if color && style != "" {
			msg = "\033[" + style + "m" + msg + "\033[0m"
		}
		rows = append(rows, msg)
	}
	title := "AGENT-TOP"
	if c.demo {
		title += "  DEMO"
	}
	add("1;36", title+"   "+s.Root)
	for _, problem := range s.Problems {
		add("1;31", problem)
	}
	for _, l := range s.Logs {
		style, tag := "32", "ok"
		if l.Alert {
			style, tag = "1;31", "ALERT"
		}
		if l.Problem != "" {
			style, tag = "33", l.Problem
		}
		add(style, fmt.Sprintf("  log %-16s %d consecutive errors   %s", l.Label, l.Streak, tag))
	}
	budget := len(s.Agents) + len(s.Changes) + 2
	if h > 0 {
		budget = max(2, h-len(rows)-6)
	}
	countA := min(max(1, len(s.Agents)), budget/2)
	countF := min(max(1, len(s.Changes)), budget-countA)
	countA = min(max(1, len(s.Agents)), budget-countF)
	start := func(active bool, size int) int {
		if active {
			return max(0, v.pos-size+1)
		}
		return 0
	}
	mark := func(active bool, i int) string {
		if active && v.pos == i {
			return ">"
		}
		return " "
	}
	add("1;36", fmt.Sprintf("AGENTS  %d     PID       RSS      SCOPE       STATUS", len(s.Agents)))
	if len(s.Agents) == 0 {
		add("2", "  No recognized CLI processes")
	}
	a0 := start(v.agents, countA)
	for i := a0; i < min(len(s.Agents), a0+countA); i++ {
		a := s.Agents[i]
		scope, state, style := "other/?", "seen", ""
		if a.InRepo {
			scope = "here"
		}
		if a.Paused {
			state, style = "paused", "33"
		}
		add(style, fmt.Sprintf("%s %-9s %7d %7d MiB  %-11s %s", mark(v.agents, i), a.Name, a.PID, a.RSSMiB, scope, state))
	}
	hits := 0
	for _, f := range s.Changes {
		if f.Protected {
			hits++
		}
	}
	style := "1;36"
	if hits > 0 {
		style = "1;31"
	}
	add(style, fmt.Sprintf("WORKTREE  %d changed   %d protected", len(s.Changes), hits))
	if len(s.Changes) == 0 && len(s.Problems) == 0 {
		add("32", "  Clean")
	}
	f0 := start(!v.agents, countF)
	for i := f0; i < min(len(s.Changes), f0+countF); i++ {
		f := s.Changes[i]
		tag, style := " ", ""
		if f.Protected {
			tag, style = "!", "1;31"
		}
		add(style, fmt.Sprintf("%s %s %s  %s", mark(!v.agents, i), tag, f.Status, f.Path))
	}
	if h > 0 {
		if len(rows) > max(1, h-3) {
			rows = rows[:max(1, h-3)]
		}
		add("33", v.notice)
		hint := "Tab switch   j/k move   q quit"
		if c.control && !c.demo {
			hint += "   p pause/resume"
		}
		if c.restore && !c.demo {
			hint += "   x stash"
		}
		add("2", hint)
	}
	return strings.Join(rows, "\r\n")
}

func run(c Config) error {
	if !c.demo {
		root, err := git(c.dir, "rev-parse", "--show-toplevel")
		if err != nil {
			return err
		}
		c.dir = filepath.FromSlash(strings.TrimRight(root, "\r\n"))
	}
	paused := map[int32]Agent{}
	s := c.sample(paused)
	if c.json {
		return json.NewEncoder(os.Stdout).Encode(s)
	}
	in, out := int(os.Stdin.Fd()), int(os.Stdout.Fd())
	v := view{agents: true}
	if c.once || !term.IsTerminal(in) || !term.IsTerminal(out) {
		fmt.Println(v.draw(s, c, 0, 0, false))
		if len(s.Problems) > 0 {
			return errors.New("snapshot incomplete")
		}
		return nil
	}
	var b Baseline
	if !c.demo && c.restore && len(s.Problems) == 0 {
		b = baseline(c.dir, s.Changes)
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, termination)
	defer signal.Stop(sig)
	restoreOutput, err := enableOutput()
	if err != nil {
		return err
	}
	defer restoreOutput()
	old, err := term.MakeRaw(in)
	if err != nil {
		return err
	}
	defer term.Restore(in, old)
	fmt.Print("\033[?1049h\033[?25l")
	defer fmt.Print("\033[?25h\033[?1049l")
	defer func() {
		for _, a := range paused {
			if err := toggle(c.dir, a, paused); err != nil {
				fmt.Fprintf(os.Stderr, "resume PID %d: %v\r\n", a.PID, err)
			}
		}
	}()
	keys := make(chan byte)
	go func() {
		defer close(keys)
		var buf [1]byte
		for {
			_, err := os.Stdin.Read(buf[:])
			if err != nil {
				return
			}
			keys <- buf[0]
		}
	}()
	tick := time.NewTicker(c.interval)
	defer tick.Stop()
	for {
		v.clamp(s)
		width, height, _ := term.GetSize(out)
		fmt.Print("\033[H\033[2J", v.draw(s, c, width, height, os.Getenv("NO_COLOR") == ""))
		select {
		case <-sig:
			return nil
		case <-tick.C:
			s = c.sample(paused)
		case k, ok := <-keys:
			if !ok || k == 'q' || k == 3 {
				return nil
			}
			pending := v.pending
			v.pending, v.notice = "", ""
			switch k {
			case '\t':
				v.agents = !v.agents
				v.pos = 0
			case 'j':
				v.pos++
			case 'k':
				v.pos--
			case 'p':
				if !c.control || c.demo {
					v.notice = "Requires --control in live mode"
					break
				}
				if v.agents && v.pos < len(s.Agents) {
					if err := toggle(c.dir, s.Agents[v.pos], paused); err != nil {
						v.notice = err.Error()
					}
					s = c.sample(paused)
				}
			case 'x':
				if !c.restore || c.demo {
					v.notice = "Requires --restore in live mode"
					break
				}
				if !v.agents && v.pos < len(s.Changes) {
					path := s.Changes[v.pos].Path
					if path != pending {
						v.pending = path
						v.notice = "Press x again to stash only: " + path
						break
					}
					msg, err := b.stash(c.dir, path)
					if err != nil {
						v.notice = err.Error()
					} else {
						v.notice = msg
					}
					s = c.sample(paused)
				}
			}
		}
	}
}

func main() {
	if err := run(config()); err != nil {
		fmt.Fprintln(os.Stderr, safe(err.Error()))
		os.Exit(1)
	}
}
