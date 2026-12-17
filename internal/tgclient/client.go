package tgclient

import (
	"bufio"
	"context"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/gotd/td/telegram"
	"golang.org/x/term"
	"github.com/gotd/td/telegram/auth"
	"github.com/gotd/td/telegram/dcs"
	"github.com/gotd/td/telegram/user"
	"github.com/gotd/td/tg"
)

type Options struct {
	AppID       int
	AppHash     string
	SessionDir  string
	Phone       string
	Password    string
	Login       bool
	Handler     telegram.UpdateHandler
	ProxyAddr   string
	ProxySecret string
}

// buildTelegramOptions constructs telegram.Options for Open. When an MTProto
// proxy is configured it wires a dcs.MTProxy resolver; construction does not
// dial the network.
func buildTelegramOptions(o Options) (telegram.Options, error) {
	var opts telegram.Options
	if o.ProxyAddr == "" && o.ProxySecret == "" {
		return opts, nil
	}
	if o.ProxyAddr == "" {
		return opts, fmt.Errorf("proxy addr is required when proxy secret is set")
	}
	if o.ProxySecret == "" {
		return opts, fmt.Errorf("proxy secret is required when proxy addr is set")
	}
	secret, err := hex.DecodeString(o.ProxySecret)
	if err != nil {
		return opts, fmt.Errorf("parse proxy secret: %w", err)
	}
	resolver, err := dcs.MTProxy(o.ProxyAddr, secret, dcs.MTProxyOptions{})
	if err != nil {
		return opts, fmt.Errorf("create MTProxy resolver: %w", err)
	}
	opts.Resolver = resolver
	return opts, nil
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
	topts, err := buildTelegramOptions(o)
	if err != nil {
		return nil, err
	}
	uopts := user.Options{
		Dir:     o.SessionDir,
		Handler: o.Handler,
		Client:  topts,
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
			if pass, err = promptSecret(ctx, "2fa password (empty if none): "); err != nil {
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

// promptSecret reads a secret without echoing it when stdin is a terminal.
// In non-TTY mode (pipes, CI, tests) it falls back to the shared line reader
// so the input can still be piped.
func promptSecret(ctx context.Context, label string) (string, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return promptFrom(ctx, label, stdin())
	}
	fmt.Fprint(os.Stderr, label)
	type readResult struct {
		line string
		err  error
	}
	ch := make(chan readResult, 1)
	go func() {
		b, err := term.ReadPassword(fd)
		ch <- readResult{line: string(b), err: err}
	}()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case res := <-ch:
		fmt.Fprintln(os.Stderr)
		if res.err != nil {
			return "", res.err
		}
		return res.line, nil
	}
}
