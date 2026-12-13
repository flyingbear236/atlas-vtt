//go:build !windows

package raster

import "os/exec"

func configureImageProcess(cmd *exec.Cmd) {}
