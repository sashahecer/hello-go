package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

var RunCommandDefinition = ToolDefinition{
	Name: "run_command",
	Description: `Run a shell command in the working directory and return its combined stdout
and stderr (truncated to 30000 bytes). Use this to build the project (build.bat
or 'go build .'), run tests, git commands, or anything else that needs a real
process. The default shell is cmd on Windows and sh elsewhere.`,
	InputSchema: RunCommandInputSchema,
	Function:    RunCommand,
}

type RunCommandInput struct {
	Command   string `json:"command" jsonschema_description:"The shell command to run, e.g. 'build.bat' or 'go build .'."`
	Shell     string `json:"shell,omitempty" jsonschema_description="Optional shell: 'cmd' (default on Windows), 'sh'/'bash', or 'powershell'."`
	TimeoutMS int    `json:"timeout_ms,omitempty" jsonschema_description:"Optional timeout in milliseconds. Defaults to 120000."`
}

var RunCommandInputSchema = GenerateSchema[RunCommandInput]()

const (
	runCommandDefaultTimeout = 120 * time.Second
	runCommandOutputLimit    = 30000
)

func RunCommand(input json.RawMessage) (string, error) {
	runCommandInput := RunCommandInput{}
	err := json.Unmarshal(input, &runCommandInput)
	if err != nil {
		return "", fmt.Errorf("invalid tool input: %w", err)
	}
	if runCommandInput.Command == "" {
		return "", fmt.Errorf("command is required")
	}

	timeout := runCommandDefaultTimeout
	if runCommandInput.TimeoutMS > 0 {
		timeout = time.Duration(runCommandInput.TimeoutMS) * time.Millisecond
	}

	shell := strings.ToLower(strings.TrimSpace(runCommandInput.Shell))
	if shell == "" {
		if runtime.GOOS == "windows" {
			shell = "cmd"
		} else {
			shell = "sh"
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	var cmd *exec.Cmd
	switch shell {
	case "cmd", "cmd.exe":
		cmd = exec.CommandContext(ctx, "cmd", "/C", runCommandInput.Command)
	case "powershell", "powershell.exe", "pwsh":
		cmd = exec.CommandContext(ctx, "powershell", "-NoProfile", "-Command", runCommandInput.Command)
	default: // sh, bash and friends
		cmd = exec.CommandContext(ctx, shell, "-c", runCommandInput.Command)
	}

	var output bytes.Buffer
	cmd.Dir = "."
	cmd.Stdout = &output
	cmd.Stderr = &output

	err = cmd.Run()

	body := output.Bytes()
	truncated := false
	if len(body) > runCommandOutputLimit {
		body = body[:runCommandOutputLimit]
		truncated = true
	}

	header := fmt.Sprintf("shell: %s\nexit: %s\n", shell, exitStatus(err))
	if truncated {
		header += fmt.Sprintf("note: output truncated to %d bytes\n", runCommandOutputLimit)
	}
	return header + "\n" + string(body), nil
}

// exitStatus renders the outcome of a finished command: ok, an exit code, or
// the raw error (timeout, command not found, ...).
func exitStatus(err error) string {
	if err == nil {
		return "ok"
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return fmt.Sprintf("code %d", exitErr.ExitCode())
	}
	return err.Error()
}
