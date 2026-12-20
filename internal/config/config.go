package config

import (
	"flag"
	"fmt"
	"os"
	"time"
)

const (
	// EnvGrpcMaxConnectionAge sets grpc keepalive.ServerParameters.MaxConnectionAge
	// as a Go duration (e.g. "30m"). Unset or "0" keeps connections forever.
	EnvGrpcMaxConnectionAge = "XDS_GRPC_MAX_CONNECTION_AGE"
	// EnvGrpcMaxConnectionAgeGrace sets grpc keepalive.ServerParameters.MaxConnectionAgeGrace
	// as a Go duration. Only used when EnvGrpcMaxConnectionAge is set.
	EnvGrpcMaxConnectionAgeGrace = "XDS_GRPC_MAX_CONNECTION_AGE_GRACE"

	// DefaultGrpcMaxConnectionAgeGrace must be finite: an ADS stream never ends
	// on its own, so with an infinite grace a client would never move to
	// another xDS replica.
	DefaultGrpcMaxConnectionAgeGrace = time.Minute
)

// Config carries runtime knobs parsed from CLI flags. New flags should be
// added here and surfaced via ParseFlags so DI can consume a single value.
type Config struct {
	// StatsIntervalSeconds is the load-reporting service stats update interval.
	StatsIntervalSeconds int64

	// LocalCluster, when non-empty, names the xdstp authority this server is
	// authoritative for. Resources are then emitted twice: once under their
	// bare local names (for `xds:///foo` URLs) and once under
	// `xdstp://<LocalCluster>/<type>/foo` (for `xds://<LocalCluster>/foo`
	// URLs). Leave empty to disable xdstp emission and preserve local-only
	// behavior.
	LocalCluster string

	// GrpcMaxConnectionAge closes client connections after this age so that
	// clients spread again across xDS replicas. Zero disables it.
	GrpcMaxConnectionAge time.Duration
	// GrpcMaxConnectionAgeGrace is how long open streams get to finish after
	// GrpcMaxConnectionAge before the connection is forcibly closed.
	GrpcMaxConnectionAgeGrace time.Duration
}

// ParseFlags registers the server's CLI flags on flag.CommandLine, parses
// os.Args, then reads environment variables. Tests should construct Config
// directly instead of calling this.
func ParseFlags() (Config, error) {
	cfg := Config{}
	RegisterFlags(flag.CommandLine, &cfg)
	flag.Parse()
	if err := LoadEnv(os.Getenv, &cfg); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// RegisterFlags binds Config fields onto the given FlagSet without parsing.
// Splitting this out from ParseFlags lets tests register against a private
// FlagSet to avoid global-state interference.
func RegisterFlags(fs *flag.FlagSet, cfg *Config) {
	fs.Int64Var(&cfg.StatsIntervalSeconds, "statsinterval", 300, "stats update interval in seconds")
	fs.StringVar(&cfg.LocalCluster, "local-cluster", "", "xdstp authority this server is authoritative for; when set, resources are also emitted under xdstp://<name>/...")
}

// LoadEnv fills the Config fields that are configured by environment
// variables. getenv is os.Getenv outside of tests.
func LoadEnv(getenv func(string) string, cfg *Config) error {
	age, err := parseDurationEnv(getenv, EnvGrpcMaxConnectionAge, 0)
	if err != nil {
		return err
	}
	grace, err := parseDurationEnv(getenv, EnvGrpcMaxConnectionAgeGrace, DefaultGrpcMaxConnectionAgeGrace)
	if err != nil {
		return err
	}
	cfg.GrpcMaxConnectionAge = age
	cfg.GrpcMaxConnectionAgeGrace = grace
	return nil
}

func parseDurationEnv(getenv func(string) string, key string, def time.Duration) (time.Duration, error) {
	raw := getenv(key)
	if raw == "" {
		return def, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("invalid %s=%q: %w", key, raw, err)
	}
	if d < 0 {
		return 0, fmt.Errorf("invalid %s=%q: must not be negative", key, raw)
	}
	return d, nil
}
