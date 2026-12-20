package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/gotd/td/tgerr"
	"github.com/jackc/pgx/v5/pgconn"

	"gpscope/internal/crawl"
	"gpscope/internal/discovery"
	"gpscope/internal/storage"
)

const usage = `gpscope init       Create the PostgreSQL archive
gpscope crawl      Start or resume a public-link traversal
gpscope status     Show aggregate archive and queue counts

Set DATABASE_URL for all commands. Crawl also uses TELEGRAM_API_ID and
TELEGRAM_API_HASH. Run gpscope crawl -h for options.`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:])
	stop()
	if errors.Is(err, context.Canceled) {
		fmt.Fprintln(os.Stderr, "Interrupted. Run gpscope crawl to resume.")
		os.Exit(130)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

type options struct {
	crawl.Options
	seedFile    string
	interval    time.Duration
	raw, rescan bool
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Println(usage)
		return nil
	}
	var opts options
	var seeds []discovery.Link
	switch args[0] {
	case "init", "status":
		if len(args) != 1 {
			return errors.New(usage)
		}
	case "crawl":
		flags := flag.NewFlagSet("gpscope crawl", flag.ContinueOnError)
		flags.StringVar(&opts.seedFile, "seeds", "", "file with one verified public seed per line (optional on resume)")
		flags.IntVar(&opts.PageSize, "page-size", 100, "messages per page (1-100)")
		flags.DurationVar(&opts.interval, "interval", 2*time.Second, "positive delay between discovery requests")
		flags.IntVar(&opts.MaxSteps, "max-steps", 0, "maximum queue steps this run (0 until exhausted)")
		flags.BoolVar(&opts.rescan, "rescan", false, "also revisit completed peers from the newest page")
		flags.BoolVar(&opts.raw, "raw-tl", false, "retain sensitive per-message Telegram TL payloads")
		if err := flags.Parse(args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return errors.New("invalid flags")
		}
		if flags.NArg() != 0 || opts.PageSize < 1 || opts.PageSize > 100 || opts.interval <= 0 || opts.MaxSteps < 0 {
			return errors.New("invalid crawl arguments, see gpscope crawl -h")
		}
		if opts.seedFile != "" {
			var err error
			seeds, err = readSeeds(opts.seedFile)
			if err != nil {
				return err
			}
		}
	default:
		return errors.New(usage)
	}

	dsn := os.Getenv("DATABASE_URL")
	if strings.TrimSpace(dsn) == "" {
		return errors.New("set DATABASE_URL to a dedicated PostgreSQL database")
	}
	store, err := storage.Open(ctx, dsn, args[0] != "status")
	if err != nil {
		return safeError("cannot open archive, check DATABASE_URL", err)
	}
	defer store.Close()
	switch args[0] {
	case "init":
		if err := store.Init(ctx); err != nil {
			return safeError("cannot initialize archive", err)
		}
		fmt.Println("Archive ready.")
	case "status":
		c, err := store.Counts(ctx)
		if err != nil {
			return safeError("cannot read archive", err)
		}
		fmt.Printf("seeds=%d links_pending=%d links_skipped=%d peers_pending=%d peers_done=%d peers_unavailable=%d messages=%d versions=%d\n",
			c.Seeds, c.PendingLinks, c.SkippedLinks, c.PendingPeers, c.DonePeers, c.UnavailablePeers, c.Messages, c.Versions)
	case "crawl":
		if _, err := store.RemainingPause(ctx); err != nil {
			return safeError("cannot read crawl state", err)
		}
		if len(seeds) == 0 && !opts.rescan {
			job, err := store.Next(ctx)
			if err != nil {
				return safeError("cannot read pending jobs", err)
			}
			if job == nil {
				fmt.Println("No pending jobs. Supply verified seeds with -seeds or revisit completed peers with -rescan.")
				return nil
			}
		}
		return collect(ctx, store, opts, seeds)
	}
	return nil
}

func readSeeds(path string) ([]discovery.Link, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New("cannot open seed file")
	}
	defer f.Close()
	var seeds []discovery.Link
	scanner := bufio.NewScanner(f)
	for n := 1; scanner.Scan(); n++ {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		seed, err := discovery.ParseSeed(line)
		if err != nil {
			return nil, fmt.Errorf("invalid seed on line %d", n)
		}
		seeds = append(seeds, seed)
	}
	if scanner.Err() != nil || len(seeds) == 0 {
		return nil, errors.New("cannot read seed file or no seeds found")
	}
	return seeds, nil
}

// Database and RPC error strings may include connection details or user input.
// Return only diagnostics that do not depend on message content or credentials.
func safeError(action string, err error) error {
	var pg *pgconn.PgError
	switch {
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, storage.ErrInUse):
		return storage.ErrInUse
	case errors.Is(err, storage.ErrAccountMismatch):
		return storage.ErrAccountMismatch
	case errors.Is(err, errTerminal):
		return errTerminal
	case errors.As(err, &pg):
		if pg.Code == "42P01" || pg.Code == "3F000" {
			return errors.New("archive missing, run gpscope init first")
		}
		return fmt.Errorf("%s (PostgreSQL SQLSTATE %s)", action, pg.Code)
	}
	if wait, ok := tgerr.AsFloodWait(err); ok {
		return fmt.Errorf("%s (Telegram requested a wait of %s)", action, wait)
	}
	if rpc, ok := tgerr.As(err); ok {
		return fmt.Errorf("%s (Telegram RPC %d)", action, rpc.Code)
	}
	return errors.New(action)
}
