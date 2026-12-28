// Command eval runs one of the services of the evaluation set.
package main

import (
	"context"
	"flag"
	"fmt"
	"maps"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"github.com/salmoriadev/brasa/examples/eval/auditlog"
	"github.com/salmoriadev/brasa/examples/eval/badges"
	"github.com/salmoriadev/brasa/examples/eval/contacts"
	"github.com/salmoriadev/brasa/examples/eval/coupons"
	"github.com/salmoriadev/brasa/examples/eval/labels"
	"github.com/salmoriadev/brasa/examples/eval/masks"
	"github.com/salmoriadev/brasa/examples/eval/nearby"
	"github.com/salmoriadev/brasa/examples/eval/postal"
	"github.com/salmoriadev/brasa/examples/eval/prices"
	"github.com/salmoriadev/brasa/examples/eval/receipts"
	"github.com/salmoriadev/brasa/examples/eval/routing"
	"github.com/salmoriadev/brasa/examples/eval/search"
	"github.com/salmoriadev/brasa/examples/eval/sessions"
	"github.com/salmoriadev/brasa/examples/eval/sitemap"
	"github.com/salmoriadev/brasa/examples/eval/slugs"
	"github.com/salmoriadev/brasa/examples/eval/stock"
	"github.com/salmoriadev/brasa/examples/eval/tariffs"
)

// services has the constructor of each service. Only the chosen one is called,
// so a profile has nothing of the others.
var services = map[string]func() http.Handler{
	"auditlog": auditlog.New,
	"badges":   badges.New,
	"contacts": contacts.New,
	"coupons":  coupons.New,
	"labels":   labels.New,
	"masks":    masks.New,
	"nearby":   nearby.New,
	"postal":   postal.New,
	"prices":   prices.New,
	"receipts": receipts.New,
	"routing":  routing.New,
	"search":   search.New,
	"sessions": sessions.New,
	"sitemap":  sitemap.New,
	"slugs":    slugs.New,
	"stock":    stock.New,
	"tariffs":  tariffs.New,
}

func main() {
	names := slices.Sorted(maps.Keys(services))
	service := flag.String("service", "", "service to run: "+strings.Join(names, ", "))
	addr := flag.String("addr", "127.0.0.1:8080", "address of the public API")
	debugAddr := flag.String("debug-addr", "127.0.0.1:6060", "address of the profiling endpoints")
	flag.Parse()

	create := services[*service]
	if create == nil {
		fmt.Fprintf(os.Stderr, "eval: unknown service %q\n", *service)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := serve(ctx, os.Stdout, *addr, *debugAddr, create())
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "eval:", err)
		os.Exit(1)
	}
}
