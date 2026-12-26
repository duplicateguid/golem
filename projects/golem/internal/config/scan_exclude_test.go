package config

import (
	"bytes"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/log"
	"github.com/spf13/viper"

	"udit.ca/golem/internal/layout"
)

func seeded() []ScanExclude {
	var excludes []ScanExclude
	for _, path := range DefaultScanExcludes() {
		excludes = append(excludes, ScanExclude{Path: path, Seeded: true})
	}
	return excludes
}

func captureWarnings(t *testing.T) *bytes.Buffer {
	t.Helper()
	var out bytes.Buffer
	level := log.GetLevel()
	log.SetOutput(&out)
	// The level `gol build` sets without --verbose.
	log.SetLevel(log.ErrorLevel)
	t.Cleanup(func() {
		log.SetOutput(os.Stderr)
		log.SetLevel(level)
	})
	return &out
}

func TestScanExcludes(t *testing.T) {
	const notAList = "is not a list"
	tests := []struct {
		name, content string
		want          []ScanExclude
		// warnings are texts the log must hold; it must be empty without any.
		warnings []string
	}{
		{"no key", "auto-update: false\n", seeded(), nil},
		{"section without the key", "scan:\n  other: 1\n", seeded(), nil},
		{"edited list replaces the seed", "scan:\n  exclude: [.git, ./vendor/old/]\n",
			[]ScanExclude{{Path: ".git", Seeded: true}, {Path: "vendor/old"}}, nil},
		{"seeded path with stray slashes", "scan:\n  exclude: [./artifacts/logs/]\n",
			[]ScanExclude{{Path: "artifacts/logs", Seeded: true}}, nil},
		{"case of a name is kept", "scan:\n  exclude: [Vendor]\n", []ScanExclude{{Path: "Vendor"}}, nil},
		{"empty list", "scan:\n  exclude: []\n", nil, nil},
		{"invalid entries beside a valid one", "scan:\n  exclude: ['../other', vendor, 'logs/*', 2024]\n",
			[]ScanExclude{{Path: "vendor"}}, []string{"../other", "logs/*", "2024 is not text"}},
		{"text", "scan:\n  exclude: vendor old\n", seeded(), []string{notAList}},
		{"map", "scan:\n  exclude: {vendor: true}\n", seeded(), []string{notAList}},
		{"no value", "scan:\n  exclude:\n", seeded(), []string{notAList}},
		{"section is text", "scan: vendor\n", seeded(), []string{notAList}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			writeRaw(t, dir, tt.content, 0o600)
			loadDir(t, dir)
			logged := captureWarnings(t)

			if got := ScanExcludes(); !slices.Equal(got, tt.want) {
				t.Errorf("ScanExcludes() = %+v, want %+v", got, tt.want)
			}
			for _, want := range tt.warnings {
				if !strings.Contains(logged.String(), want) {
					t.Errorf("log misses %q:\n%s", want, logged)
				}
			}
			if len(tt.warnings) == 0 && logged.Len() > 0 {
				t.Errorf("unexpected warning:\n%s", logged)
			}
		})
	}
}

func TestScanExcludes_ConfigNotLoaded(t *testing.T) {
	resetViper()
	logged := captureWarnings(t)
	if got := ScanExcludes(); !slices.Equal(got, seeded()) || logged.Len() > 0 {
		t.Errorf("ScanExcludes() = %+v, log %q, want the seed and no warning", got, logged)
	}
}

func TestScanExcludes_Written(t *testing.T) {
	tests := []struct {
		name string
		// content is the file before the write; there is none when empty.
		content string
		write   func() error
		want    []string
	}{
		{"new file", "", EnsureConfigFile, DefaultScanExcludes()},
		{"file without the key", "auto-update: false\n", addRemote, DefaultScanExcludes()},
		{"edited list", "scan:\n  exclude: [vendor/, ../bad, .git]\n", addRemote, []string{"vendor/", "../bad", ".git"}},
		{"emptied list", "scan:\n  exclude: []\n", addRemote, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if tt.content != "" {
				writeRaw(t, dir, tt.content, 0o600)
			}
			loadDir(t, dir)
			if err := tt.write(); err != nil {
				t.Fatal(err)
			}

			file := viper.New()
			file.SetConfigFile(ConfigFilePath())
			if err := file.ReadInConfig(); err != nil {
				t.Fatal(err)
			}
			if !file.InConfig(layout.ScanExcludeKey) {
				t.Fatalf("the file has no %s:\n%s", layout.ScanExcludeKey, readRaw(t, ConfigFilePath()))
			}
			if got := file.GetStringSlice(layout.ScanExcludeKey); !slices.Equal(got, tt.want) {
				t.Errorf("%s in the file = %q, want %q", layout.ScanExcludeKey, got, tt.want)
			}
		})
	}
}
