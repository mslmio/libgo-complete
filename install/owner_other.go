//go:build !unix

package install

import "os"

func keepOwner(*os.File, os.FileInfo) error { return nil }
