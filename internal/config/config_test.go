package config

import (
	"flag"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestRegisterFlags_Defaults(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	cfg := Config{}
	RegisterFlags(fs, &cfg)

	err := fs.Parse(nil)
	assert.NoError(t, err)
	assert.Equal(t, int64(300), cfg.StatsIntervalSeconds)
	assert.Equal(t, "", cfg.LocalCluster)
}

func TestRegisterFlags_ValuesParsed(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	cfg := Config{}
	RegisterFlags(fs, &cfg)

	err := fs.Parse([]string{"--statsinterval=42", "--local-cluster=alpha"})
	assert.NoError(t, err)
	assert.Equal(t, int64(42), cfg.StatsIntervalSeconds)
	assert.Equal(t, "alpha", cfg.LocalCluster)
}

func envMap(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoadEnv_Defaults(t *testing.T) {
	cfg := Config{}
	err := LoadEnv(envMap(nil), &cfg)
	assert.NoError(t, err)
	assert.Equal(t, time.Duration(0), cfg.GrpcMaxConnectionAge)
	assert.Equal(t, DefaultGrpcMaxConnectionAgeGrace, cfg.GrpcMaxConnectionAgeGrace)
}

func TestLoadEnv_ValuesParsed(t *testing.T) {
	cfg := Config{}
	err := LoadEnv(envMap(map[string]string{
		EnvGrpcMaxConnectionAge:      "30m",
		EnvGrpcMaxConnectionAgeGrace: "90s",
	}), &cfg)
	assert.NoError(t, err)
	assert.Equal(t, 30*time.Minute, cfg.GrpcMaxConnectionAge)
	assert.Equal(t, 90*time.Second, cfg.GrpcMaxConnectionAgeGrace)
}

func TestLoadEnv_Invalid(t *testing.T) {
	for _, tc := range []map[string]string{
		{EnvGrpcMaxConnectionAge: "30"},
		{EnvGrpcMaxConnectionAge: "-1m"},
		{EnvGrpcMaxConnectionAgeGrace: "soon"},
	} {
		cfg := Config{}
		assert.Error(t, LoadEnv(envMap(tc), &cfg), tc)
	}
}
