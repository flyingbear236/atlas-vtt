//go:build !windows && !linux && !darwin

package server

func npcProcessUsage() (float64, uint64) { return -1, 0 }
