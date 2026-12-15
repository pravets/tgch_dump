package tgclient

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/auth"
	"github.com/gotd/td/telegram/user"
	"github.com/gotd/td/tg"
)

type Options struct {
	AppID      int
	AppHash    string
	SessionDir string
	Phone      string
	Password   string
	Login      bool
	Handler    telegram.UpdateHandler
}

func telegramClientOptions() telegram.Options {
	return telegram.Options{}
}

func Open(ctx context.Context, o Options) (*user.User, error) {
	if o.AppID == 0 || o.AppHash == "" {
		return nil, fmt.Errorf("api_id and api_hash are required")
	}
	if o.SessionDir == "" {
		return nil, fmt.Errorf("session dir is required (--session or --out)")
	}
	if err := os.MkdirAll(o.SessionDir, 0o700); err != nil {
		return nil, err
	}
	_ = os.Chmod(o.SessionDir, 0o700)
	phone := o.Phone
	if phone == "" {
		phone = os.Getenv("TG_PHONE")
	}
	uopts := user.Options{
		Dir:     o.SessionDir,
		Handler: o.Handler,
		Client:  telegramClientOptions(),
	}
	var codeFn auth.CodeAuthenticator = auth.CodeAuthenticatorFunc(func(ctx context.Context, sentCode *tg.AuthSentCode) (string, error) {
		return prompt("code: ")
	})
	if o.Login {
		if phone == "" {
			var err error
			if phone, err = prompt("phone: "); err != nil {
				return nil, err
			}
		}
		pass := o.Password
		if pass == "" {
			var err error
			if pass, err = prompt("2fa password (empty if none): "); err != nil {
				return nil, err
			}
		}
		uopts.Auth = user.Phone(auth.Constant(phone, pass, codeFn), auth.SendCodeOptions{})
	}
	u, err := user.New(o.AppID, o.AppHash, uopts)
	if err != nil {
		return nil, err
	}
	if err := u.Start(ctx); err != nil {
		return nil, err
	}
	return u, nil
}

// stdin is a single shared buffered reader so successive prompts do not
// discard input already buffered from a pipe.
var (
	stdinOnce   sync.Once
	stdinReader *bufio.Reader
)

func stdin() *bufio.Reader {
	stdinOnce.Do(func() { stdinReader = bufio.NewReader(os.Stdin) })
	return stdinReader
}

func prompt(label string) (string, error) {
	fmt.Fprint(os.Stderr, label)
	line, err := stdin().ReadString('\n')
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(line), nil
}
