package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/j000k3r/probeglass/internal/config"
	"github.com/j000k3r/probeglass/internal/demo"
	"github.com/j000k3r/probeglass/internal/privdrop"
	"github.com/j000k3r/probeglass/internal/store"
)

// seed fills the database with demo data. It exists so the dashboard can be
// looked at without waiting a week for history to accumulate.
//
// The datasets and the generator live in internal/demo, because the demo
// generator and the tests write the same ones. This file is only the shell
// around them: the flags, a store, and a sentence. --starter writes the four
// small sensors the end-to-end tests start from.
func seed(args []string) error {
	fs := flag.NewFlagSet("seed", flag.ContinueOnError)
	demoFlag := fs.Bool("demo", false, "create demo sensors with synthetic history")
	starterFlag := fs.Bool("starter", false, "create the four small starter sensors (used by the tests)")
	listen := fs.String("listen", "", "address the daemon will listen on, for the starter sensor that watches it")
	days := fs.Int("days", 7, "how many days of history to synthesise")
	configPath := fs.String("config", "", "path to the YAML configuration file")
	dataDir := fs.String("data", "", "directory holding the database")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *demoFlag == *starterFlag {
		return fmt.Errorf("choose one of \"seed --demo\" or \"seed --starter\": refusing to guess what to insert")
	}
	if *days < 1 || *days > 365 {
		return fmt.Errorf("days must be between 1 and 365")
	}

	cfg, err := config.Load(*configPath, config.Overrides{DataDir: *dataDir, Listen: *listen})
	if err != nil {
		return err
	}
	logger, _ := newLogger(cfg, os.Stdout)

	// Same preflight as serve: seed writes the database, so it needs the directory
	// just as much, and it must not do it as root either.
	if _, err := privdrop.Apply(privdrop.Options{
		DataDir: cfg.DataDir,
		DBPath:  cfg.DBPath,
		Logger:  logger,
	}); err != nil {
		return err
	}

	st, err := store.Open(cfg.DBPath, logger)
	if err != nil {
		return err
	}
	defer st.Close()
	st.SetRetention(cfg.Retention.Raw.D(), cfg.Retention.Hourly.D())

	if *starterFlag {
		n, err := demo.SeedStarter(context.Background(), st, config.DialAddr(cfg.Listen), nil)
		if err != nil {
			return err
		}
		fmt.Printf("seeded %d starter sensor(s)\n", n)
		fmt.Printf("database: %s\n", cfg.DBPath)
		return nil
	}

	res, err := demo.Seed(context.Background(), st, *days)
	if err != nil {
		return err
	}

	fmt.Printf("seeded %d new sensor(s), %d historical probes over %d day(s)\n",
		res.Sensors, res.Samples, *days)
	if res.Sites > 0 {
		fmt.Printf("created %d site(s) for them, so the map has something to draw\n", res.Sites)
	}
	fmt.Printf("database: %s\n", cfg.DBPath)
	fmt.Println("start the daemon and open the dashboard to see them")
	return nil
}
