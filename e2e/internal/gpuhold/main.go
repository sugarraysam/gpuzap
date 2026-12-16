// Command gpu-hold holds GPU device files open, or only mapped, until it is
// stopped. The e2e roles install it under the names of the daemons and pods
// that hold GPUs on real hosts, so the kernel sees their comm; under such a
// name it ignores its arguments and acts as that daemon (e2e/ASSUMPTIONS.md).
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/coreos/go-systemd/v22/daemon"
	"golang.org/x/sys/unix"
)

// personas are the daemons gpu-hold stands in for, by command name.
var personas = map[string][]string{
	"nvidia-persistenced": {"-fork", "-pidfile", "/var/run/nvidia-persistenced/nvidia-persistenced.pid", "-skip-busy", "-rpc", "/var/run/nvidia-persistenced", "all"},
	"nv-hostengine":       {"-skip-busy", "all"},
	"nv-fabricmanager":    {"-fork", "-pidfile", "/var/run/nvidia-fabricmanager/nv-fabricmanager.pid"},
}

const daemonEnv = "GPUHOLD_DAEMON"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "gpu-hold:", err)
		os.Exit(1)
	}
}

func run() error {
	args := os.Args[1:]
	if p, ok := personas[filepath.Base(os.Args[0])]; ok {
		args = p
	}
	fs := flag.NewFlagSet("gpu-hold", flag.ContinueOnError)
	fork := fs.Bool("fork", false, "hold in a child and exit once it holds, as a Type=forking daemon does")
	pidFile := fs.String("pidfile", "", "with -fork, write the child's PID here")
	mmap := fs.Bool("mmap", false, "map each device and close it, so only the mapping holds it")
	skipBusy := fs.Bool("skip-busy", false, "skip a device whose open fails with EBUSY (cordoned)")
	rpc := fs.String("rpc", "", "on SIGUSR1, open the device DIR/request names and write the result to DIR/ack")
	if err := fs.Parse(args); err != nil {
		return err
	}
	paths, err := expand(fs.Args())
	if err != nil {
		return err
	}
	if *fork && os.Getenv(daemonEnv) == "" {
		return spawn(*pidFile)
	}
	held, err := hold(paths, *mmap, *skipBusy)
	if err != nil {
		return err
	}
	if err := ready(); err != nil {
		return err
	}
	fmt.Printf("holding %d of %d devices\n", held, len(paths))
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT)
	request := make(chan os.Signal, 1)
	if *rpc != "" {
		signal.Notify(request, syscall.SIGUSR1)
	}
	for {
		select {
		case <-stop:
			return nil
		case <-request:
			if err := answer(*rpc); err != nil {
				fmt.Fprintln(os.Stderr, "gpu-hold:", err)
			}
		}
	}
}

// answer opens the device nvidia-smi --persistence-mode=1 asks for and keeps
// it open, as nvidia-persistenced does (e2e/ASSUMPTIONS.md E18).
func answer(dir string) error {
	req, err := os.ReadFile(filepath.Join(dir, "request"))
	if err != nil {
		return err
	}
	result := "ok"
	if _, err := unix.Open(strings.TrimSpace(string(req)), unix.O_RDWR|unix.O_CLOEXEC, 0); err != nil {
		result = err.Error()
	}
	return os.WriteFile(filepath.Join(dir, "ack"), []byte(result+"\n"), 0o644)
}

func expand(args []string) ([]string, error) {
	var paths []string
	for _, a := range args {
		if a != "all" {
			paths = append(paths, a)
			continue
		}
		gpus, err := filepath.Glob("/dev/nvidia[0-9]*")
		if err != nil {
			return nil, err
		}
		paths = append(paths, gpus...)
	}
	return paths, nil
}

// hold opens every path and keeps it open or mapped for the life of the process.
func hold(paths []string, mmap, skipBusy bool) (int, error) {
	held := 0
	for _, p := range paths {
		fd, err := unix.Open(p, unix.O_RDWR|unix.O_CLOEXEC, 0)
		if errors.Is(err, unix.EBUSY) && skipBusy {
			continue
		}
		if err != nil {
			return held, fmt.Errorf("open %s: %w", p, err)
		}
		if mmap {
			if _, err := unix.Mmap(fd, 0, os.Getpagesize(), unix.PROT_READ, unix.MAP_SHARED); err != nil {
				return held, fmt.Errorf("mmap %s: %w", p, err)
			}
			if err := unix.Close(fd); err != nil {
				return held, err
			}
		}
		held++
	}
	return held, nil
}

// ready tells the parent of a -fork, or systemd for a Type=notify unit, that
// the devices are held.
func ready() error {
	if os.Getenv(daemonEnv) != "" {
		w := os.NewFile(3, "ready")
		_, err := w.WriteString("ok")
		return errors.Join(err, w.Close())
	}
	_, err := daemon.SdNotify(false, daemon.SdNotifyReady)
	return err
}

// spawn runs gpu-hold again as a session leader and returns once it holds.
func spawn(pidFile string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	devNull, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	// exe, not /proc/self/exe: the kernel takes comm from the path it executes.
	cmd := exec.Command(exe, os.Args[1:]...)
	cmd.Args[0] = os.Args[0]
	cmd.Env = append(os.Environ(), daemonEnv+"=1")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = devNull, devNull, devNull
	cmd.ExtraFiles = []*os.File{w}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = w.Close()
	buf := make([]byte, 2)
	if _, err := r.Read(buf); err != nil {
		return fmt.Errorf("the daemon exited before it held its devices: %w", err)
	}
	if pidFile == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(pidFile), 0o755); err != nil {
		return err
	}
	return os.WriteFile(pidFile, []byte(strconv.Itoa(cmd.Process.Pid)+"\n"), 0o644)
}
