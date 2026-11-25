// Command latchkey runs operator tasks against a Latchkey install, such as
// moving an embedded install into a service.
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
	cli := &cliApp{stdout: os.Stdout, stderr: os.Stderr}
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
