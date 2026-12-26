//go:build !windows

package cli

import (
	"os"
	"syscall"
)

// ownFolder says that a folder is this person's and nobody else can change it:
// zsh refuses to read completions from any other.
func ownFolder(path string) bool {
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0o022 != 0 {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)

	return ok && int(stat.Uid) == os.Geteuid()
}
