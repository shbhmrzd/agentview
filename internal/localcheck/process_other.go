//go:build !darwin && !linux

package localcheck

import "os/exec"

func supervise(*exec.Cmd) bool { return false }
