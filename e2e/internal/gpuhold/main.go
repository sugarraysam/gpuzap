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
	rpc := fs.String("rpc", "", "on SIGUSR1, close or open the device DIR/request names and write DIR/ack, as nvidia-smi asks persistenced around a reset")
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
	fmt.Printf("holding %d of %d devices\n", len(held), len(paths))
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
			if err := answer(*rpc, held); err != nil {
				fmt.Fprintln(os.Stderr, "gpu-hold:", err)
			}
		}
	}
}

// answer closes or opens one device, as nvidia-persistenced does when
// nvidia-smi resets a GPU (e2e/ASSUMPTIONS.md E16). A reopen the cordon
// refuses leaves the device closed, the way the daemon logs and moves on.
func answer(dir string, held map[string]int) error {
	req, err := os.ReadFile(filepath.Join(dir, "request"))
	if err != nil {
		return err
	}
	verb, path, _ := strings.Cut(strings.TrimSpace(string(req)), " ")
	result := "ok"
	switch verb {
	case "close":
		if fd, ok := held[path]; ok && fd >= 0 {
			delete(held, path)
			err = unix.Close(fd)
		}
	case "open":
		var fd int
		fd, err = unix.Open(path, unix.O_RDWR|unix.O_CLOEXEC, 0)
		if err == nil {
			held[path] = fd
		}
	default:
		err = fmt.Errorf("unknown request %q", req)
	}
	if err != nil {
		result = err.Error()
		fmt.Fprintf(os.Stderr, "gpu-hold: %s %s: %v\n", verb, path, err)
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

// hold opens every path and keeps it open or mapped for the life of the
// process. It returns the descriptors it keeps open, by path.
func hold(paths []string, mmap, skipBusy bool) (map[string]int, error) {
	held := map[string]int{}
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
			fd = -1
		}
		held[p] = fd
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
