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

// A package manager replaces the file at each upgrade and keeps the link on PATH, as Homebrew's
// bin/mytool points into Cellar/mytool/<version>/bin, so the line has to name the link.
func TestInstallSurvivesUpgrade(t *testing.T) {
	saved := binPath
	t.Cleanup(func() { binPath = saved })
	for name, body := range map[string]func(string) (string, error){"bash": BashCmd, "zsh": ZshCmd} {
		root := t.TempDir()
		link := filepath.Join(root, "bin", "mytool")
		t.Setenv("PATH", filepath.Dir(link))
		binPath = linkVersion(t, root, link, "1.0.0")
		s := &rcShell{path: filepath.Join(root, "rc"), body: body}
		if err := os.WriteFile(s.path, []byte("alias ll='ls -l'\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := s.install("mytool"); err != nil {
			t.Fatal(err)
		}
		if got := calledBin(t, s.path); got != link {
			t.Errorf("%s: the line calls %s, want the link %s", name, got, link)
		}

		old := binPath
		binPath = linkVersion(t, root, link, "1.0.1")
		if err := os.Remove(old); err != nil {
			t.Fatal(err)
		}
		if !s.installed("mytool") {
			t.Errorf("%s: not installed after an upgrade", name)
		}
		if err := s.uninstall("mytool"); err != nil {
			t.Errorf("%s: %s", name, err)
		}
		if after, _ := os.ReadFile(s.path); string(after) != "alias ll='ls -l'\n" {
			t.Errorf("%s: uninstall left %q", name, after)
		}
	}
	fish, err := FishCmd("mytool")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(fish, "Cellar") {
		t.Errorf("fish calls the versioned file:\n%s", fish)
	}
}

// Before 1.0.4 the line named the file behind the link. One whose file is gone completes nothing, so
// it does not count as installed; one whose file still runs counts, and installing again adds the
// link's line, which outlives it. Uninstall takes out all of them.
func TestRcShellLineNamingTheFile(t *testing.T) {
	saved := binPath
	t.Cleanup(func() { binPath = saved })
	root := t.TempDir()
	link := filepath.Join(root, "bin", "mytool")
	t.Setenv("PATH", filepath.Dir(link))
	binPath = linkVersion(t, root, link, "1.0.0")
	s := &rcShell{path: filepath.Join(root, "rc"), body: BashCmd}
	const others = "complete -C /usr/bin/mytool2 -o default mytool2\n"
	if err := os.WriteFile(s.path, []byte(others+"\ncomplete -C "+binPath+" -o default mytool\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !s.installed("mytool") {
		t.Error("a line calling this binary by its file does not count as installed")
	}
	if err := s.install("mytool"); err != nil {
		t.Errorf("installing over a line that names the file: %s", err)
	}
	if err := s.install("mytool"); err == nil {
		t.Error("the link's line was added twice")
	}

	old := binPath
	binPath = linkVersion(t, root, link, "1.0.1")
	if err := os.Remove(old); err != nil {
		t.Fatal(err)
	}
	if err := s.uninstall("mytool"); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(s.path); string(after) != others {
		t.Errorf("uninstall left %q, want %q", after, others)
	}

	if err := os.WriteFile(s.path, []byte("complete -C "+old+" -o default mytool\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if s.installed("mytool") {
		t.Error("a line calling a file that is gone counts as installed")
	}
}

// Uninstall leaves a line install did not write: another program of the same name that is there, and
// what a person wrote with a relative path or more options.
func TestRcShellUninstallKeepsOthersLines(t *testing.T) {
	saved := binPath
	t.Cleanup(func() { binPath = saved })
	root := t.TempDir()
	t.Setenv("PATH", "")
	binPath = filepath.Join(root, "mine")
	packaged := filepath.Join(root, "packaged")
	for _, bin := range []string{binPath, packaged} {
		if err := os.WriteFile(bin, nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	others := "complete -C " + packaged + " -o default mytool\n" +
		"complete -C /gone/wrapper -o nospace -o default mytool\n" +
		"complete -C wrapper -o default mytool\n"
	s := &rcShell{path: filepath.Join(root, "rc"), body: BashCmd}
	if err := os.WriteFile(s.path, []byte(others), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := s.uninstall("mytool"); err == nil {
		t.Error("uninstall found something to remove")
	}
	if err := s.install("mytool"); err != nil {
		t.Fatal(err)
	}
	if err := s.uninstall("mytool"); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(s.path); string(after) != others {
		t.Errorf("uninstall left %q, want %q", after, others)
	}
}

// Another program of the same name earlier on PATH is not this binary, so the line names the file.
func TestBashCmdOtherBinaryOnPath(t *testing.T) {
	saved := binPath
	t.Cleanup(func() { binPath = saved })
	root := t.TempDir()
	link := filepath.Join(root, "bin", "mytool")
	linkVersion(t, root, link, "1.0.0")
	t.Setenv("PATH", filepath.Dir(link))
	binPath = filepath.Join(root, "mine")
	if err := os.WriteFile(binPath, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	if line, err := BashCmd("mytool"); err != nil || line != "complete -C "+binPath+" -o default mytool" {
		t.Errorf("got %q, %v", line, err)
	}
}

// linkVersion installs one version the way Homebrew does and returns its file.
func linkVersion(t *testing.T, root, link, version string) string {
	t.Helper()
	bin := filepath.Join(root, "Cellar", "mytool", version, "bin", "mytool")
	for _, dir := range []string{filepath.Dir(bin), filepath.Dir(link)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(bin, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(link)
	if err := os.Symlink(bin, link); err != nil {
		t.Fatal(err)
	}
	return bin
}

// calledBin is the binary mytool's line in the startup file at path calls.
func calledBin(t *testing.T, path string) string {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(body), "\n") {
		if bin, ok := lineBin(line, "mytool"); ok {
			return bin
		}
	}
	return ""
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

// Uninstall rewrites the startup file, which can be a link into a dotfiles repository and can hold
// tokens: the link stays one, and the file behind it keeps its mode.
func TestRcShellUninstallKeepsLinkAndMode(t *testing.T) {
	binPath = "/usr/local/bin/mytool"
	for _, mode := range []os.FileMode{0o600, 0o644, 0o664} {
		root := t.TempDir()
		target := filepath.Join(root, "dotfiles", "bashrc")
		if err := os.Mkdir(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte("export TOKEN=x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(target, mode); err != nil {
			t.Fatal(err)
		}
		s := &rcShell{path: filepath.Join(root, ".bashrc"), body: BashCmd}
		if err := os.Symlink(filepath.Join("dotfiles", "bashrc"), s.path); err != nil {
			t.Fatal(err)
		}
		if err := s.install("mytool"); err != nil {
			t.Fatal(err)
		}
		if err := s.uninstall("mytool"); err != nil {
			t.Fatal(err)
		}

		if st, err := os.Lstat(s.path); err != nil || st.Mode()&os.ModeSymlink == 0 {
			t.Errorf("%o: the startup file is no longer a link: %v, %v", mode, st.Mode(), err)
		}
		if st, err := os.Stat(target); err != nil || st.Mode().Perm() != mode {
			t.Errorf("%o: the file's mode became %o, %v", mode, st.Mode().Perm(), err)
		}
		if body, _ := os.ReadFile(target); string(body) != "export TOKEN=x\n" {
			t.Errorf("%o: uninstall left %q in the file behind the link", mode, body)
		}
		if left, _ := os.ReadDir(filepath.Dir(target)); len(left) != 1 {
			t.Errorf("%o: uninstall left a temporary file: %v", mode, left)
		}
	}
}

// The shell uses the last line for a command, so one calling a file that is gone below the right line
// means no completion, whatever is above it.
func TestRcShellLastLineCounts(t *testing.T) {
	binPath = "/usr/local/bin/mytool"
	for name, body := range map[string]func(string) (string, error){"bash": BashCmd, "zsh": ZshCmd} {
		s := &rcShell{path: filepath.Join(t.TempDir(), "rc"), body: body}
		if err := s.install("mytool"); err != nil {
			t.Fatal(err)
		}
		f, err := os.OpenFile(s.path, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteString("complete -C /gone/mytool -o default mytool\n"); err != nil {
			t.Fatal(err)
		}
		f.Close()

		if s.installed("mytool") {
			t.Errorf("%s: installed, though the last line calls a file that is gone", name)
		}
		if err := s.install("mytool"); err != nil {
			t.Errorf("%s: %s", name, err)
		}
		if !s.installed("mytool") {
			t.Errorf("%s: not installed after installing again", name)
		}
		if err := s.install("mytool"); err == nil {
			t.Errorf("%s: the line was added twice", name)
		}
		if err := s.uninstall("mytool"); err != nil {
			t.Fatal(err)
		}
		if after, _ := os.ReadFile(s.path); strings.TrimSpace(string(after)) != "" {
			t.Errorf("%s: uninstall left %q", name, after)
		}
	}
}

// An earlier install's fish file can call the file behind a link, which the next upgrade deletes.
// Installing again has to repair it, since fish reads nothing else.
func TestFishShellRepairsStaleFile(t *testing.T) {
	saved := binPath
	t.Cleanup(func() { binPath = saved })
	root := t.TempDir()
	link := filepath.Join(root, "bin", "mytool")
	t.Setenv("PATH", "")
	binPath = linkVersion(t, root, link, "1.0.0")
	s := &fishShell{dir: filepath.Join(root, "fish")}
	if err := s.install("mytool"); err != nil {
		t.Fatal(err)
	}
	if !s.installed("mytool") {
		t.Error("a file calling this binary by its own path does not count as installed")
	}

	t.Setenv("PATH", filepath.Dir(link))
	old := binPath
	binPath = linkVersion(t, root, link, "1.0.1")
	if err := os.Remove(old); err != nil {
		t.Fatal(err)
	}
	if s.installed("mytool") {
		t.Error("a file calling a binary that is gone counts as installed")
	}
	if err := s.install("mytool"); err != nil {
		t.Errorf("installing over a stale file: %s", err)
	}
	want, err := FishCmd("mytool")
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(s.file("mytool")); string(got) != want+"\n" {
		t.Errorf("the file is\n%s\nwant\n%s", got, want)
	}
	if err := s.install("mytool"); err == nil || !strings.Contains(err.Error(), "already installed") {
		t.Errorf("a third install said %v", err)
	}

	// One whose binary is gone is still install's own, so uninstall takes it.
	if err := os.WriteFile(s.file("mytool"), []byte(strings.ReplaceAll(want, link, old)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := s.uninstall("mytool"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.file("mytool")); err == nil {
		t.Error("uninstall left the file")
	}
}

// A completion file someone wrote, or one calling another program that is there, is theirs: install
// says so rather than replace it, and uninstall leaves it.
func TestFishShellKeepsOthersFile(t *testing.T) {
	saved := binPath
	t.Cleanup(func() { binPath = saved })
	root := t.TempDir()
	t.Setenv("PATH", "")
	packaged := filepath.Join(root, "packaged")
	binPath = packaged
	if err := os.WriteFile(packaged, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	other, err := FishCmd("mytool")
	if err != nil {
		t.Fatal(err)
	}
	binPath = filepath.Join(root, "mine")
	if err := os.WriteFile(binPath, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"by hand":         "complete -c mytool -s h -d Help\n",
		"options added":   strings.Replace(other, packaged, "/usr/local/bin/mytool --fast", 1) + "\n",
		"edited":          other + "\ncomplete -c mytool -s h -d Help\n",
		"another program": other + "\n",
	} {
		s := &fishShell{dir: filepath.Join(root, name)}
		if err := os.MkdirAll(filepath.Dir(s.file("mytool")), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(s.file("mytool"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := s.install("mytool"); err == nil {
			t.Errorf("%s: install replaced it", name)
		}
		if err := s.uninstall("mytool"); err == nil {
			t.Errorf("%s: uninstall removed it", name)
		}
		if after, _ := os.ReadFile(s.file("mytool")); string(after) != body {
			t.Errorf("%s: the file became %q", name, after)
		}
	}
}

// An install stopped before it wrote anything leaves an empty file, which is no one's.
func TestFishShellBlankFile(t *testing.T) {
	binPath = "/usr/local/bin/mytool"
	s := &fishShell{dir: t.TempDir()}
	if err := s.install("mytool"); err != nil {
		t.Fatal(err)
	}
	want, _ := os.ReadFile(s.file("mytool"))
	if err := os.Truncate(s.file("mytool"), 0); err != nil {
		t.Fatal(err)
	}
	if s.installed("mytool") {
		t.Error("an empty file counts as installed")
	}
	if err := s.install("mytool"); err != nil {
		t.Error(err)
	}
	if got, _ := os.ReadFile(s.file("mytool")); string(got) != string(want) {
		t.Errorf("install left %q", got)
	}
}

// Two copies of a tool that install in turn each find their own line and add no other, and a line the
// user wrote below it with more options is theirs to win.
func TestRcShellLeavesOthersBelow(t *testing.T) {
	saved := binPath
	t.Cleanup(func() { binPath = saved })
	root := t.TempDir()
	t.Setenv("PATH", "")
	for name, body := range map[string]func(string) (string, error){"bash": BashCmd, "zsh": ZshCmd} {
		s := &rcShell{path: filepath.Join(root, name), body: body}
		for round := 0; round < 3; round++ {
			for _, bin := range []string{"packaged", "dev"} {
				binPath = filepath.Join(root, bin)
				if err := os.WriteFile(binPath, nil, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := s.install("mytool"); (err == nil) != (round == 0) {
					t.Errorf("%s, round %d, %s: %v", name, round, bin, err)
				}
			}
		}
		f, err := os.OpenFile(s.path, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteString("complete -C " + binPath + " -o nospace -o default mytool\n"); err != nil {
			t.Fatal(err)
		}
		f.Close()
		if !s.installed("mytool") {
			t.Errorf("%s: the user's own line below made it count as not installed", name)
		}
		if err := s.install("mytool"); err == nil {
			t.Errorf("%s: a line was added over the user's own", name)
		}
	}
}

// Uninstalling from bash while fish keeps a file someone wrote says so, or the completion still there
// looks like a failure of the shell.
func TestUninstallReportsWhatStays(t *testing.T) {
	binPath = "/usr/local/bin/mytool"
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("PATH", "")
	fish := &fishShell{dir: filepath.Join(home, ".config", "fish")}
	if err := os.MkdirAll(filepath.Dir(fish.file("mytool")), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".bashrc"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fish.file("mytool"), []byte("complete -c mytool -s h\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Install("mytool"); err != nil {
		t.Errorf("install: %s", err)
	}
	if err := Uninstall("mytool"); err == nil || !strings.Contains(err.Error(), fish.file("mytool")) {
		t.Errorf("uninstall said %v", err)
	}
	if body, _ := os.ReadFile(filepath.Join(home, ".bashrc")); len(body) != 0 {
		t.Errorf("uninstall left %q in .bashrc", body)
	}
}
