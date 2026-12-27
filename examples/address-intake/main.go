// Command address-intake turns shipping labels typed by customers into structured addresses.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "address of the public API")
	debugPort := flag.Int("debug-port", 6060, "loopback port of the profiling endpoints")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := serve(ctx, os.Stdout, *addr, *debugPort, newHandler())
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "address-intake:", err)
		os.Exit(1)
	}
}
