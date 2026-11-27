// Command flight-hunter hunts cheap flights from home airports,
// tracks prices in SQLite, and serves a dashboard of found deals.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/calelamb/flight-deal-hunter/internal/config"
	"github.com/calelamb/flight-deal-hunter/internal/hunt"
	"github.com/calelamb/flight-deal-hunter/internal/providers"
	"github.com/calelamb/flight-deal-hunter/internal/report"
	"github.com/calelamb/flight-deal-hunter/internal/store"
	"github.com/calelamb/flight-deal-hunter/internal/web"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "hunt":
		err = runHunt(os.Args[2:])
	case "serve":
		err = runServe(os.Args[2:])
	case "history":
		err = runHistory(os.Args[2:])
	case "-h", "--help", "help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", os.Args[1])
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "flight-hunter: %v\n", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `flight-hunter — hunt cheap flights from your home airports

Usage:
  flight-hunter hunt    [--origins PVU,SLC] [--destinations LAS,DEN] [--days 14] [--max-queries 80] [--db path] [--config file] [--json]
  flight-hunter serve   [--addr :8420] [--db path] [--config file]
  flight-hunter history [--db path] [--config file] [--json]

Every hunt prints provider status; a failed provider is reported,
never silently treated as zero fares.`)
}

// commonFlags are shared by all subcommands.
type commonFlags struct {
	configPath string
	dbPath     string
	logLevel   string
	origins    string
	dests      string
	days       int
	maxQueries int
	threshold  float64
	addr       string
	jsonOut    bool
}

func loadConfig(fs *flag.FlagSet, args []string, withHunt, withServe bool) (config.Config, *commonFlags, error) {
	cf := &commonFlags{}
	fs.StringVar(&cf.configPath, "config", "", "JSON config file path")
	fs.StringVar(&cf.dbPath, "db", "", "SQLite database path")
	fs.StringVar(&cf.logLevel, "log-level", "", "log level: debug|info|warn|error")
	if withHunt {
		fs.StringVar(&cf.origins, "origins", "", "comma-separated origins, e.g. PVU,SLC")
		fs.StringVar(&cf.dests, "destinations", "", "comma-separated destinations")
		fs.IntVar(&cf.days, "days", 0, "rolling window in days")
		fs.IntVar(&cf.maxQueries, "max-queries", 0, "max queries per run (0 = config/default)")
		fs.Float64Var(&cf.threshold, "threshold", 0, "standout threshold in USD")
	}
	if withServe {
		fs.StringVar(&cf.addr, "addr", "", "server listen address")
	}
	fs.BoolVar(&cf.jsonOut, "json", false, "print output as JSON")
	if err := fs.Parse(args); err != nil {
		return config.Config{}, nil, err
	}

	cfg := config.Defaults()
	if err := config.LoadFile(&cfg, cf.configPath); err != nil {
		return config.Config{}, nil, err
	}
	// Only explicitly-set flags override the file / defaults.
	ov := config.Overrides{DBPath: cf.dbPath, LogLevel: cf.logLevel, ServerAddr: cf.addr}
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "origins":
			ov.Origins = config.SplitList(cf.origins)
		case "destinations":
			ov.Destinations = config.SplitList(cf.dests)
		case "days":
			ov.WindowDays, ov.HasWindowDays = cf.days, true
		case "max-queries":
			ov.MaxQueries, ov.HasMaxQueries = cf.maxQueries, true
		case "threshold":
			ov.StandoutThresholdUSD, ov.HasStandout = cf.threshold, true
		}
	})
	cfg.Apply(ov)
	if err := cfg.Validate(); err != nil {
		return config.Config{}, nil, err
	}
	return cfg, cf, nil
}

func logger(cfg config.Config) (*slog.Logger, error) {
	lvl, err := config.LogLevelValue(cfg.LogLevel)
	if err != nil {
		return nil, err
	}
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.Level(lvl)})), nil
}

func runHunt(args []string) error {
	fs := flag.NewFlagSet("hunt", flag.ContinueOnError)
	cfg, cf, err := loadConfig(fs, args, true, false)
	if err == flag.ErrHelp {
		return nil
	}
	if err != nil {
		return err
	}
	log, err := logger(cfg)
	if err != nil {
		return err
	}
	st, err := store.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer st.Close()

	// Provider list: add a new source by appending one adapter here.
	provs := []providers.Provider{
		&providers.GoogleFlights{Python: cfg.ResolveSidecarPython(), Script: cfg.SidecarScript},
	}
	runner := hunt.New(cfg, st, provs, log)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	result, err := runner.Run(ctx)
	if err != nil {
		return fmt.Errorf("hunt: %w", err)
	}
	if cf.jsonOut {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(result)
	}
	report.Print(os.Stdout, result.Fares, result.Providers, cfg.StandoutThresholdUSD, result.Queries)
	return nil
}

func runServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	cfg, _, err := loadConfig(fs, args, false, true)
	if err == flag.ErrHelp {
		return nil
	}
	if err != nil {
		return err
	}
	log, err := logger(cfg)
	if err != nil {
		return err
	}
	st, err := store.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer st.Close()

	srv := &http.Server{
		Addr:              cfg.ServerAddr,
		Handler:           web.New(st, cfg, log).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()
	log.Info("serving dashboard", "addr", cfg.ServerAddr, "db", cfg.DBPath)
	fmt.Printf("Flight Deal Hunter dashboard: http://localhost%s\n", cfg.ServerAddr)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		return fmt.Errorf("serve: %w", err)
	}
	return nil
}

func runHistory(args []string) error {
	fs := flag.NewFlagSet("history", flag.ContinueOnError)
	cfg, cf, err := loadConfig(fs, args, false, false)
	if err == flag.ErrHelp {
		return nil
	}
	if err != nil {
		return err
	}
	st, err := store.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer st.Close()

	rows, err := st.CheapestEverPerRoute()
	if err != nil {
		return err
	}
	if cf.jsonOut {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(rows)
	}
	if len(rows) == 0 {
		fmt.Println("No sightings yet. Run `flight-hunter hunt` first.")
		return nil
	}
	fmt.Println("Cheapest-ever fare per route:")
	for _, r := range rows {
		fmt.Printf("  %s → %s  %-8s  %s → %s  %-18s  $%.0f  (%s, seen %s)\n",
			r.Origin, r.Destination, r.TripType, r.DepartDate, r.ReturnDate,
			r.Airline, r.Price, r.Source, r.SeenAt)
	}
	return nil
}
