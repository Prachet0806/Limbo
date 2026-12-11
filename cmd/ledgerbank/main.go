package main

import (
	"flag"
	"log"
	"net/http"
	"time"

	"limbo/internal/ledgerbank"
)

func main() {
	var settings ledgerbank.Settings
	listen := flag.String("listen", ":8070", "HTTP listen address")
	flag.Uint64Var(&settings.Seed, "seed", 1, "fault seed")
	flag.BoolVar(&settings.HonorKey, "honor-key", true, "honor Idempotency-Key")
	flag.BoolVar(&settings.Lookup, "lookup", true, "enable lookup")
	flag.Uint64Var(&settings.DropPercent, "drop-percent", 10, "apply then drop percentage")
	flag.Uint64Var(&settings.RejectPercent, "reject-percent", 2, "reject before applying percentage")
	flag.Uint64Var(&settings.Ambiguous, "ambiguous-percent", 0, "apply then return 500 percentage")
	flag.DurationVar(&settings.Delay, "delay", 0, "base response delay")
	flag.DurationVar(&settings.Jitter, "jitter", 0, "maximum added response jitter")
	flag.BoolVar(&settings.EnableControls, "enable-controls", false, "enable the demo delay control endpoint")
	flag.BoolVar(&settings.CloseConnection, "close-connections", false, "close HTTP connections after each response")
	flag.Parse()
	if settings.DropPercent > 100 || settings.RejectPercent > 100 || settings.Ambiguous > 100 ||
		settings.DropPercent+settings.RejectPercent+settings.Ambiguous > 100 ||
		settings.Delay < 0 || settings.Jitter < 0 {
		log.Fatal("invalid fault settings")
	}
	server := &http.Server{Addr: *listen, Handler: ledgerbank.New(settings).Handler(), ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(server.ListenAndServe())
}
