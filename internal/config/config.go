package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

type Telegram struct {
	APIID   int    `yaml:"api_id"`
	APIHash string `yaml:"api_hash"`
	Phone   string `yaml:"phone"`
}

type Dump struct {
	Media    *bool  `yaml:"media"`
	Limit    int    `yaml:"limit"`
	Rescan   int    `yaml:"rescan"`
	Interval int    `yaml:"interval"`
	Progress string `yaml:"progress"`
}

type Proxy struct {
	Addr   string `yaml:"addr"`
	Secret string `yaml:"secret"`
}

type Config struct {
	Telegram   Telegram `yaml:"telegram"`
	SessionDir string   `yaml:"session_dir"`
	Out        string   `yaml:"out"`
	Channels   []string `yaml:"channels"`
	Dump       Dump     `yaml:"dump"`
	Proxy      Proxy    `yaml:"proxy"`
}

func Default() Config {
	t := true
	c := Config{Dump: Dump{Media: &t, Rescan: 100, Interval: 600, Progress: "auto"}}
	return c
}

func (c Config) MediaEnabled() bool {
	if c.Dump.Media == nil {
		return true
	}
	return *c.Dump.Media
}

func DefaultPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "tgch_dump", "config.yaml"), nil
}

// Load reads the YAML config at path. Empty path means the OS default path;
// a missing default file is not an error. Fields missing from the file keep
// Default() values.
func Load(path string) (Config, error) {
	c := Default()
	explicit := path != ""
	if !explicit {
		p, err := DefaultPath()
		if err != nil {
			return c, nil
		}
		path = p
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) && !explicit {
		return c, nil
	}
	if err != nil {
		return c, fmt.Errorf("read config %s: %w", path, err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		if errors.Is(err, io.EOF) {
			return c, nil
		}
		return c, fmt.Errorf("parse config %s: %w", path, err)
	}
	return c, nil
}
