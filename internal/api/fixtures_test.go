package api

import (
	"context"

	"github.com/j000k3r/probeglass/internal/config"
	"github.com/j000k3r/probeglass/internal/demo"
)

// createExampleSensors lays out the starter set the way the setup screen used to
// on a fresh installation: many tests want a few sensors with a past to hang
// their requests on. An installation configured from a file is left alone.
func (s *Server) createExampleSensors(ctx context.Context, dialAddr string) (int, error) {
	if len(s.cfg.Sensors) > 0 {
		return 0, nil
	}
	return demo.SeedStarter(ctx, s.store, dialAddr, s.sched.Reconcile)
}

// exampleDialAddr is where the starter set is told to reach this daemon.
func exampleDialAddr(cfg *config.Config) string {
	return config.DialAddr(cfg.Listen)
}

// exampleSiteNames is the places the starter set stands on.
func exampleSiteNames(dialAddr string) []string {
	return demo.StarterSiteNames(dialAddr)
}
