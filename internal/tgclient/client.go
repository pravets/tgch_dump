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
		return prompt(ctx, "code: ")
	})
	if o.Login {
		if phone == "" {
			var err error
			if phone, err = prompt(ctx, "phone: "); err != nil {
				return nil, err
			}
		}
		pass := o.Password
		if pass == "" {
			var err error
			if pass, err = prompt(ctx, "2fa password (empty if none): "); err != nil {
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

// prompt reads a line from the shared stdin reader, aborting when ctx is
// cancelled. On cancellation the blocked ReadString goroutine is left as-is
// (stdin cannot be interrupted portably); the process is expected to exit or
// the login flow to stop, so the reader is not reused concurrently.
func prompt(ctx context.Context, label string) (string, error) {
	return promptFrom(ctx, label, stdin())
}

// promptFrom is prompt with an explicit buffered reader, used by tests.
func promptFrom(ctx context.Context, label string, r *bufio.Reader) (string, error) {
	fmt.Fprint(os.Stderr, label)
	type readResult struct {
		line string
		err  error
	}
	ch := make(chan readResult, 1)
	go func() {
		line, err := r.ReadString('\n')
		ch <- readResult{line: line, err: err}
	}()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case res := <-ch:
		if res.err != nil {
			return "", res.err
		}
		return strings.TrimSpace(res.line), nil
	}
}
