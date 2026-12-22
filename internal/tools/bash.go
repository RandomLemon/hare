package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

type bashArgs struct {
	Command string `json:"command"`
	Timeout int    `json:"timeout"`
}

type bashTool struct{ workspace string }

func (t *bashTool) Name() string { return "bash" }

func (t *bashTool) Description() string {
	return "Run a shell command with bash in the workspace. Returns combined stdout/stderr and the exit code."
}

func (t *bashTool) Parameters() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"command":{"type":"string"},"timeout":{"type":"integer","description":"timeout in seconds (default 120, max 600)"}},"required":["command"]}`)
}

func (t *bashTool) Execute(ctx context.Context, args json.RawMessage, progress func(chunk string)) (string, error) {
	var a bashArgs
	if err := decodeArgs(args, &a); err != nil {
		return "", err
	}
	if a.Command == "" {
		return "", errors.New("command is required")
	}
	timeout := a.Timeout
	if timeout == 0 {
		timeout = 120
	}
	if timeout < 1 || timeout > 600 {
		return "", errors.New("timeout must be between 1 and 600 seconds")
	}

	ctx2, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx2, "bash", "-c", a.Command)
	cmd.Dir = t.workspace
	cmd.Env = os.Environ()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 2 * time.Second

	r, w, err := os.Pipe()
	if err != nil {
		return "", err
	}
	cmd.Stdout = w
	cmd.Stderr = w
	if err := cmd.Start(); err != nil {
		r.Close()
		w.Close()
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", err
	}
	w.Close()

	var out bytes.Buffer
	buf := make([]byte, 4096)
	for {
		n, readErr := r.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			out.Write(chunk)
			if progress != nil {
				progress(string(chunk))
			}
		}
		if readErr != nil {
			break
		}
	}
	r.Close()
	_ = cmd.Wait()

	if ctx.Err() != nil {
		return "", ctx.Err()
	}

	output := out.String()
	if len(output) > 40000 {
		total := len(output)
		output = output[:20000] + fmt.Sprintf("\n...[truncated %d bytes]...\n", total-40000) + output[total-20000:]
	}

	var footer string
	switch {
	case errors.Is(ctx2.Err(), context.DeadlineExceeded):
		footer = fmt.Sprintf("[timed out after %ds]", timeout)
	case cmd.ProcessState != nil && cmd.ProcessState.ExitCode() < 0:
		footer = "[terminated by signal]"
	default:
		code := 0
		if cmd.ProcessState != nil {
			code = cmd.ProcessState.ExitCode()
		}
		footer = fmt.Sprintf("[exit code: %d]", code)
	}
	if output == "" {
		return footer, nil
	}
	if !strings.HasSuffix(output, "\n") {
		output += "\n"
	}
	return output + footer, nil
}
