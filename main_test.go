package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestTail(t *testing.T) {
	p := filepath.Join(t.TempDir(), "test.log")
	if tail("a", p, 4).Problem == "" {
		t.Fatal("missing file")
	}
	write(t, p, strings.Repeat(" ", 66000)+"\nno errors\n\x1b[31mERROR\x1b[0m retry\n\nfailed\nfatal: demo\nexception: private\n")
	l := tail("a", p, 4)
	if !l.Alert || l.Streak != 4 {
		t.Fatal(l)
	}
	data, _ := json.Marshal(l)
	if strings.Contains(string(data), "private") {
		t.Fatal("leaked log contents")
	}
	write(t, p, "error\n0 errors\n")
	if l = tail("a", p, 4); l.Streak != 0 || l.Alert {
		t.Fatal(l)
	}
}

func TestGitStash(t *testing.T) {
	d := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		out, err := git(d, args...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	run("init", "-q")
	run("config", "user.name", "Test")
	run("config", "user.email", "test@example.org")
	run("config", "commit.gpgsign", "false")
	run("config", "core.autocrlf", "false")
	for _, n := range []string{"old", "new file", "other"} {
		write(t, filepath.Join(d, n), "initial\n")
	}
	run("add", ".")
	run("commit", "-qm", "first")
	write(t, filepath.Join(d, "old"), "already changed\n")
	files, err := changes(d, nil)
	if err != nil {
		t.Fatal(err)
	}
	b := baseline(d, files)
	if err := os.Mkdir(filepath.Join(d, "infra"), 0700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(d, "infra", "new"), "data\n")
	write(t, filepath.Join(d, "infrastructure"), "data\n")
	write(t, filepath.Join(d, "new file"), "recoverable\n")
	write(t, filepath.Join(d, "other"), "other change\n")
	files, err = changes(d, []string{"infra"})
	if err != nil || len(files) != 5 {
		t.Fatal(files, err)
	}
	for _, c := range files {
		if c.Protected != (c.Path == "infra/new") {
			t.Fatal(c)
		}
	}
	for _, path := range []string{"old", "../outside", "infra/new"} {
		if _, err := b.stash(d, path); err == nil {
			t.Fatalf("allowed %s", path)
		}
	}
	run("add", "other")
	if _, err := b.stash(d, "new file"); err == nil {
		t.Fatal("allowed with staged files")
	}
	run("restore", "--staged", "other")
	if _, err := b.stash(d, "new file"); err != nil {
		t.Fatal(err)
	}
	if out := run("stash", "show", "--name-only"); strings.TrimSpace(out) != "new file" {
		t.Fatal(out)
	}
	for n, want := range map[string]string{"old": "already changed\n", "other": "other change\n", "new file": "initial\n"} {
		data, err := os.ReadFile(filepath.Join(d, n))
		if err != nil || string(data) != want {
			t.Fatal(n, string(data), err)
		}
	}
	run("stash", "apply")
	if data, _ := os.ReadFile(filepath.Join(d, "new file")); string(data) != "recoverable\n" {
		t.Fatal(string(data))
	}
}

func TestTool(t *testing.T) {
	for _, tc := range []struct{ exe, arg, want string }{
		{"codex", "exec", "codex"}, {"codex", "app-server", ""}, {"node.exe", "C:\\npm\\@anthropic-ai\\claude-code\\cli.js", "claude"},
		{"node", "/tmp/my-codex.js", ""}, {"gemini", "--type=renderer", ""}, {"bash", "codex", ""},
	} {
		if got := tool(tc.exe, []string{tc.exe, tc.arg}); got != tc.want {
			t.Errorf("%v: %q", tc, got)
		}
	}
}

func TestTerminal(t *testing.T) {
	c := Config{demo: true}
	s := c.sample(nil)
	s.Changes[0].Path = "test\x1b[2J\rname"
	v := view{pos: 100}
	v.clamp(s)
	got := v.draw(s, c, 80, 24, false)
	if v.pos != 2 || strings.Contains(got, "\x1b") || !strings.Contains(got, "ALERT") || !strings.Contains(got, "1 protected") {
		t.Fatal(got)
	}
}

// Test controls only against a copy of this test program in a temporary directory.
func TestControl(t *testing.T) {
	if os.Getenv("AGENT_TOP_TEST_CHILD") == "1" {
		time.Sleep(30 * time.Second)
		return
	}
	d := t.TempDir()
	me, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(me)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(d, "codex")
	if strings.HasSuffix(me, ".exe") {
		path += ".exe"
	}
	if err = os.WriteFile(path, data, 0700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(path, "-test.run=^TestControl$")
	cmd.Dir = d
	cmd.Env = append(os.Environ(), "AGENT_TOP_TEST_CHILD=1")
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	paused := map[int32]Agent{}
	for i := 0; i < 10; i++ {
		ps, err := discover(d, paused)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range ps {
			if a.PID != int32(cmd.Process.Pid) {
				continue
			}
			if !a.InRepo {
				t.Skip("working directory unavailable")
			}
			bad := a
			bad.Started++
			if toggle(d, bad, paused) == nil {
				t.Fatal("accepted stale PID")
			}
			if err = toggle(d, a, paused); err != nil || len(paused) != 1 {
				t.Fatal("suspend", err)
			}
			if err = toggle(d, a, paused); err != nil || len(paused) != 0 {
				t.Fatal("resume", err)
			}
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("did not discover test process")
}
