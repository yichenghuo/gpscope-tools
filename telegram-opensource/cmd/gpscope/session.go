package main

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gofrs/flock"
	"github.com/gotd/td/session"
	gotd "github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/auth"
	"github.com/gotd/td/tg"
	"golang.org/x/term"

	"gpscope/internal/crawl"
	"gpscope/internal/discovery"
	"gpscope/internal/storage"
	"gpscope/internal/telegram"
)

const sessionDir = ".gpscope"

func collect(ctx context.Context, store *storage.Store, opts options, seeds []discovery.Link) error {
	id, err := strconv.ParseInt(os.Getenv("TELEGRAM_API_ID"), 10, 32)
	hash := os.Getenv("TELEGRAM_API_HASH")
	if _, hexErr := hex.DecodeString(hash); err != nil || id <= 0 || len(hash) != 32 || hexErr != nil {
		return errors.New("set TELEGRAM_API_ID and TELEGRAM_API_HASH for a Telegram application")
	}
	if err := os.MkdirAll(sessionDir, 0700); err != nil {
		return errors.New("cannot create private session directory")
	}
	lock := flock.New(filepath.Join(sessionDir, "session.lock"))
	if ok, err := lock.TryLock(); err != nil || !ok {
		return errors.New("cannot lock session, check permissions and other running instances")
	}
	defer lock.Unlock()
	client := gotd.NewClient(int(id), hash, gotd.Options{
		SessionStorage: &session.FileStorage{Path: filepath.Join(sessionDir, "session.json")},
		NoUpdates:      true,
	})
	var result crawl.Result
	action := "Telegram connection or sign-in failed"
	err = client.Run(ctx, func(ctx context.Context) error {
		flow := auth.NewFlow(prompts{}, auth.SendCodeOptions{})
		if err := client.Auth().IfNecessary(ctx, flow); err != nil {
			return err
		}
		self, err := client.Self(ctx)
		if err != nil {
			return err
		}
		action = "cannot prepare archive"
		if err := store.Start(ctx, self.ID, seeds, opts.rescan); err != nil {
			return err
		}
		action = "crawl stopped, check connectivity and archive before resuming"
		opts.OnWait = func(d time.Duration) {
			fmt.Fprintf(os.Stderr, "Telegram rate limit, waiting %s.\n", d)
		}
		fmt.Fprintln(os.Stderr, "Crawling public history. Use gpscope status to check progress.")
		result, err = crawl.Run(ctx, telegram.New(client.API(), opts.raw, opts.interval), store, opts.Options)
		return err
	})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return safeError(action, err)
	}
	fmt.Printf("steps=%d exhausted=%t\n", result.Steps, result.Exhausted)
	return nil
}

var errTerminal = errors.New("first sign-in requires an interactive terminal and an existing user account")

type prompts struct{}

func hidden(prompt string) (string, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return "", errTerminal
	}
	fmt.Fprint(os.Stderr, prompt+" (hidden) > ")
	value, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	return string(value), err
}

func (prompts) Phone(context.Context) (string, error) {
	phone, err := hidden("Phone number with country code")
	return strings.TrimSpace(phone), err
}

func (prompts) Code(context.Context, *tg.AuthSentCode) (string, error) {
	code, err := hidden("Login code")
	return strings.TrimSpace(code), err
}

func (prompts) Password(context.Context) (string, error) {
	return hidden("Two-step verification password")
}

func (prompts) AcceptTermsOfService(context.Context, tg.HelpTermsOfService) error {
	return errTerminal
}

func (prompts) SignUp(context.Context) (auth.UserInfo, error) {
	return auth.UserInfo{}, errTerminal
}
