package cli

import (
	"encoding/hex"
	"errors"
	"flag"
	"os"
	"strings"

	"github.com/pravets/tgch_dump/internal/config"
)

type Config struct {
	Command     string
	Out         string
	SessionDir  string
	AppID       int
	AppHash     string
	Phone       string
	Password    string
	Media       bool
	Limit       int
	Rescan      int
	Interval    int // seconds between rescans in daemon
	Progress    string
	Channels    []string
	ProxyAddr   string
	ProxySecret string
}

var Commands = map[string]bool{"login": true, "dump": true, "daemon": true, "verify": true}

func Parse(args []string) (Config, error) {
	var cfg Config
	if len(args) == 0 {
		return cfg, errors.New("usage: tgch_dump <login|dump|daemon|verify> [flags] [channels...]")
	}
	cfg.Command = args[0]
	if !Commands[cfg.Command] {
		return cfg, errors.New("unknown command: " + cfg.Command)
	}

	cfgPath, err := scanConfigPath(args[1:])
	if err != nil {
		return cfg, err
	}
	scfg, err := config.Load(cfgPath)
	if err != nil {
		return cfg, err
	}

	fs := flag.NewFlagSet(cfg.Command, flag.ContinueOnError)
	fs.StringVar(&cfgPath, "config", cfgPath, "path to config file")
	fs.StringVar(&cfg.Out, "out", scfg.Out, "archive root directory")
	fs.StringVar(&cfg.SessionDir, "session", scfg.SessionDir, "session dir (default <out>/.session)")
	fs.IntVar(&cfg.AppID, "app-id", scfg.Telegram.APIID, "Telegram api_id")
	fs.StringVar(&cfg.AppHash, "app-hash", scfg.Telegram.APIHash, "Telegram api_hash")
	fs.StringVar(&cfg.Phone, "phone", scfg.Telegram.Phone, "phone (optional, asked interactively)")
	fs.StringVar(&cfg.Password, "password", "", "2FA password (optional)")
	fs.BoolVar(&cfg.Media, "media", scfg.MediaEnabled(), "download media files")
	fs.IntVar(&cfg.Limit, "limit", scfg.Dump.Limit, "max messages to fetch (0 = all)")
	fs.IntVar(&cfg.Rescan, "rescan", scfg.Dump.Rescan, "trailing messages re-checked for edits/deletes")
	fs.IntVar(&cfg.Interval, "interval", scfg.Dump.Interval, "daemon rescan interval in seconds")
	fs.StringVar(&cfg.Progress, "progress", scfg.Dump.Progress, "progress output mode")
	fs.StringVar(&cfg.ProxyAddr, "proxy", scfg.Proxy.Addr, "MTProto proxy address host:port")
	fs.StringVar(&cfg.ProxySecret, "proxy-secret", scfg.Proxy.Secret, "MTProto proxy secret (hex from tg://proxy link)")
	if err := fs.Parse(args[1:]); err != nil {
		return cfg, err
	}

	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if !set["app-id"] {
		if strings.TrimSpace(os.Getenv("TG_APP_ID")) != "" {
			cfg.AppID = envInt("TG_APP_ID")
		}
	}
	if !set["app-hash"] {
		if v := os.Getenv("TG_APP_HASH"); v != "" {
			cfg.AppHash = v
		}
	}
	if !set["phone"] {
		if v := os.Getenv("TG_PHONE"); v != "" {
			cfg.Phone = v
		}
	}
	if !set["password"] {
		if v := os.Getenv("TG_PASSWORD"); v != "" {
			cfg.Password = v
		}
	}

	if len(fs.Args()) > 0 {
		cfg.Channels = fs.Args()
	} else {
		cfg.Channels = scfg.Channels
	}
	for _, a := range cfg.Channels {
		if strings.HasPrefix(a, "-") {
			return cfg, errors.New("flags must precede channels: " + a)
		}
	}
	if cfg.Out == "" && cfg.Command != "login" {
		return cfg, errors.New("--out is required")
	}
	if cfg.SessionDir == "" && cfg.Out != "" {
		cfg.SessionDir = cfg.Out + "/.session"
	}
	if cfg.Command == "login" && cfg.SessionDir == "" {
		return cfg, errors.New("login requires --session or --out")
	}
	if cfg.Command != "login" && len(cfg.Channels) == 0 {
		return cfg, errors.New("at least one channel is required")
	}
	if cfg.Command != "verify" && (cfg.AppID == 0 || cfg.AppHash == "") {
		return cfg, errors.New("api_id/api_hash are required (--app-id/--app-hash or TG_APP_ID/TG_APP_HASH)")
	}
	cfg.ProxyAddr = strings.TrimSpace(cfg.ProxyAddr)
	cfg.ProxySecret = strings.TrimSpace(cfg.ProxySecret)
	if (cfg.ProxyAddr == "") != (cfg.ProxySecret == "") {
		return cfg, errors.New("--proxy and --proxy-secret must be set together")
	}
	if cfg.ProxySecret != "" {
		if _, err := hex.DecodeString(cfg.ProxySecret); err != nil {
			return cfg, errors.New("invalid --proxy-secret: must be valid hex (from tg://proxy link)")
		}
	}
	cfg.Progress = strings.ToLower(strings.TrimSpace(cfg.Progress))
	switch cfg.Progress {
	case "auto", "bar", "plain", "off":
	default:
		return cfg, errors.New("invalid --progress mode: " + cfg.Progress + " (allowed: auto|bar|plain|off)")
	}
	return cfg, nil
}

// scanConfigPath pre-scans args for --config / --config=... so the config file
// can be loaded before registering flag defaults.
func scanConfigPath(args []string) (string, error) {
	path := ""
	seen := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			break
		}
		switch {
		case a == "--config" || a == "-config":
			if i+1 >= len(args) {
				return "", errors.New("flag needs an argument: -config")
			}
			i++
			path = args[i]
			seen = true
		case strings.HasPrefix(a, "--config="):
			path = strings.TrimPrefix(a, "--config=")
			seen = true
		case strings.HasPrefix(a, "-config="):
			path = strings.TrimPrefix(a, "-config=")
			seen = true
		}
	}
	if seen && strings.TrimSpace(path) == "" {
		return "", errors.New("config path is empty")
	}
	return path, nil
}

func envInt(key string) int {
	v := strings.TrimSpace(os.Getenv(key))
	n := 0
	for _, r := range v {
		if r < '0' || r > '9' {
			return 0
		}
		n = n*10 + int(r-'0')
	}
	return n
}
