// Command eval2 runs one of the services of the second evaluation set.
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

	"github.com/salmoriadev/brasa/examples/eval2/backups"
	"github.com/salmoriadev/brasa/examples/eval2/calendars"
	"github.com/salmoriadev/brasa/examples/eval2/customs"
	"github.com/salmoriadev/brasa/examples/eval2/genes"
	"github.com/salmoriadev/brasa/examples/eval2/glossary"
	"github.com/salmoriadev/brasa/examples/eval2/logsearch"
	"github.com/salmoriadev/brasa/examples/eval2/orgchart"
	"github.com/salmoriadev/brasa/examples/eval2/plates"
	"github.com/salmoriadev/brasa/examples/eval2/recipes"
	"github.com/salmoriadev/brasa/examples/eval2/subtitles"
	"github.com/salmoriadev/brasa/examples/eval2/subway"
	"github.com/salmoriadev/brasa/examples/eval2/thumbnails"
	"github.com/salmoriadev/brasa/examples/eval2/timetable"
	"github.com/salmoriadev/brasa/examples/eval2/tracks"
	"github.com/salmoriadev/brasa/examples/eval2/vitals"
	"github.com/salmoriadev/brasa/examples/eval2/weather"
	"github.com/salmoriadev/brasa/examples/eval2/wildfire"
)

// services has the constructor of each service. Only the chosen one is called,
// so a profile has nothing of the others.
var services = map[string]func() http.Handler{
	"backups":    backups.New,
	"calendars":  calendars.New,
	"customs":    customs.New,
	"genes":      genes.New,
	"glossary":   glossary.New,
	"logsearch":  logsearch.New,
	"orgchart":   orgchart.New,
	"plates":     plates.New,
	"recipes":    recipes.New,
	"subtitles":  subtitles.New,
	"subway":     subway.New,
	"thumbnails": thumbnails.New,
	"timetable":  timetable.New,
	"tracks":     tracks.New,
	"vitals":     vitals.New,
	"weather":    weather.New,
	"wildfire":   wildfire.New,
}

func main() {
	names := slices.Sorted(maps.Keys(services))
	service := flag.String("service", "", "service to run: "+strings.Join(names, ", "))
	addr := flag.String("addr", "127.0.0.1:8080", "address of the public API")
	debugAddr := flag.String("debug-addr", "127.0.0.1:6060", "address of the profiling endpoints")
	flag.Parse()

	create := services[*service]
	if create == nil {
		fmt.Fprintf(os.Stderr, "eval2: unknown service %q\n", *service)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := serve(ctx, os.Stdout, *addr, *debugAddr, create())
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "eval2:", err)
		os.Exit(1)
	}
}
