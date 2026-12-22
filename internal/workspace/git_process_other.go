//go:build !darwin && !linux

package workspace

import "os/exec"

func configureGitProcessGroup(*exec.Cmd) bool {
	return false
}
