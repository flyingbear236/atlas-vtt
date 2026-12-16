package server

import "golang.org/x/sys/windows"

func storageFree(root string) (uint64, error) {
	p, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return 0, err
	}
	var free, total, available uint64
	err = windows.GetDiskFreeSpaceEx(p, &free, &total, &available)
	return free, err
}
