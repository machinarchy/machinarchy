//go:build race

package service

// raceEnabled reports that the race detector is on, which makes the SQLite
// driver, written in Go, many times slower.
const raceEnabled = true
