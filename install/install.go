// Package install wires a binary's self-completion into the user's shell.
//
// For bash and zsh that is one `complete -C` line in the startup file, which
// points the shell at the binary itself. Fish has no equivalent, so it gets a
// small function in its completions directory that forwards the command line
// through COMP_LINE.
package install

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// binPath is the absolute path of the running binary, the file the shell must
// call back into (binFor picks the path to it). Resolved once; an empty value
// means we could not tell, and every installer refuses rather than writing a
// line that does nothing.
var binPath = resolveBinPath()

// Run performs an install or uninstall, prompting first unless yes is set.
func Run(name string, uninstall, yes bool, out io.Writer, in io.Reader) {
	action := "install"
	if uninstall {
		action = "uninstall"
	}
	if !yes {
		fmt.Fprintf(out, "%s completion for %s? [y/N] ", action, name)
		answer, _ := bufio.NewReader(in).ReadString('\n')
		switch strings.ToLower(strings.TrimSpace(answer)) {
		case "y", "yes":
		default:
			fmt.Fprintln(out, "canceled")
			return
		}
	}

	var err error
	if uninstall {
		err = Uninstall(name)
	} else {
		err = Install(name)
	}
	if err != nil {
		fmt.Fprintf(out, "%s failed: %s\n", action, err)
		os.Exit(1)
	}
	fmt.Fprintf(out, "%sed; start a new shell to pick it up\n", action)
}

// Install adds completion for cmd to every shell found on this machine.
func Install(cmd string) error {
	return each(cmd, func(s shell) error { return s.install(cmd) })
}

// Uninstall removes what Install added, leaving other tools' lines in place.
func Uninstall(cmd string) error {
	return each(cmd, func(s shell) error { return s.uninstall(cmd) })
}

// IsInstalled reports whether any shell already has it.
func IsInstalled(cmd string) bool {
	for _, s := range shells() {
		if s.installed(cmd) {
			return true
		}
	}
	return false
}

// BashCmd is the line bash needs in ~/.bashrc. Like ZshCmd's and FishCmd's, it calls the binary by
// the path PATH finds cmd at when that is this binary, so it survives an upgrade that moves the file
// behind a link.
func BashCmd(cmd string) (string, error) {
	bin, err := binFor(cmd)
	if err != nil {
		return "", err
	}
	// -o default keeps bash's own filename completion as a fallback, so a path
	// argument still completes where we predict nothing.
	return linePrefix + bin + lineSuffix + cmd, nil
}

// ZshCmd is the lines zsh needs in ~/.zshrc.
func ZshCmd(cmd string) (string, error) {
	line, err := BashCmd(cmd)
	if err != nil {
		return "", err
	}
	// zsh has no native `complete -C`; bashcompinit provides it.
	return "autoload -U +X bashcompinit && bashcompinit\n" + line, nil
}

// FishCmd is the completion file fish needs.
func FishCmd(cmd string) (string, error) {
	bin, err := binFor(cmd)
	if err != nil {
		return "", err
	}
	before, after := fishBody(cmd)
	return before + bin + after, nil
}

// fishBody is fish's completion file for cmd, before and after the path of the binary it calls.
func fishBody(cmd string) (before, after string) {
	// `commandline -cp` is the line up to the cursor. When the cursor sits on
	// whitespace there is no current token, and the trailing space has to be
	// restored or the binary cannot tell "finished word" from "word being
	// typed".
	before = fmt.Sprintf(`function __complete_%s
    set -lx COMP_LINE (commandline -cp)
    test -z (commandline -ct)
    and set COMP_LINE "$COMP_LINE "
    `, cmd)
	after = fmt.Sprintf(`
end
complete -f -c %[1]s -a "(__complete_%[1]s)"`, cmd)
	return before, after
}

// binFor is the path a shell is told to call for cmd: the one PATH finds cmd at when that is this
// binary, and the binary's own otherwise. A package manager replaces the file at each upgrade and
// keeps the link (Homebrew's bin/tool, into Cellar/tool/<version>/bin), so a line naming the file
// calls a path that is gone after the next one.
func binFor(cmd string) (string, error) {
	if binPath == "" {
		return "", errors.New("complete: cannot determine this binary's path")
	}
	if link, err := exec.LookPath(cmd); err == nil && filepath.IsAbs(link) && sameFile(link, binPath) {
		return link, nil
	}
	return binPath, nil
}

func sameFile(a, b string) bool {
	sa, err := os.Stat(a)
	if err != nil {
		return false
	}
	sb, err := os.Stat(b)
	return err == nil && os.SameFile(sa, sb)
}

// each applies fn to every shell present, collecting failures rather than
// stopping: bash succeeding is worth having even if fish does not.
func each(cmd string, fn func(shell) error) error {
	found := shells()
	if len(found) == 0 {
		return errors.New("complete: found no supported shell to install into")
	}
	var errs []error
	for _, s := range found {
		if err := fn(s); err != nil {
			errs = append(errs, err)
		}
	}
	// Every shell refusing for the same reason is a real failure; one of three
	// refusing is usually "already installed" and not worth failing over. One that
	// still completes after an uninstall is.
	err := errors.Join(errs...)
	if len(errs) == len(found) || errors.Is(err, errKept) {
		return err
	}
	return nil
}

// errKept is a completion uninstall left in place, since install did not write it.
var errKept = errors.New("install did not write it, so delete it yourself")

// shell is one shell's integration.
type shell interface {
	installed(cmd string) bool
	install(cmd string) error
	uninstall(cmd string) error
}

// shells is the integrations that apply on this machine.
func shells() []shell {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	var out []shell
	// A startup file is created if missing only when its shell is actually
	// installed, so a machine without zsh does not grow a ~/.zshrc.
	if rc := rcFile(home, ".bashrc", "bash"); rc != "" {
		out = append(out, &rcShell{path: rc, body: BashCmd})
	}
	if rc := rcFile(home, ".zshrc", "zsh"); rc != "" {
		out = append(out, &rcShell{path: rc, body: ZshCmd})
	}
	if dir := fishConfigDir(home); dir != "" {
		out = append(out, &fishShell{dir: dir})
	}
	return out
}

// rcFile is the startup file to edit, or "" when that shell is not here.
func rcFile(home, name, bin string) string {
	path := filepath.Join(home, name)
	if _, err := os.Stat(path); err == nil {
		return path
	}
	if _, err := exec.LookPath(bin); err == nil {
		return path
	}
	return ""
}

// fishConfigDir honors XDG, which is where fish actually looks.
func fishConfigDir(home string) string {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		base = filepath.Join(home, ".config")
	}
	dir := filepath.Join(base, "fish")
	if _, err := os.Stat(dir); err == nil {
		return dir
	}
	if _, err := exec.LookPath("fish"); err == nil {
		return dir
	}
	return ""
}

// A completion line is linePrefix, the binary's path, lineSuffix and the command.
const (
	linePrefix = "complete -C "
	lineSuffix = " -o default "
)

// lineBin is the binary a startup file's line calls to complete cmd, and whether it is such a line.
func lineBin(line, cmd string) (string, bool) {
	rest, ok := strings.CutPrefix(line, linePrefix)
	if !ok {
		return "", false
	}
	return strings.CutSuffix(rest, lineSuffix+cmd)
}

// rcShell is a shell configured by a line in a startup file.
type rcShell struct {
	path string
	body func(cmd string) (string, error)
}

func (s *rcShell) installed(cmd string) bool {
	want, err := s.body(cmd)
	if err != nil {
		return false
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		return false
	}
	// A line calling this binary by another path completes it too: the path BashCmd names depends on
	// PATH, and before 1.0.4 it was always the file's.
	return completes(string(data), want, cmd, func(bin string) bool { return sameFile(bin, binPath) })
}

func (s *rcShell) install(cmd string) error {
	want, err := s.body(cmd)
	if err != nil {
		return err
	}
	// Only the line written now counts here. One calling the file behind a link breaks at the next
	// upgrade, so the link's is added after it, and the shell takes the last.
	none := func(string) bool { return false }
	if data, err := os.ReadFile(s.path); err == nil && completes(string(data), want, cmd, none) {
		return fmt.Errorf("already installed in %s", s.path)
	}
	f, err := os.OpenFile(s.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	// A leading newline so appending to a file with no trailing one cannot
	// splice our line onto the end of theirs.
	if _, err := fmt.Fprintf(f, "\n%s\n", want); err != nil {
		return err
	}
	return nil
}

func (s *rcShell) uninstall(cmd string) error {
	want, err := s.body(cmd)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		return err
	}
	lines := strings.Split(string(data), "\n")
	kept := dropBlock(lines, strings.Split(want, "\n"), cmd)
	if len(kept) == len(lines) {
		return fmt.Errorf("not installed in %s", s.path)
	}
	return replaceFile(s.path, strings.Join(kept, "\n"))
}

// replaceFile gives the file at path new content, through a neighboring file and a rename, so an
// interrupted run cannot leave someone with a truncated startup file. The rename lands on the file
// behind a link, which a dotfiles repository keeps, and that file's mode stays: it can hold tokens.
func replaceFile(path, body string) error {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	st, err := os.Stat(real)
	if err != nil {
		return err
	}
	// CreateTemp makes a file only its owner can read, so the content is never more open than it was.
	tmp, err := os.CreateTemp(filepath.Dir(real), filepath.Base(real)+".*.tmp")
	if err != nil {
		return err
	}
	_, err = tmp.WriteString(body)
	if err == nil {
		// Only root can give a file away, and root is who has to: under sudo the user's own startup
		// file would otherwise become one they cannot read. Before the mode, which a chown can clear.
		_ = keepOwner(tmp, st)
		err = tmp.Chmod(st.Mode().Perm())
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), real)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}

// dropBlock removes what install appended: each line it wrote for cmd, with the block's other lines
// and a blank line directly above it. They go only from there, since zsh's bashcompinit line is
// shared by every tool installed this way and by the user's own `complete` lines.
func dropBlock(lines, block []string, cmd string) []string {
	own := block[len(block)-1]
	var kept []string
	for _, line := range lines {
		if line != own && !wroteLine(line, cmd) {
			kept = append(kept, line)
			continue
		}
		for i := len(block) - 2; i >= 0 && len(kept) > 0 && kept[len(kept)-1] == block[i]; i-- {
			kept = kept[:len(kept)-1]
		}
		if n := len(kept); n > 0 && kept[n-1] == "" {
			kept = kept[:n-1]
		}
	}
	return kept
}

// wroteLine reports whether install wrote line for cmd on another day. One with a relative path or
// more options was written by hand.
func wroteLine(line, cmd string) bool {
	bin, ok := lineBin(line, cmd)
	return ok && wasOurs(bin)
}

// wasOurs reports whether bin, what a shell was told to call, is this binary by another path or a file
// an upgrade has removed. Some other program that is there is that program's to complete.
func wasOurs(bin string) bool {
	return isGone(bin) || filepath.IsAbs(bin) && sameFile(bin, binPath)
}

// isGone reports whether bin is the path of a file that is not there. A call with options after the
// path is no path, and was written by hand.
func isGone(bin string) bool {
	if !filepath.IsAbs(bin) || strings.ContainsAny(bin, " \t") {
		return false
	}
	_, err := os.Stat(bin)
	return errors.Is(err, os.ErrNotExist)
}

// completes reports whether body, a startup file, completes cmd with block's last line, or with a line
// whose binary also accepts. The shell takes the last line for a command, so one below calling a file
// that is gone undoes it, and block's other lines do nothing unless they come first.
func completes(body, block, cmd string, also func(bin string) bool) bool {
	lines := strings.Split(body, "\n")
	needed := strings.Split(block, "\n")
	own := needed[len(needed)-1]
	for i := len(lines) - 1; i >= 0; i-- {
		bin, ok := lineBin(lines[i], cmd)
		if lines[i] == own || ok && also(bin) {
			return holdsAll(lines[:i], needed[:len(needed)-1])
		}
		if ok && isGone(bin) {
			return false
		}
	}
	return false
}

func holdsAll(lines, needed []string) bool {
	have := make(map[string]bool)
	for _, line := range lines {
		have[line] = true
	}
	for _, line := range needed {
		if !have[line] {
			return false
		}
	}
	return true
}

// fishShell is configured by a file in the completions directory.
type fishShell struct{ dir string }

func (s *fishShell) file(cmd string) string {
	return filepath.Join(s.dir, "completions", cmd+".fish")
}

func (s *fishShell) installed(cmd string) bool {
	body, err := os.ReadFile(s.file(cmd))
	if err != nil || isBlank(body) {
		return false
	}
	// A file someone wrote completes cmd in its own way.
	bin, ok := fishBin(string(body), cmd)
	return !ok || bin == binPath || !isGone(bin)
}

func (s *fishShell) install(cmd string) error {
	want, err := FishCmd(cmd)
	if err != nil {
		return err
	}
	path := s.file(cmd)
	have, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		return os.WriteFile(path, []byte(want+"\n"), 0o644)
	}
	if err != nil {
		return err
	}
	// What an earlier install wrote is brought up to date. A blank file is one it was stopped at.
	if strings.TrimRight(string(have), "\n") == want || !isBlank(have) && !wroteFish(string(have), cmd) {
		return fmt.Errorf("already installed at %s", path)
	}
	return replaceFile(path, want+"\n")
}

func (s *fishShell) uninstall(cmd string) error {
	path := s.file(cmd)
	body, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("not installed in %s", s.dir)
	}
	if !isBlank(body) && !wroteFish(string(body), cmd) {
		return fmt.Errorf("%s still completes %s: %w", path, cmd, errKept)
	}
	return os.Remove(path)
}

func isBlank(body []byte) bool {
	return strings.TrimSpace(string(body)) == ""
}

// fishBin is what a completion file calls to complete cmd, and whether the file is one FishCmd prints.
func fishBin(body, cmd string) (string, bool) {
	before, after := fishBody(cmd)
	rest, ok := strings.CutPrefix(strings.TrimRight(body, "\n"), before)
	if !ok {
		return "", false
	}
	bin, ok := strings.CutSuffix(rest, after)
	return bin, ok && !strings.Contains(bin, "\n")
}

// wroteFish reports whether install wrote the completion file, today or on another day.
func wroteFish(body, cmd string) bool {
	bin, ok := fishBin(body, cmd)
	return ok && (bin == binPath || wasOurs(bin))
}

// resolveBinPath finds the absolute path of the running binary.
func resolveBinPath() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	// Resolved through symlinks, so a link that is not on PATH and later moves does not leave the
	// shell calling a path that no longer exists.
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	abs, err := filepath.Abs(exe)
	if err != nil {
		return ""
	}
	return abs
}
