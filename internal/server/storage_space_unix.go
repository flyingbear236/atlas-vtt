//go:build linux || darwin || freebsd || dragonfly

package server

import "golang.org/x/sys/unix"

func storageFree(root string) (uint64, error) {
	var stat unix.Statfs_t
	if err := unix.Statfs(root, &stat); err != nil {
		return 0, err
	}
	return uint64(stat.Bavail) * uint64(stat.Bsize), nil
}
