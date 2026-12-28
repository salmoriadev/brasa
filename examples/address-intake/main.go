// Command address-intake turns shipping labels typed by customers into structured addresses.
package main

import (
	"context"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"strconv"
	"syscall"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "address of the public API")
	debugHost := flag.String("debug-host", "127.0.0.1", "IP address of the profiling endpoints; anything else exposes them to the network")
	debugPort := flag.Int("debug-port", 6060, "port of the profiling endpoints")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := serve(ctx, os.Stdout, *addr, net.JoinHostPort(*debugHost, strconv.Itoa(*debugPort)), newHandler())
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "address-intake:", err)
		os.Exit(1)
	}
}
