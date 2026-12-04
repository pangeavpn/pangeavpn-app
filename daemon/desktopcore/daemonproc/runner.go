package daemonproc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
)

// Command is one child_process.spawn / spawnSync call. The program is looked
// up on PATH, as Node did with shell: false; Args go to it unchanged.
type Command struct {
	Name string
	Args []string
	// WindowsHide is spawn's windowsHide: no console window on Windows.
	WindowsHide bool
	// Env is the child's environment; nil inherits this process's.
	Env []string
	// Log receives the child's stdout and stderr (stdio ["ignore", fd, fd]);
	// nil is stdio "ignore". Only Start uses it.
	Log *os.File
}

// Result is what spawnSync returned, and what runProcess resolved with.
type Result struct {
	// Status is the exit code; nil when the process was killed by a signal
	// or never started.
	Status *int
	Stdout []byte
	Stderr []byte
	// Err is result.error: the process could not be started.
	Err error
}

// ExitInfo is a child's "exit" event: code, or the signal that ended it.
type ExitInfo struct {
	Code   *int
	Signal string
}

// Child is a running daemon process (ChildProcess).
type Child interface {
	// Kill is child.kill(): SIGTERM, or TerminateProcess on Windows. A child
	// that already exited, or never started, ignores it.
	Kill()
}

// Runner starts processes. Tests replace it so nothing real (let alone
// elevated) runs.
type Runner interface {
	// Run runs a command to completion and collects its output.
	Run(ctx context.Context, cmd Command) Result
	// Start spawns a long-lived child. onError is its "error" event (it
	// could not start; onExit is then never called), onExit its "exit".
	Start(cmd Command, onExit func(ExitInfo), onError func(error)) Child
}

// ExecRunner is the real Runner, over os/exec.
type ExecRunner struct{}

func (ExecRunner) command(ctx context.Context, c Command) *exec.Cmd {
	cmd := exec.CommandContext(ctx, c.Name, c.Args...)
	if c.Env != nil {
		cmd.Env = c.Env
	}
	hideWindow(cmd, c.WindowsHide)
	return cmd
}

// spawnError is the error Node reports for a spawn that never started:
// "spawn <file> ENOENT" for a program that is not there.
func spawnError(name string, err error) error {
	if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("spawn %s ENOENT", name)
	}
	return err
}

// Run implements Runner.
func (r ExecRunner) Run(ctx context.Context, c Command) Result {
	var stdout, stderr bytes.Buffer
	cmd := r.command(ctx, c)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	res := Result{Stdout: stdout.Bytes(), Stderr: stderr.Bytes()}
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		zero := 0
		res.Status = &zero
	case errors.As(err, &exitErr):
		if code := exitErr.ExitCode(); code >= 0 {
			res.Status = &code
		}
	default:
		res.Err = spawnError(c.Name, err)
	}
	return res
}

type execChild struct{ cmd *exec.Cmd }

func (c execChild) Kill() {
	if c.cmd == nil || c.cmd.Process == nil {
		return
	}
	_ = terminate(c.cmd.Process)
}

// Start implements Runner.
func (r ExecRunner) Start(c Command, onExit func(ExitInfo), onError func(error)) Child {
	cmd := r.command(context.Background(), c)
	if c.Log != nil {
		cmd.Stdout = c.Log
		cmd.Stderr = c.Log
	}
	if err := cmd.Start(); err != nil {
		if onError != nil {
			onError(spawnError(c.Name, err))
		}
		return execChild{}
	}
	go func() {
		_ = cmd.Wait()
		info := ExitInfo{}
		if st := cmd.ProcessState; st != nil {
			if code := st.ExitCode(); code >= 0 {
				info.Code = &code
			} else {
				info.Signal = exitSignal(st)
			}
		}
		if onExit != nil {
			onExit(info)
		}
	}()
	return execChild{cmd: cmd}
}
