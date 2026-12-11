package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"

	"limbo/internal/explore"
)

func main() {
	var settings explore.Settings
	flag.StringVar(&settings.Proxy, "proxy", "./bin/limbo", "path to a Limbo binary built with -tags failpoints")
	flag.StringVar(&settings.Redis, "redis", "127.0.0.1:6379", "dedicated Redis address (AOF always)")
	flag.BoolVar(&settings.Smoke, "smoke", false, "run three representative schedules per seed")
	flag.BoolVar(&settings.Mutants, "mutants", false, "also run the four deliberate regressions")
	flag.IntVar(&settings.Workers, "parallel", 6, "maximum simultaneous schedules")
	rawSeeds := flag.String("seeds", "11", "comma-separated unsigned seeds")
	reportPath := flag.String("report", "", "write the Markdown report to this path")
	flag.Parse()
	seeds, err := parseSeeds(*rawSeeds)
	if err != nil || settings.Workers < 1 || settings.Workers > 32 {
		log.Fatalf("use valid unique seeds and parallelism between 1 and 32: %v", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	results, mutants, err := explore.Run(ctx, settings, seeds)
	if err != nil {
		log.Fatal(err)
	}
	var output io.Writer = os.Stdout
	var file *os.File
	if *reportPath != "" {
		file, err = os.Create(*reportPath)
		if err != nil {
			log.Fatal(err)
		}
		output = file
	}
	passed, err := explore.Report(output, results, mutants)
	if file != nil {
		closeErr := file.Close()
		if err == nil {
			err = closeErr
		}
	}
	if err != nil {
		log.Fatal(err)
	}
	if !passed {
		os.Exit(1)
	}
}

func parseSeeds(raw string) ([]uint64, error) {
	fields := strings.Split(raw, ",")
	seeds := make([]uint64, 0, len(fields))
	seen := map[uint64]bool{}
	for _, field := range fields {
		seed, err := strconv.ParseUint(strings.TrimSpace(field), 10, 64)
		if err != nil || seen[seed] {
			return nil, fmt.Errorf("invalid or duplicate seed %q", field)
		}
		seeds = append(seeds, seed)
		seen[seed] = true
	}
	return seeds, nil
}
