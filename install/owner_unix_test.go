//go:build unix

package install

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// Under sudo the file is written as root, and a 0600 startup file that became root's is one its user's
// next shell cannot read.
func TestRcShellUninstallKeepsOwner(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("only root can give a file away")
	}
	binPath = "/usr/local/bin/mytool"
	s := &rcShell{path: filepath.Join(t.TempDir(), ".bashrc"), body: BashCmd}
	if err := s.install("mytool"); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(s.path, 1234, 1235); err != nil {
		t.Fatal(err)
	}
	if err := s.uninstall("mytool"); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(s.path)
	if err != nil {
		t.Fatal(err)
	}
	if sys := st.Sys().(*syscall.Stat_t); sys.Uid != 1234 || sys.Gid != 1235 {
		t.Errorf("the file became %d:%d's", sys.Uid, sys.Gid)
	}
}
