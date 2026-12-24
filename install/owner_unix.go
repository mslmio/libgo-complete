//go:build unix

package install

import (
	"os"
	"syscall"
)

// keepOwner gives f the owner and group of the file st describes.
func keepOwner(f *os.File, st os.FileInfo) error {
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	return f.Chown(int(sys.Uid), int(sys.Gid))
}
