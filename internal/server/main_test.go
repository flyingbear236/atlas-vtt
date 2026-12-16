package server

import (
	"os"
	"path/filepath"
	"testing"
)

// Use the same working directory as the executable for fixtures and local libvips.
func TestMain(m *testing.M) {
	dir, err := os.Getwd()
	if err != nil {
		panic(err)
	}
	// Profiling subprocesses inherit the repository root from their parent.
	if filepath.Base(dir) == "server" && filepath.Base(filepath.Dir(dir)) == "internal" {
		if err := os.Chdir("../.."); err != nil {
			panic(err)
		}
	}
	os.Exit(m.Run())
}
