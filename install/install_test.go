package install

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunDeclined(t *testing.T) {
	for _, answer := range []string{"n\n", "\n", ""} {
		var out strings.Builder
		Run("mytool", false, false, &out, strings.NewReader(answer))
		if got := out.String(); got != "install completion for mytool? [y/N] canceled\n" {
			t.Errorf("answer %q: %q", answer, got)
		}
	}
}

func TestShellCmds(t *testing.T) {
	binPath = "/usr/local/bin/mytool"

	bash, err := BashCmd("mytool")
	if err != nil {
		t.Fatal(err)
	}
	if bash != "complete -C /usr/local/bin/mytool -o default mytool" {
		t.Errorf("bash: %q", bash)
	}

	zsh, err := ZshCmd("mytool")
	if err != nil {
		t.Fatal(err)
	}
	// bashcompinit must come first, or `complete` is not a command yet.
	if !strings.HasPrefix(zsh, "autoload -U +X bashcompinit && bashcompinit\n") {
		t.Errorf("zsh: %q", zsh)
	}
	if !strings.Contains(zsh, "complete -C /usr/local/bin/mytool -o default mytool") {
		t.Errorf("zsh: %q", zsh)
	}

	fish, err := FishCmd("mytool")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"function __complete_mytool",
		"set -lx COMP_LINE (commandline -cp)",
		"/usr/local/bin/mytool",
		`complete -f -c mytool -a "(__complete_mytool)"`,
	} {
		if !strings.Contains(fish, want) {
			t.Errorf("fish missing %q in:\n%s", want, fish)
		}
	}
}

// Without a resolvable binary path there is nothing useful to write, so every
// generator must refuse rather than emit a line pointing at nothing.
func TestShellCmdsNeedBinPath(t *testing.T) {
	saved := binPath
	t.Cleanup(func() { binPath = saved })
	binPath = ""

	for name, fn := range map[string]func(string) (string, error){
		"bash": BashCmd, "zsh": ZshCmd, "fish": FishCmd,
	} {
		if _, err := fn("mytool"); err == nil {
			t.Errorf("%s should refuse without a binary path", name)
		}
	}
}

func TestRcShellRoundTrip(t *testing.T) {
	binPath = "/usr/local/bin/mytool"
	dir := t.TempDir()
	rc := filepath.Join(dir, ".bashrc")
	if err := os.WriteFile(rc, []byte("export PATH=$PATH:/x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := &rcShell{path: rc, body: BashCmd}

	if s.installed("mytool") {
		t.Fatal("reported installed before installing")
	}
	if err := s.install("mytool"); err != nil {
		t.Fatal(err)
	}
	if !s.installed("mytool") {
		t.Fatal("not reported installed after installing")
	}
	// Installing twice must not duplicate the line.
	if err := s.install("mytool"); err == nil {
		t.Error("second install should report it is already there")
	}

	body, err := os.ReadFile(rc)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(body), "complete -C") != 1 {
		t.Errorf("expected one completion line, got:\n%s", body)
	}
	// The user's own content survives.
	if !strings.Contains(string(body), "export PATH=$PATH:/x") {
		t.Error("clobbered existing rc content")
	}

	if err := s.uninstall("mytool"); err != nil {
		t.Fatal(err)
	}
	if s.installed("mytool") {
		t.Fatal("still installed after uninstall")
	}
	body, err = os.ReadFile(rc)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "export PATH=$PATH:/x\n" {
		t.Errorf("uninstall left %q", body)
	}
}

// zsh's bashcompinit line is shared by every tool installed this way and by the
// user's own `complete` lines, so uninstalling one tool must leave it.
func TestRcShellUninstallKeepsSharedLine(t *testing.T) {
	binPath = "/usr/local/bin/mytool"
	const users = "autoload -U +X bashcompinit && bashcompinit\ncomplete -C /usr/bin/az -o default az\n"
	for name, start := range map[string]string{
		"empty":          "",
		"user's content": "export PATH=$PATH:/x\n",
		"user's line":    users,
	} {
		rc := filepath.Join(t.TempDir(), ".zshrc")
		if err := os.WriteFile(rc, []byte(start), 0o644); err != nil {
			t.Fatal(err)
		}
		s := &rcShell{path: rc, body: ZshCmd}
		if err := s.install("mytool"); err != nil {
			t.Fatal(err)
		}
		before, err := os.ReadFile(rc)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.install("other"); err != nil {
			t.Fatal(err)
		}
		if err := s.uninstall("other"); err != nil {
			t.Fatal(err)
		}
		after, err := os.ReadFile(rc)
		if err != nil {
			t.Fatal(err)
		}
		if string(after) != string(before) {
			t.Errorf("%s: uninstalling other changed what mytool's install left:\n%q\nto\n%q", name, before, after)
		}
		if err := s.uninstall("mytool"); err != nil {
			t.Fatal(err)
		}
		after, err = os.ReadFile(rc)
		if err != nil {
			t.Fatal(err)
		}
		if string(after) != start {
			t.Errorf("%s: install and uninstall left %q, not %q", name, after, start)
		}
	}
}

// Appending to a file with no trailing newline must not splice our line onto
// the end of theirs.
func TestRcShellNoTrailingNewline(t *testing.T) {
	binPath = "/usr/local/bin/mytool"
	dir := t.TempDir()
	rc := filepath.Join(dir, ".bashrc")
	if err := os.WriteFile(rc, []byte("alias ll='ls -l'"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := &rcShell{path: rc, body: BashCmd}
	if err := s.install("mytool"); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(rc)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "ls -l'complete") {
		t.Errorf("spliced onto the existing line:\n%s", body)
	}
	if !s.installed("mytool") {
		t.Error("not detected after appending")
	}
}

func TestFishShellRoundTrip(t *testing.T) {
	binPath = "/usr/local/bin/mytool"
	dir := t.TempDir()
	s := &fishShell{dir: dir}

	if s.installed("mytool") {
		t.Fatal("reported installed before installing")
	}
	if err := s.install("mytool"); err != nil {
		t.Fatal(err)
	}
	if !s.installed("mytool") {
		t.Fatal("not reported installed after installing")
	}
	if _, err := os.Stat(filepath.Join(dir, "completions", "mytool.fish")); err != nil {
		t.Errorf("completion file not where fish looks: %v", err)
	}
	if err := s.uninstall("mytool"); err != nil {
		t.Fatal(err)
	}
	if s.installed("mytool") {
		t.Error("still installed after uninstall")
	}
}
