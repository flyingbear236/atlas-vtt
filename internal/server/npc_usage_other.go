//go:build !windows && !linux

package server

func npcProcessUsage() (float64, uint64) { return -1, 0 }
