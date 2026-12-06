// Package main is used for the gh-actions-manager daemon.
package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Config represents the Github Actions Manager configuration.
type Config struct {
	Defaults struct {
		Architecture string `yaml:"architecture"`
		CPU          int    `yaml:"cpu"`
		Memory       string `yaml:"memory"`
		Disk         string `yaml:"disk"`
		Image        string `yaml:"image"`
	} `yaml:"defaults"`

	Daemon struct {
		Listen string `yaml:"listen"`
	} `yaml:"daemon"`

	Incus struct {
		Client struct {
			Certificate string `yaml:"certificate"`
			Key         string `yaml:"key"`
		} `yaml:"client"`

		Project string `yaml:"project"`

		Server struct {
			URL         string `yaml:"url"`
			Certificate string `yaml:"certificate"`
		} `yaml:"server"`
	} `yaml:"incus"`

	Github struct {
		Agent struct {
			Version string `yaml:"version"`
		} `yaml:"agent"`

		Token string `yaml:"token"`

		Webhook struct {
			Key string `yaml:"key"`
		} `yaml:"webhook"`
	} `yaml:"github"`
}

var config *Config

var versionPattern = regexp.MustCompile(`^[0-9]+\\.[0-9]+\\.[0-9]+// Package main is used for the gh-actions-manager daemon.
package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Config represents the Github Actions Manager configuration.
type Config struct {
	Defaults struct {
		Architecture string `yaml:"architecture"`
		CPU          int    `yaml:"cpu"`
		Memory       string `yaml:"memory"`
		Disk         string `yaml:"disk"`
		Image        string `yaml:"image"`
	} `yaml:"defaults"`

	Daemon struct {
		Listen string `yaml:"listen"`
	} `yaml:"daemon"`

	Incus struct {
		Client struct {
			Certificate string `yaml:"certificate"`
			Key         string `yaml:"key"`
		} `yaml:"client"`

		Project string `yaml:"project"`

		Server struct {
			URL         string `yaml:"url"`
			Certificate string `yaml:"certificate"`
		} `yaml:"server"`
	} `yaml:"incus"`

	Github struct {
		Agent struct {
			Version string `yaml:"version"`
		} `yaml:"agent"`

		Token string `yaml:"token"`

		Webhook struct {
			Key string `yaml:"key"`
		} `yaml:"webhook"`
	} `yaml:"github"`
}

)
var imageAliasPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,127}// Package main is used for the gh-actions-manager daemon.
package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Config represents the Github Actions Manager configuration.
type Config struct {
	Defaults struct {
		Architecture string `yaml:"architecture"`
		CPU          int    `yaml:"cpu"`
		Memory       string `yaml:"memory"`
		Disk         string `yaml:"disk"`
		Image        string `yaml:"image"`
	} `yaml:"defaults"`

	Daemon struct {
		Listen string `yaml:"listen"`
	} `yaml:"daemon"`

	Incus struct {
		Client struct {
			Certificate string `yaml:"certificate"`
			Key         string `yaml:"key"`
		} `yaml:"client"`

		Project string `yaml:"project"`

		Server struct {
			URL         string `yaml:"url"`
			Certificate string `yaml:"certificate"`
		} `yaml:"server"`
	} `yaml:"incus"`

	Github struct {
		Agent struct {
			Version string `yaml:"version"`
		} `yaml:"agent"`

		Token string `yaml:"token"`

		Webhook struct {
			Key string `yaml:"key"`
		} `yaml:"webhook"`
	} `yaml:"github"`
}

)

func loadConfig(data []byte) (*Config, error) {
	cfg := &Config{}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(cfg); err != nil {
		return nil, fmt.Errorf("decode configuration: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, errors.New("configuration must contain exactly one YAML document")
		}
		return nil, fmt.Errorf("decode trailing configuration data: %w", err)
	}
	if err := validateConfig(cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

func validateConfig(cfg *Config) error {
	if cfg == nil {
		return errors.New("configuration is required")
	}
	if cfg.Daemon.Listen == "" {
		return errors.New("daemon.listen is required")
	}
	if cfg.Defaults.Architecture != "amd64" && cfg.Defaults.Architecture != "arm64" {
		return errors.New("defaults.architecture must be amd64 or arm64")
	}
	if cfg.Defaults.CPU < 1 || cfg.Defaults.CPU > 64 {
		return errors.New("defaults.cpu must be between 1 and 64")
	}
	if cfg.Defaults.Memory == "" || cfg.Defaults.Disk == "" || cfg.Defaults.Image == "" ||
		!resourcePattern.MatchString(cfg.Defaults.Memory) || !resourcePattern.MatchString(cfg.Defaults.Disk) {
		return errors.New("defaults.memory and defaults.disk must be valid Incus sizes, and defaults.image is required")
	}
	if !imageAliasPattern.MatchString(cfg.Defaults.Image) || strings.Contains(cfg.Defaults.Image, "..") || strings.HasPrefix(cfg.Defaults.Image, "/") {
		return errors.New("defaults.image must be a safe image alias")
	}
	if cfg.Incus.Server.URL == "" || cfg.Incus.Project == "" ||
		cfg.Incus.Client.Certificate == "" || cfg.Incus.Client.Key == "" ||
		cfg.Incus.Server.Certificate == "" {
		return errors.New("Incus mTLS server, project, client certificate/key and server certificate are required")
	}
	if strings.TrimSpace(cfg.Github.Token) == "" || strings.TrimSpace(cfg.Github.Webhook.Key) == "" {
		return errors.New("GitHub API token and webhook secret are required")
	}
	if !versionPattern.MatchString(cfg.Github.Agent.Version) {
		return errors.New("github.agent.version must be a numeric x.y.z release")
	}
	return nil
}

func main() {
	if len(os.Args) != 2 {
		slog.Error("usage: gh-actions-manager <config.yml>")
		os.Exit(2)
	}
	data, err := os.ReadFile(os.Args[1])
	if err != nil {
		slog.Error("failed to read the configuration", "err", err)
		os.Exit(1)
	}
	config, err = loadConfig(data)
	if err != nil {
		slog.Error("invalid configuration", "err", err)
		os.Exit(1)
	}

	if err = ghConnect(); err != nil {
		slog.Error("failed to connect to GitHub", "err", err)
		os.Exit(1)
	}
	if err = incusConnect(); err != nil {
		slog.Error("failed to connect to Incus", "err", err)
		os.Exit(1)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", ghHandle)
	server := &http.Server{
		Addr:              config.Daemon.Listen,
		Handler:           mux,
		ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	if err = server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		slog.Error("failed to start server", "err", err)
		os.Exit(1)
	}
}
