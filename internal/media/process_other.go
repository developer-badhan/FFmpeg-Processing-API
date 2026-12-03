//go:build !linux

package media

import "os/exec"

func setProcessGroup(cmd *exec.Cmd) {}

func cancelGroup(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	return cmd.Process.Kill()
}

func killGroup(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}
