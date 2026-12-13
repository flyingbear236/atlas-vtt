package raster

import (
	"os"
	"testing"
)

// Use the same working directory as the executable for fixtures and local libvips.
func TestMain(m *testing.M) {
	if err := os.Chdir("../.."); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}
