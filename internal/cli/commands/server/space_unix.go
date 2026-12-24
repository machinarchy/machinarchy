//go:build linux || darwin

package server

import "golang.org/x/sys/unix"

func freeSpace(path string) uint64 {
	var stat unix.Statfs_t
	if err := unix.Statfs(path, &stat); err != nil {
		return 0
	}

	return stat.Bavail * uint64(stat.Bsize) // #nosec G115 -- a block size is positive
}
