//go:build linux

// Command vminit is PID 1 in the test VM that hack/test-vm.sh boots: it mounts
// what the tests need, runs every /tests/*.test as root and powers off.
package main

import (
	"encoding/base64"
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
	args := []string{"-test.v", "-test.count=1"}
	env := []string{"PATH=/", "TMPDIR=/tmp", "HOME=/tmp"}
	cover := exists("/tests/cover")
	if cover {
		if err := os.MkdirAll("/tmp/cover", 0o750); err != nil {
			return err
		}
		// The env reaches the children a test starts from its own binary.
		args = append(args, "-test.gocoverdir=/tmp/cover")
		env = append(env, "GOCOVERDIR=/tmp/cover")
	}
	for _, t := range tests {
		cmd := exec.Command(t, args...)
		cmd.Dir = "/tmp"
		cmd.Env = env
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(t), err)
		}
	}
	if cover {
		return printCoverage("/tmp/cover")
	}
	return nil
}

// printCoverage writes each coverage file to the console, the VM's only way
// out, for hack/test-vm.sh to decode.
func printCoverage(dir string) error {
	files, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join(dir, f.Name()))
		if err != nil {
			return err
		}
		fmt.Println("gpuzap-vm: COVER", f.Name(), base64.StdEncoding.EncodeToString(data))
	}
	return nil
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
