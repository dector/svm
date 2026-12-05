// Package execution defines transport-independent guest operations.
// A REPL interprets input into requests; executors never parse REPL syntax.
package execution

import "context"

// Request executes an executable directly, without interpreting shell syntax.
// OS-specific commands are intentionally not portable configuration operations.
// Future portable operations should extend this contract rather than expose
// worker protocol messages to callers.
type Request struct {
	Argv []string `json:"argv"`
}

// Result distinguishes an ordinary command failure from an execution error.
// Output is buffered; interactive and streaming commands are not supported yet.
type Result struct {
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
	ExitCode int    `json:"exit_code"`
}

// Executor can be implemented by a worker client or a direct SSH interpreter.
type Executor interface {
	Execute(context.Context, Request) (Result, error)
}
