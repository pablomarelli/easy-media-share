package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/pablomarelli/easy-media-share/cli/internal/client"
	"github.com/pablomarelli/easy-media-share/cli/internal/config"
	"github.com/pablomarelli/easy-media-share/cli/internal/integration"
	"github.com/pablomarelli/easy-media-share/cli/internal/osutil"
)

var version = "dev"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "ems: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		printUsage()
		return nil
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	switch args[0] {
	case "login":
		return runLogin(ctx, args[1:])
	case "logout":
		return runLogout()
	case "status":
		return runStatus(ctx)
	case "share":
		return runShare(ctx, args[1:])
	case "list", "ls":
		return runList(ctx)
	case "install-integration":
		return runInstallIntegration()
	case "uninstall-integration":
		return runUninstallIntegration()
	case "version", "--version", "-v":
		fmt.Println("ems", version)
		return nil
	case "help", "--help", "-h":
		printUsage()
		return nil
	default:
		return fmt.Errorf("unknown command %q (run 'ems help')", args[0])
	}
}

func printUsage() {
	fmt.Print(`Easy Media Share CLI (ems) — native quick-share for macOS, Linux, and Windows

Usage:
  ems login --server <url> --token <ems_...>   Save server and API token locally
  ems logout                                   Remove saved credentials
  ems status                                   Verify connection and OS integration status
  ems share [flags] <file...>                  Upload files via tus, copy link, and notify
  ems list                                     List your recent shares
  ems install-integration                      Add right-click OS context menu (user-level)
  ems uninstall-integration                    Cleanly remove right-click OS context menu
  ems version                                  Show CLI version

Share flags:
  --title <text>                               Optional title for the share
  --message <text>                             Optional message for recipients
  --expires <24h|7d|30d|never>                 Expiration preset (default: server 7d)
  --no-copy                                    Do not copy the public URL to clipboard
  --no-notify                                  Do not send an OS notification
`)
}

func runLogin(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	server := fs.String("server", "", "Easy Media Share server URL (e.g. https://share.example.com)")
	token := fs.String("token", "", "Personal Access Token generated in the web UI (ems_...)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	normalized, err := config.NormalizeServer(*server)
	if err != nil {
		return err
	}
	trimmedToken := strings.TrimSpace(*token)
	if trimmedToken == "" {
		return errors.New("--token is required")
	}

	c := client.New(normalized, trimmedToken)
	user, err := c.Me(ctx)
	if err != nil {
		return fmt.Errorf("authentication failed: %w", err)
	}
	if err := config.Save(config.Config{Server: normalized, Token: trimmedToken}); err != nil {
		return err
	}
	cfgPath, _ := config.FilePath()
	fmt.Printf("Signed in as %s (@%s) on %s\nSaved to %s\n", user.DisplayName, user.Username, normalized, cfgPath)
	return nil
}

func runLogout() error {
	if err := config.Remove(); err != nil {
		return err
	}
	fmt.Println("Logged out and removed local credentials.")
	return nil
}

func runStatus(ctx context.Context) error {
	cfg, err := config.Load()
	if err != nil {
		fmt.Println("Auth:        not configured")
	} else {
		fmt.Printf("Server:      %s\n", cfg.Server)
		user, meErr := client.New(cfg.Server, cfg.Token).Me(ctx)
		if meErr != nil {
			fmt.Printf("Auth:        error (%v)\n", meErr)
		} else {
			fmt.Printf("Auth:        ok (%s / @%s)\n", user.DisplayName, user.Username)
		}
	}

	exe, err := os.Executable()
	if err == nil {
		if installer, instErr := integration.Default(exe); instErr == nil {
			st := installer.CheckStatus()
			if st.Installed {
				fmt.Printf("Integration: installed (%s)\n", st.OS)
				for _, p := range st.Paths {
					fmt.Printf("             %s\n", p)
				}
			} else {
				fmt.Printf("Integration: not installed (%s) — run 'ems install-integration'\n", st.OS)
			}
		}
	}
	return nil
}

func runShare(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("share", flag.ContinueOnError)
	title := fs.String("title", "", "Optional share title")
	message := fs.String("message", "", "Optional recipient message")
	expires := fs.String("expires", "", "Expiration preset: 24h, 7d, 30d, or never")
	noCopy := fs.Bool("no-copy", false, "Do not copy public link to clipboard")
	noNotify := fs.Bool("no-notify", false, "Do not send a desktop notification")
	if err := fs.Parse(args); err != nil {
		return err
	}
	paths := fs.Args()
	if len(paths) == 0 {
		return errors.New("provide at least one file or folder path")
	}

	opts := client.ShareOptions{
		Title:   *title,
		Message: *message,
	}
	if strings.TrimSpace(*expires) != "" {
		expVal, err := parseExpiration(*expires, time.Now())
		if err != nil {
			return err
		}
		opts.SetExpires = true
		opts.ExpiresAt = expVal
	}

	cfg, err := config.Load()
	if err != nil {
		if !*noNotify {
			_ = osutil.Notify("Easy Media Share", "Not signed in. Run 'ems login' first.")
		}
		return err
	}

	opts.OnProgress = func(idx, count int, name string, sent, total int64) {
		pct := 100
		if total > 0 {
			pct = int(sent * 100 / total)
		}
		fmt.Fprintf(os.Stderr, "\r[%d/%d] %s (%d%%)", idx, count, name, pct)
		if sent >= total {
			fmt.Fprintln(os.Stderr)
		}
	}

	result, err := client.New(cfg.Server, cfg.Token).ShareFiles(ctx, paths, opts)
	if err != nil {
		if !*noNotify {
			_ = osutil.Notify("Easy Media Share — Upload failed", err.Error())
		}
		return err
	}

	copied := false
	if !*noCopy {
		if err := osutil.CopyClipboard(result.PublicURL); err == nil {
			copied = true
		}
	}
	if !*noNotify {
		note := result.PublicURL
		if copied {
			note = "Link copied to clipboard: " + result.PublicURL
		}
		_ = osutil.Notify("Share ready — "+result.Share.Title, note)
	}

	fmt.Println(result.PublicURL)
	return nil
}

func runList(ctx context.Context) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	items, err := client.New(cfg.Server, cfg.Token).ListShares(ctx)
	if err != nil {
		return err
	}
	if len(items) == 0 {
		fmt.Println("No shares found.")
		return nil
	}
	for _, s := range items {
		link := "-"
		if s.PublicPath != "" {
			link = cfg.Server + s.PublicPath
		}
		fmt.Printf("%-10s %2d/%-2d  %-32s %s\n", s.Status, s.CompletedFiles, s.ExpectedFiles, truncate(s.Title, 32), link)
	}
	return nil
}

func runInstallIntegration() error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locate ems binary: %w", err)
	}
	installer, err := integration.Default(exe)
	if err != nil {
		return err
	}
	paths, err := installer.Install()
	if err != nil {
		return err
	}
	fmt.Println("Installed OS context menu integration:")
	for _, p := range paths {
		fmt.Println("  +", p)
	}
	fmt.Println("Run 'ems uninstall-integration' at any time to remove it cleanly.")
	return nil
}

func runUninstallIntegration() error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locate ems binary: %w", err)
	}
	installer, err := integration.Default(exe)
	if err != nil {
		return err
	}
	removed, err := installer.Uninstall()
	if err != nil {
		return err
	}
	if len(removed) == 0 {
		fmt.Println("No OS integration files were installed.")
		return nil
	}
	fmt.Println("Removed OS integration:")
	for _, p := range removed {
		fmt.Println("  -", p)
	}
	return nil
}

func parseExpiration(raw string, now time.Time) (*int64, error) {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "never" || v == "none" {
		return nil, nil
	}
	if strings.HasSuffix(v, "d") {
		days, err := strconv.Atoi(strings.TrimSuffix(v, "d"))
		if err != nil || days <= 0 {
			return nil, fmt.Errorf("invalid --expires value %q", raw)
		}
		ts := now.Add(time.Duration(days) * 24 * time.Hour).Unix()
		return &ts, nil
	}
	dur, err := time.ParseDuration(v)
	if err != nil || dur <= 0 {
		return nil, fmt.Errorf("invalid --expires value %q (use e.g. 24h, 7d, 30d, or never)", raw)
	}
	ts := now.Add(dur).Unix()
	return &ts, nil
}

func truncate(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max-1]) + "…"
}
