//go:build !linux && !darwin

package server

func freeSpace(string) uint64 { return 0 }
