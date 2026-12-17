package tgclient

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gotd/td/telegram"
)

func TestOpenRequiresSessionDir(t *testing.T) {
	_, err := Open(context.Background(), Options{AppID: 1, AppHash: "hash"})
	if err == nil {
		t.Fatal("expected error for empty session dir")
	}
	if !strings.Contains(err.Error(), "session dir is required") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestOpenRequiresAPI(t *testing.T) {
	if _, err := Open(context.Background(), Options{SessionDir: t.TempDir()}); err == nil {
		t.Fatal("expected error for missing api_id/api_hash")
	}
	if _, err := Open(context.Background(), Options{AppID: 1, SessionDir: t.TempDir()}); err == nil {
		t.Fatal("expected error for missing api_hash")
	}
}

func TestBuildTelegramOptionsNoProxy(t *testing.T) {
	opts, err := buildTelegramOptions(Options{})
	if err != nil {
		t.Fatal(err)
	}
	if opts.Resolver != nil {
		t.Fatalf("unexpected resolver without proxy: %T", opts.Resolver)
	}
	if !reflect.DeepEqual(opts, telegram.Options{}) {
		t.Fatalf("expected zero telegram.Options, got %+v", opts)
	}
}

func TestBuildTelegramOptionsProxyValid(t *testing.T) {
	for _, secret := range []string{
		"00112233445566778899aabbccddeeff",
		"dd00112233445566778899aabbccddeeff",
		"ee00112233445566778899aabbccddeeff",
		"ee00112233445566778899aabbccddeeff6578616d706c652e636f6d",
	} {
		opts, err := buildTelegramOptions(Options{ProxyAddr: "proxy.example.com:443", ProxySecret: secret})
		if err != nil {
			t.Fatalf("secret %q: %v", secret, err)
		}
		if opts.Resolver == nil {
			t.Fatalf("secret %q: expected non-nil resolver", secret)
		}
	}
}

func TestBuildTelegramOptionsProxyErrors(t *testing.T) {
	if _, err := buildTelegramOptions(Options{ProxyAddr: "proxy.example.com:443", ProxySecret: "zzzz"}); err == nil {
		t.Fatal("expected error for invalid secret hex")
	}
	if _, err := buildTelegramOptions(Options{ProxyAddr: "proxy.example.com:443"}); err == nil {
		t.Fatal("expected error for addr without secret")
	}
	if _, err := buildTelegramOptions(Options{ProxySecret: "dd00112233445566778899aabbccddeeff"}); err == nil {
		t.Fatal("expected error for secret without addr")
	}
}

func TestPromptKeepsBufferedPipedInput(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, err := w.WriteString("alice\nbob\n"); err != nil {
		t.Fatal(err)
	}
	w.Close()

	oldStdin := os.Stdin
	os.Stdin = r
	defer func() {
		os.Stdin = oldStdin
		stdinOnce = sync.Once{}
		stdinReader = nil
	}()
	stdinOnce = sync.Once{}
	stdinReader = nil

	first, err := prompt(context.Background(), "user: ")
	if err != nil {
		t.Fatal(err)
	}
	second, err := prompt(context.Background(), "password: ")
	if err != nil {
		t.Fatalf("second prompt lost buffered input: %v", err)
	}
	if first != "alice" || second != "bob" {
		t.Fatalf("first=%q second=%q", first, second)
	}
}

type gateReader struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (g *gateReader) Read(p []byte) (int, error) {
	g.once.Do(func() { close(g.started) })
	<-g.release
	return 0, io.EOF
}

func TestPromptContextCancel(t *testing.T) {
	g := &gateReader{started: make(chan struct{}), release: make(chan struct{})}
	defer close(g.release)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	type result struct {
		line string
		err  error
	}
	done := make(chan result, 1)
	go func() {
		line, err := promptFrom(ctx, "", bufio.NewReader(g))
		done <- result{line, err}
	}()

	select {
	case <-g.started:
	case <-time.After(2 * time.Second):
		t.Fatal("prompt did not start reading")
	}
	cancel()

	select {
	case res := <-done:
		if !errors.Is(res.err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", res.err)
		}
		if res.line != "" {
			t.Fatalf("line = %q, want empty", res.line)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("prompt did not return promptly after ctx cancellation")
	}
}
