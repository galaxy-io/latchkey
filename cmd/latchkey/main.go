// Command latchkey is Latchkey's command line client: the admin UI's
// actions against a Latchkey server, and operator tasks such as moving an
// embedded install into a service.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	os.Exit(runMain())
}

func runMain() int {
	// A command that needs no context still runs where there is no home
	// directory to keep one in.
	path, err := defaultContextPath()
	cli := &cliApp{stdin: os.Stdin, stdout: os.Stdout, stderr: os.Stderr, contextPath: path, contextPathErr: err}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	if err := cli.run(ctx, os.Args[1:]); err != nil {
		printCLIError(err)
		return 1
	}
	return 0
}

func printCLIError(err error) {
	_, _ = fmt.Fprintln(os.Stderr, "latchkey:", err)
}
