package cli

import (
	"errors"
	"flag"
	"os"
	"strings"
)

type Config struct {
	Command    string
	Out        string
	SessionDir string
	AppID      int
	AppHash    string
	Phone      string
	Password   string
	Media      bool
	Limit      int
	Rescan     int
	Interval   int // seconds between rescans in daemon
	Channels   []string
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
	fs := flag.NewFlagSet(cfg.Command, flag.ContinueOnError)
	fs.StringVar(&cfg.Out, "out", "", "archive root directory")
	fs.StringVar(&cfg.SessionDir, "session", "", "session dir (default <out>/.session)")
	fs.IntVar(&cfg.AppID, "app-id", envInt("TG_APP_ID"), "Telegram api_id")
	fs.StringVar(&cfg.AppHash, "app-hash", os.Getenv("TG_APP_HASH"), "Telegram api_hash")
	fs.StringVar(&cfg.Phone, "phone", os.Getenv("TG_PHONE"), "phone (optional, asked interactively)")
	fs.StringVar(&cfg.Password, "password", os.Getenv("TG_PASSWORD"), "2FA password (optional)")
	fs.BoolVar(&cfg.Media, "media", true, "download media files")
	fs.IntVar(&cfg.Limit, "limit", 0, "max messages to fetch (0 = all)")
	fs.IntVar(&cfg.Rescan, "rescan", 100, "trailing messages re-checked for edits/deletes")
	fs.IntVar(&cfg.Interval, "interval", 600, "daemon rescan interval in seconds")
	if err := fs.Parse(args[1:]); err != nil {
		return cfg, err
	}
	cfg.Channels = fs.Args()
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
	return cfg, nil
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
