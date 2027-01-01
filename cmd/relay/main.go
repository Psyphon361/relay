package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"relay/internal/archive"
	"relay/internal/config"
	"relay/internal/library"
	"relay/internal/network"
	"relay/internal/server"
	"relay/internal/thumbs"
)

const settingsPortOffset = 10000

type options struct {
	dirs      []string
	uploadDir string
	port      int
	pin       string
	readOnly  bool
	name      string
	hostname  string
	config    string
	cacheDir  string
	noMDNS    bool
	noOpen    bool
	explicit  map[string]bool
}

func parseFlags(args []string, output io.Writer) (options, error) {
	var opts options
	flags := flag.NewFlagSet("relay", flag.ContinueOnError)
	flags.SetOutput(output)
	flags.Func("dir", "directory to share (repeatable)", func(path string) error {
		if path == "" {
			return errors.New("directory cannot be empty")
		}
		opts.dirs = append(opts.dirs, path)
		return nil
	})
	flags.StringVar(&opts.uploadDir, "upload-dir", "", "directory to receive uploads")
	flags.IntVar(&opts.port, "port", 8080, "HTTP port (0 selects an available port)")
	flags.StringVar(&opts.pin, "pin", "", "optional PIN of at least four digits")
	flags.BoolVar(&opts.readOnly, "read-only", false, "disable uploads")
	flags.StringVar(&opts.name, "name", "", "display name")
	flags.StringVar(&opts.hostname, "hostname", "relay", "local mDNS hostname")
	flags.StringVar(&opts.config, "config", "", "configuration file (defaults to user configuration directory)")
	flags.StringVar(&opts.cacheDir, "cache-dir", "", "thumbnail cache (defaults to user cache directory)")
	flags.BoolVar(&opts.noMDNS, "no-mdns", false, "disable mDNS advertisement")
	flags.BoolVar(&opts.noOpen, "no-open", false, "disable opening the local URL in a browser")
	if err := flags.Parse(args); err != nil {
		return opts, err
	}
	if flags.NArg() != 0 {
		return opts, fmt.Errorf("unexpected arguments: %s", strings.Join(flags.Args(), " "))
	}
	opts.explicit = make(map[string]bool)
	flags.Visit(func(f *flag.Flag) { opts.explicit[f.Name] = true })
	if opts.port < 0 || opts.port > 65535 {
		return opts, errors.New("port must be between 0 and 65535")
	}
	if err := validatePIN(opts.pin); err != nil {
		return opts, err
	}
	if opts.explicit["upload-dir"] && opts.uploadDir == "" {
		return opts, errors.New("upload directory cannot be empty")
	}
	return opts, nil
}

func validatePIN(pin string) error {
	if pin != "" && (len(pin) < 4 || strings.ContainsFunc(pin, func(r rune) bool { return r < '0' || r > '9' })) {
		return errors.New("PIN must contain at least four ASCII digits")
	}
	return nil
}

// normalizedDirectory checks that a directory exists and resolves path aliases.
func normalizedDirectory(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%q is not a directory", path)
	}
	return resolved, nil
}

func matchingRoot(roots []config.RootConfig, path string) int {
	info, err := os.Stat(path)
	if err != nil {
		return -1
	}
	for i, root := range roots {
		if rootInfo, err := os.Stat(root.Path); err == nil && os.SameFile(info, rootInfo) {
			return i
		}
	}
	return -1
}

func addRoot(roots, previous []config.RootConfig, path string) ([]config.RootConfig, int, error) {
	path, err := normalizedDirectory(path)
	if err != nil {
		return nil, -1, err
	}
	if i := matchingRoot(roots, path); i >= 0 {
		return roots, i, nil
	}
	root := config.RootConfig{Path: path, Name: filepath.Base(path)}
	if i := matchingRoot(previous, path); i >= 0 {
		root.ID, root.Name = previous[i].ID, previous[i].Name
	}
	return append(roots, root), len(roots), nil
}

func resolveConfigPath(path string) (string, error) {
	if path == "" {
		var err error
		path, err = config.DefaultConfigPath()
		if err != nil {
			return "", err
		}
	}
	return filepath.Abs(path)
}

func loadConfig(opts options) (*config.Config, error) {
	path, err := resolveConfigPath(opts.config)
	if err != nil {
		return nil, err
	}
	_, err = os.Stat(path)
	fresh := errors.Is(err, os.ErrNotExist)
	cfg, err := config.LoadOrInit(path)
	if err != nil {
		return nil, err
	}
	if fresh || opts.explicit["hostname"] {
		cfg.Hostname = opts.hostname
	}
	if opts.explicit["name"] {
		cfg.NodeName = opts.name
	}
	if opts.explicit["pin"] {
		cfg.PIN = opts.pin
	}
	if err := validatePIN(cfg.PIN); err != nil {
		return nil, err
	}
	if opts.explicit["read-only"] {
		cfg.ReadOnly = opts.readOnly
	}
	if opts.explicit["cache-dir"] {
		cfg.CacheDir = opts.cacheDir
	}
	// Persist the previous configured port when requesting an ephemeral listener.
	if opts.explicit["port"] && opts.port != 0 {
		cfg.Port = opts.port
	}
	if cfg.Port < 1 || cfg.Port > 65535 {
		return nil, errors.New("configured port must be between 1 and 65535")
	}
	previous := cfg.Roots
	if len(opts.dirs) > 0 {
		cfg.Roots = nil
		for _, dir := range opts.dirs {
			cfg.Roots, _, err = addRoot(cfg.Roots, previous, dir)
			if err != nil {
				return nil, fmt.Errorf("share directory %q: %w", dir, err)
			}
		}
	}
	uploadIndex := -1
	if cfg.UploadRootID != "" {
		for i, root := range cfg.Roots {
			if root.ID == cfg.UploadRootID {
				uploadIndex = i
				break
			}
		}
	}
	if opts.explicit["upload-dir"] {
		cfg.Roots, uploadIndex, err = addRoot(cfg.Roots, previous, opts.uploadDir)
		if err != nil {
			return nil, fmt.Errorf("upload directory: %w", err)
		}
	}
	if uploadIndex < 0 && !cfg.ReadOnly && len(cfg.Roots) > 0 {
		uploadIndex = 0
	}
	// Save assigns IDs for new roots and checks private storage against all roots.
	cfg.UploadRootID = ""
	if uploadIndex >= 0 {
		cfg.UploadRootID = cfg.Roots[uploadIndex].ID
	}
	if err := config.Save(path, cfg); err != nil {
		return nil, err
	}
	if uploadIndex >= 0 && cfg.UploadRootID != cfg.Roots[uploadIndex].ID {
		cfg.UploadRootID = cfg.Roots[uploadIndex].ID
		if err := config.Save(path, cfg); err != nil {
			return nil, err
		}
	}
	if opts.explicit["port"] && opts.port == 0 {
		cfg.Port = 0
	}
	return cfg, nil
}

// listenSettings opens the port for Settings, which only this computer can reach.
// It is predictable so that it can be bookmarked, unless that port is taken.
func listenSettings(port int) (net.Listener, error) {
	if port += settingsPortOffset; port <= 65535 {
		if listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port))); err == nil {
			return listener, nil
		}
	}
	return net.Listen("tcp4", "127.0.0.1:0")
}

func run(ctx context.Context, opts options, output io.Writer, ready func(string)) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	path, err := resolveConfigPath(opts.config)
	if err != nil {
		return err
	}
	opts.config = path
	cfg, err := loadConfig(opts)
	if err != nil {
		return err
	}
	roots, err := config.NewRootManager(cfg)
	if err != nil {
		return err
	}
	defer roots.Close()
	indexer := library.NewIndexer(cfg, roots)
	if _, err := indexer.Refresh(ctx); err != nil {
		return err
	}
	requestedPort := cfg.Port
	listener, err := net.Listen("tcp4", net.JoinHostPort("0.0.0.0", strconv.Itoa(requestedPort)))
	if err != nil {
		return err
	}
	defer listener.Close()
	cfg.Port = listener.Addr().(*net.TCPAddr).Port
	monitor := network.NewMonitor(cfg.NodeName, cfg.Hostname, cfg.NodeID, cfg.Port, !opts.noMDNS)
	defer monitor.Stop()
	status := monitor.Check()
	if status.ScanErr != nil {
		fmt.Fprintf(output, "Warning: LAN discovery: %v\n", status.ScanErr)
	}
	if status.MDNSErr != nil {
		fmt.Fprintf(output, "Warning: mDNS: %v\n", status.MDNSErr)
	}
	urls, mdnsURL := shareURLs(cfg, status)
	app := server.New(cfg, roots, indexer, server.InfoProvider{URLs: urls, MDNSURL: mdnsURL},
		&thumbs.Generator{CacheDir: cfg.CacheDir}, archive.Streamer{})
	app.ConfigPath = path
	app.OnShutdown = stop
	if !opts.noMDNS {
		app.Discover = func(ctx context.Context) []network.Announcement {
			return network.BrowseRelays(ctx, time.Second)
		}
	}
	defer app.Close()
	tlsConfig, err := app.LoadIdentity()
	if err != nil {
		return err
	}
	split := network.NewSplitListener(listener.(*net.TCPListener), tlsConfig)
	defer split.Close()
	settingsListener, err := listenSettings(cfg.Port)
	if err != nil {
		return err
	}
	defer settingsListener.Close()
	app.SettingsPort = settingsListener.Addr().(*net.TCPAddr).Port
	go app.CleanUploads(ctx)
	httpServer := &http.Server{Handler: app.Handler(), ReadHeaderTimeout: 10 * time.Second}
	settingsServer := &http.Server{Handler: app.SettingsHandler(), ReadHeaderTimeout: 10 * time.Second}
	localURL := "http://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(cfg.Port))
	browserURL := "http://localhost:" + strconv.Itoa(cfg.Port)
	printBanner(output, cfg, browserURL, "http://localhost:"+strconv.Itoa(app.SettingsPort), urls, mdnsURL)
	if ready != nil {
		ready(localURL)
	} else if !opts.noOpen && requestedPort != 0 {
		if err := openBrowser(browserURL); err != nil {
			fmt.Fprintf(output, "Warning: open browser: %v\n", err)
		}
	}
	// Started last because it also writes to output.
	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		watchNetwork(ctx, monitor, app, cfg, output)
	}()
	defer func() {
		stop()
		<-watchDone
	}()
	return serveAll(ctx, 10*time.Second, map[*http.Server]net.Listener{httpServer: split, settingsServer: settingsListener})
}

// serveAll runs the servers until ctx is canceled or one of them stops, then
// shuts them all down at the same time. Requests that are still active after
// the timeout are cut off.
func serveAll(ctx context.Context, timeout time.Duration, servers map[*http.Server]net.Listener) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	errs := make(chan error, 2*len(servers))
	var wait sync.WaitGroup
	for server, listener := range servers {
		wait.Go(func() {
			defer stop()
			if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
				errs <- err
			}
		})
		wait.Go(func() {
			<-ctx.Done()
			shutdownCtx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()
			if err := server.Shutdown(shutdownCtx); err != nil {
				errs <- err
				_ = server.Close()
			}
		})
	}
	wait.Wait()
	close(errs)
	var failures []error
	for err := range errs {
		failures = append(failures, err)
	}
	return errors.Join(failures...)
}

func shareURLs(cfg *config.Config, status network.Status) (urls []string, mdnsURL string) {
	urls, mdnsURL = network.BuildShareURLs(status.IPs, cfg.Port, cfg.Hostname)
	if !status.MDNS {
		mdnsURL = ""
	}
	return urls, mdnsURL
}

// watchNetwork keeps the advertised addresses current until ctx is canceled, and
// looks for paired devices again after each change.
func watchNetwork(ctx context.Context, monitor *network.Monitor, app *server.Server, cfg *config.Config, output io.Writer) {
	monitor.Run(ctx, func(status network.Status) {
		urls, mdnsURL := shareURLs(cfg, status)
		app.SetInfo(server.InfoProvider{URLs: urls, MDNSURL: mdnsURL})
		app.RetryPeers()
		if len(urls) == 0 {
			fmt.Fprintln(output, "Network changed. LAN: unavailable")
			return
		}
		fmt.Fprintf(output, "Network changed. LAN: %s\n", strings.Join(urls, ", "))
	})
}

func openBrowser(url string) error {
	var command *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		command = exec.Command("open", url)
	case "windows":
		command = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		command = exec.Command("xdg-open", url)
	}
	if err := command.Start(); err != nil {
		return err
	}
	go func() { _ = command.Wait() }()
	return nil
}

func printBanner(output io.Writer, cfg *config.Config, localURL, settingsURL string, urls []string, mdnsURL string) {
	fmt.Fprintf(output, "Relay — %s\nLocal: %s\nSettings: %s (this computer only)\n", cfg.NodeName, localURL, settingsURL)
	if len(urls) == 0 {
		fmt.Fprintln(output, "LAN: unavailable")
	}
	for _, url := range urls {
		fmt.Fprintf(output, "LAN: %s\n", url)
	}
	if mdnsURL != "" {
		fmt.Fprintf(output, "mDNS: %s\n", mdnsURL)
	} else {
		fmt.Fprintln(output, "mDNS: unavailable or disabled")
	}
	fmt.Fprintln(output, "Shared roots:")
	for _, root := range cfg.Roots {
		fmt.Fprintf(output, "  %s: %s\n", root.Name, root.Path)
	}
	fmt.Fprintf(output, "Read-only: %t\nPIN required: %t\n", cfg.ReadOnly, cfg.PIN != "")
	if len(urls) > 0 {
		qr, err := network.RenderASCIIQR(urls[0])
		if err == nil {
			fmt.Fprintln(output, qr)
		}
	}
}

func main() {
	opts, err := parseFlags(os.Args[1:], os.Stderr)
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err == nil {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		err = run(ctx, opts, os.Stdout, nil)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "relay:", err)
		os.Exit(1)
	}
}
