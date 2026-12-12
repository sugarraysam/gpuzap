//go:build linux

// Command vminit is PID 1 in the test VM that hack/test-vm.sh boots: it mounts
// what the tests need, runs every /tests/*.test as root and powers off.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"golang.org/x/sys/unix"
)

func main() {
	if err := run(); err != nil {
		fmt.Println("gpuzap-vm: FAIL:", err)
	} else {
		fmt.Println("gpuzap-vm: PASS")
	}
	unix.Sync()
	_ = unix.Reboot(unix.LINUX_REBOOT_CMD_POWER_OFF)
}

func run() error {
	for _, m := range []struct{ fstype, dir string }{
		{"devtmpfs", "/dev"},
		{"proc", "/proc"},
		{"sysfs", "/sys"},
		{"cgroup2", "/sys/fs/cgroup"},
		{"bpf", "/sys/fs/bpf"},
		{"tmpfs", "/tmp"},
	} {
		if err := os.MkdirAll(m.dir, 0o750); err != nil {
			return err
		}
		if err := unix.Mount(m.fstype, m.dir, m.fstype, 0, ""); err != nil {
			return fmt.Errorf("mount %s: %w", m.dir, err)
		}
	}
	var u unix.Utsname
	_ = unix.Uname(&u)
	fmt.Println("gpuzap-vm: kernel", unix.ByteSliceToString(u.Release[:]))
	tests, err := filepath.Glob("/tests/*.test")
	if err != nil || len(tests) == 0 {
		return fmt.Errorf("no tests in /tests: %w", err)
	}
	for _, t := range tests {
		cmd := exec.Command(t, "-test.v", "-test.count=1")
		cmd.Dir = "/tmp"
		cmd.Env = []string{"PATH=/", "TMPDIR=/tmp", "HOME=/tmp"}
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(t), err)
		}
	}
	return nil
}
