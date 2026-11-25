package main

import (
	"context"
	"io"
)

type cliApp struct {
	stdout io.Writer
	stderr io.Writer
}

func (a *cliApp) run(ctx context.Context, args []string) error {
	root := a.rootCommand()
	root.SetArgs(args)
	return root.ExecuteContext(ctx)
}

func (a *cliApp) statusWriter() io.Writer {
	if a.stderr != nil {
		return a.stderr
	}
	return a.stdout
}
