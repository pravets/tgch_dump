package tgclient

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strings"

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
	if err := os.MkdirAll(o.SessionDir, 0o700); err != nil {
		return nil, err
	}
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
		pass := o.Password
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

func prompt(label string) (string, error) {
	fmt.Fprint(os.Stderr, label)
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(line), nil
}
