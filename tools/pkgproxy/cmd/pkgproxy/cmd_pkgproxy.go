// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"

	"gitlab.com/zygoon/go-cmdr"
	"gitlab.com/zygoon/go-cmdr/flagcmd"
	"gitlab.com/zygoon/go-i18n"

	"gitlab.com/zygoon/pkgproxy/internal/adminapi"
	"gitlab.com/zygoon/pkgproxy/internal/cachekey"
	"gitlab.com/zygoon/pkgproxy/internal/cacheusage"
	"gitlab.com/zygoon/pkgproxy/internal/gateway"
	"gitlab.com/zygoon/pkgproxy/internal/gomod"
	"gitlab.com/zygoon/pkgproxy/internal/gomodproxy"
	"gitlab.com/zygoon/pkgproxy/internal/hostnet"
	"gitlab.com/zygoon/pkgproxy/internal/idletimeout"
	"gitlab.com/zygoon/pkgproxy/internal/index"
	"gitlab.com/zygoon/pkgproxy/internal/l10n"
	"gitlab.com/zygoon/pkgproxy/internal/logkey"
	"gitlab.com/zygoon/pkgproxy/internal/lxdindex"
	"gitlab.com/zygoon/pkgproxy/internal/lxdproxy"
	"gitlab.com/zygoon/pkgproxy/internal/offline"
	"gitlab.com/zygoon/pkgproxy/internal/origin"
	"gitlab.com/zygoon/pkgproxy/internal/proxy"
	"gitlab.com/zygoon/pkgproxy/internal/registryproxy"
	"gitlab.com/zygoon/pkgproxy/internal/reqlog"
	"gitlab.com/zygoon/pkgproxy/internal/simplestreams"
	"gitlab.com/zygoon/pkgproxy/internal/snapproxy"
	"gitlab.com/zygoon/pkgproxy/internal/stats"
	"gitlab.com/zygoon/pkgproxy/internal/statsapi"
	"gitlab.com/zygoon/pkgproxy/internal/store"
	"gitlab.com/zygoon/pkgproxy/internal/store/fslocal"
)

// defaultShutdownGrace bounds how long an in-flight request gets to finish
// once the process is asked to stop (SIGINT or SIGTERM, via the context
// RunMain provides); -shutdown-grace overrides it.
const defaultShutdownGrace = 10 * time.Second

// defaultReadHeaderTimeout bounds how long any listener waits for a
// client's request headers; -read-header-timeout overrides it.
const defaultReadHeaderTimeout = 30 * time.Second

// defaultUpstreamIdleTimeout bounds how long any upstream may make no
// progress before its request fails; -upstream-idle-timeout overrides it.
// See internal/idletimeout.
const defaultUpstreamIdleTimeout = 60 * time.Second

// logKeyAddr, logKeySocketPath and logKeyDir are slog attribute keys
// shared between the -addr/-socket-path flags and their log lines, and
// between the two cache-directory-open failure logs, respectively;
// logKeyTrigger is the -auto-offline trigger.
const (
	logKeyAddr       = "addr"
	logKeySocketPath = "socket_path"
	logKeyTrigger    = "trigger"
	logKeyDir        = "dir"
)

// defaultListenAddr is pkgproxy's default -addr: all interfaces, port 3142.
// Also used by pkgproxyctl setup's own -addr flag and its printed
// instructions, so an operator who never touched -addr sees the address
// pkgproxy is actually listening on.
const defaultListenAddr = ":3142"

// flagNameSocketPath is the "-socket-path" flag name, deliberately reused
// as-is (not a coincidence) by cmd_stats.go's own -socket-path flag: same
// name, same "path to a UNIX socket" idea, so an operator who already
// knows one knows the other.
const flagNameSocketPath = "socket-path"

// lxdCacheSubdir is the "lxd" subdirectory of -cache-dir: both the LXD
// side's fslocal.Store root (newLxdHandler) and its self-signed TLS
// certificate directory (newLxdTLSServer, at lxdCacheSubdir+"/tls") live
// under it.
const lxdCacheSubdir = cacheusage.LxdDir

// statsFileName is the checkpoint file stats.Open reads/writes, directly
// under -cache-dir — a plain JSON snapshot file, not a store.Store object
// (it has no content-hash/immutability semantics to gain from that
// abstraction, just periodic-checkpoint persistence).
const statsFileName = "stats.json"

// pkgproxyCmd is the daemon's flags and the state derived from them.
type pkgproxyCmd struct {
	addr              string
	socketPath        string
	contentSocketPath string
	statsSocketPath   string
	adminSocketPath   string
	cacheDir          string
	revalidateTTL     time.Duration

	minForcedRevalidateInterval time.Duration
	statsCheckpointInterval     time.Duration
	fillDrainTimeout            time.Duration
	shutdownGrace               time.Duration
	readHeaderTimeout           time.Duration
	upstreamIdleTimeout         time.Duration
	envErr                      error
	checkConfig                 bool
	offlineMode                 offline.Mode
	offlineShorthand            offline.Mode
	offlineSwitch               offline.Switch
	autoOfflineValue            autoOfflineFlag
	autoOffline                 hostnet.Trigger
	hostSource                  hostnet.Source
	setupPage                   bool
	publicURL                   publicURLFlag

	snapStoreURL      string
	snapExternalURL   string
	snapRevalidateTTL time.Duration

	goUpstream      string
	goBasePath      string
	goRevalidateTTL time.Duration
	goSumdb         string

	dockerUpstream      string
	dockerRevalidateTTL time.Duration

	lxdRemotes              lxdRemoteFlag
	lxdBasePath             string
	lxdRevalidateTTL        time.Duration
	lxdTLSAddr              string
	lxdTLSSocketPath        string
	lxdTLSContentSocketPath string
	lxdCheckpointInterval   time.Duration
}

func (cmd *pkgproxyCmd) FlagSet(ctx context.Context) *flag.FlagSet {
	fl := flag.NewFlagSet(cmdr.Name(ctx), flag.ContinueOnError)
	fl.StringVar(&cmd.addr, logKeyAddr, defaultListenAddr, l10n.D.Tr(ctx, "address to listen on for all clients and the setup page; setup instructions name it even when -socket-path is set"))
	fl.StringVar(&cmd.socketPath, flagNameSocketPath, "", l10n.D.Tr(ctx, "listen on this UNIX socket instead of -addr; setup instructions still name -addr"))
	fl.StringVar(&cmd.contentSocketPath, "content-socket-path", "", l10n.D.Tr(ctx, "also listen on this UNIX socket, to share this cache with another snap through a content interface"))
	fl.StringVar(&cmd.statsSocketPath, "stats-socket-path", "", l10n.D.Tr(ctx, "UNIX socket that \"pkgproxyctl stats\", \"open\" and \"setup\" read from (default: $SNAP_COMMON/stats.sock in the snap, otherwise /run/pkgproxy/stats.sock)"))
	fl.StringVar(&cmd.adminSocketPath, "admin-socket-path", "", l10n.D.Tr(ctx, "UNIX socket that \"pkgproxyctl cache\", \"offline\", \"setup lxd\" and \"setup snapcraft\" use to change pkgproxy (default: $SNAP_COMMON/admin.sock in the snap, otherwise /run/pkgproxy/admin.sock)"))
	fl.StringVar(&cmd.cacheDir, "cache-dir", defaultCacheDir, l10n.D.Tr(ctx, "directory that holds the cache"))
	fl.DurationVar(&cmd.revalidateTTL, "revalidate-ttl", proxy.DefaultRevalidateTTL, l10n.D.Tr(ctx, "how long apt indexes are served from the cache before they are checked for updates"))

	fl.DurationVar(&cmd.minForcedRevalidateInterval, "min-forced-revalidate-interval", proxy.DefaultMinForcedRevalidateInterval, l10n.D.Tr(ctx, "how long after checking an apt index pkgproxy keeps serving it from the cache even when a client asks for a fresh copy"))
	fl.DurationVar(&cmd.statsCheckpointInterval, "stats-checkpoint-interval", stats.DefaultCheckpointInterval, l10n.D.Tr(ctx, "how often the statistics are saved to disk; a crash loses what changed since"))
	fl.DurationVar(&cmd.fillDrainTimeout, "fill-drain-timeout", proxy.DefaultFillDrainTimeout, l10n.D.Tr(ctx, "how long a package download that failed its hash check keeps going to the clients already receiving it before it is thrown away"))
	fl.DurationVar(&cmd.shutdownGrace, "shutdown-grace", defaultShutdownGrace, l10n.D.Tr(ctx, "how long requests in progress get to finish when pkgproxy is asked to stop"))
	fl.DurationVar(&cmd.readHeaderTimeout, "read-header-timeout", defaultReadHeaderTimeout, l10n.D.Tr(ctx, "how long to wait for a client to send its request headers"))
	fl.DurationVar(&cmd.upstreamIdleTimeout, "upstream-idle-timeout", defaultUpstreamIdleTimeout, l10n.D.Tr(ctx, "how long an upstream may send nothing before its request fails; 0 waits forever"))

	fl.BoolVar(&cmd.setupPage, "setup-page", true, l10n.D.Tr(ctx, "serve a page at / that shows visitors how to use this pkgproxy, with its setup scripts under /setup/"))
	fl.Var(&cmd.publicURL, "public-url", l10n.D.Tr(ctx, "address, as http://host[:port], that the setup page tells visitors to use (default: the address they reached it by)"))

	fl.Var((*offlineModeFlag)(&cmd.offlineMode), offlineModeFlagName, l10n.D.Tr(ctx, "when to contact upstreams: \"never\" goes online as needed (the default); \"store-overloaded\" leaves an upstream that shows trouble alone for a while and serves from the cache meanwhile; \"offline\" serves only from the cache and contacts no upstream; change it at run time with \"pkgproxyctl offline\""))
	fl.BoolFunc(offlineFlagName, l10n.D.Tr(ctx, "same as \"-offline-mode offline\"; \"-offline=false\" is \"-offline-mode never\""), func(v string) error {
		on, err := strconv.ParseBool(v)
		if err != nil {
			return err
		}

		cmd.offlineShorthand = offline.ModeNever
		if on {
			cmd.offlineShorthand = offline.ModeOffline
		}

		return nil
	})

	cmd.autoOfflineValue = autoOfflineFlag(defaultAutoOffline().String())
	fl.Var(&cmd.autoOfflineValue, autoOfflineFlagName, l10n.D.Tr(ctx, "go offline while this machine is, whatever -offline-mode says: \"off\" never does; \"network\" does while it has no network, airplane mode included; \"airplane-mode\" does while all its radios are off; both work on Linux only; a change made with \"pkgproxyctl offline\" holds until the machine next goes offline"))
	fl.BoolVar(&cmd.checkConfig, "check-config", false, l10n.D.Tr(ctx, "validate the flags and PKGPROXY_* environment variables, then exit without starting the daemon"))

	fl.StringVar(&cmd.snapStoreURL, "snap-store-url", "https://api.snapcraft.io", l10n.D.Tr(ctx, "Snap Store API to fetch snaps and assertions from"))
	fl.StringVar(&cmd.snapExternalURL, "snap-external-url", "", l10n.D.Tr(ctx, "address, as http://host[:port], that snapd clients reach pkgproxy at, used in the download links it hands them (default: the address they reached it by)"))
	fl.DurationVar(&cmd.snapRevalidateTTL, "snap-revalidate-ttl", snapproxy.DefaultRevalidateTTL, l10n.D.Tr(ctx, "how long snap details and assertions are served from the cache before they are checked for updates"))

	fl.StringVar(&cmd.goUpstream, "go-upstream", "https://proxy.golang.org", l10n.D.Tr(ctx, "Go module proxy to fetch modules from"))
	fl.StringVar(&cmd.goBasePath, "go-base-path", gomod.DefaultBasePath, l10n.D.Tr(ctx, "URL path of the Go module proxy, part of the GOPROXY address"))
	fl.DurationVar(&cmd.goRevalidateTTL, "go-revalidate-ttl", gomodproxy.DefaultRevalidateTTL, l10n.D.Tr(ctx, "how long Go module version lists are served from the cache before they are checked for updates"))
	fl.StringVar(&cmd.goSumdb, "go-sumdb", "sum.golang.org", l10n.D.Tr(ctx, "checksum database Go modules are checked against before they are cached, or \"off\" to cache them unchecked"))

	fl.StringVar(&cmd.dockerUpstream, "docker-upstream", registryproxy.DefaultUpstream, l10n.D.Tr(ctx, "registry to fetch Docker Hub images from, or \"off\" to turn off the Docker Hub mirror"))
	fl.DurationVar(&cmd.dockerRevalidateTTL, "docker-revalidate-ttl", registryproxy.DefaultRevalidateTTL, l10n.D.Tr(ctx, "how long a Docker image tag is served from the cache before it is checked for updates"))

	fl.DurationVar(&cmd.lxdCheckpointInterval, "lxd-checkpoint-interval", lxdindex.DefaultCheckpointInterval, l10n.D.Tr(ctx, "how often the hashes of LXD image files are saved to disk"))
	fl.Var(&cmd.lxdRemotes, lxdRemoteFlagName, lxdRemoteFlagUsage(ctx))
	fl.StringVar(&cmd.lxdBasePath, "lxd-base-path", simplestreams.DefaultBasePath, l10n.D.Tr(ctx, "URL path that LXD image servers are served under, each at <path>/<name>"))
	fl.DurationVar(&cmd.lxdRevalidateTTL, "lxd-revalidate-ttl", lxdproxy.DefaultRevalidateTTL, l10n.D.Tr(ctx, "how long LXD image lists are served from the cache before they are checked for updates"))
	fl.StringVar(&cmd.lxdTLSAddr, lxdTLSAddrFlagName, defaultLxdTLSAddr, l10n.D.Tr(ctx, "address of the HTTPS listener lxc needs for image servers, with a self-signed certificate kept in -cache-dir; \"off\" turns it off; setup instructions name it even when -lxd-tls-socket-path is set"))
	fl.StringVar(&cmd.lxdTLSSocketPath, lxdTLSSocketPathFlagName, "", l10n.D.Tr(ctx, "serve the HTTPS listener on this UNIX socket instead of -lxd-tls-addr; setup instructions still name -lxd-tls-addr"))
	fl.StringVar(&cmd.lxdTLSContentSocketPath, lxdTLSContentSocketPathFlagName, "", l10n.D.Tr(ctx, "also serve the HTTPS listener on this UNIX socket, like -content-socket-path does for -addr"))

	// Environment values become the flags' defaults: set now, before the
	// command line is parsed, so an explicit flag still wins.
	cmd.envErr = applyEnvDefaults(fl, os.Getenv)

	return fl
}

// FlagUsageContext is the daemon's help. The daemon is the root of its
// own name in the multi-call binary, but its help goes through the same
// flagcmd path, and printUsage, as every pkgproxyctl leaf command.
func (cmd *pkgproxyCmd) FlagUsageContext(ctx context.Context, fl *flag.FlagSet) {
	printUsage(ctx, fl, usageNoArgs(ctx, fl), describe(
		l10n.D.Tr(ctx, "Run the caching proxy for apt, snaps, Go modules, Docker images and LXD images."),
		l10n.D.Tr(ctx, "Every option can also be set with an environment variable: PKGPROXY_ followed by the option's name in capitals, with - replaced by _, such as PKGPROXY_REVALIDATE_TTL. An option on the command line wins.")))
}

func (cmd *pkgproxyCmd) RunFlag(ctx context.Context, fl *flag.FlagSet) error {
	if err := rejectArgs(ctx, fl); err != nil {
		return err
	}

	if cmd.envErr != nil {
		return cmd.envErr
	}

	if err := cmd.resolveOfflineMode(fl); err != nil {
		return err
	}

	// The flag's Set took only a trigger's name, and its default is one.
	cmd.autoOffline, _ = hostnet.ParseTrigger(string(cmd.autoOfflineValue))

	if cmd.autoOffline != hostnet.TriggerOff {
		var err error
		if cmd.hostSource, err = hostnet.NewSource(); err != nil {
			return err
		}
	}

	if err := checkListenAddr(logKeyAddr, cmd.addr); err != nil {
		return err
	}

	if cmd.lxdTLSAddr != offSentinel {
		if err := checkListenAddr(lxdTLSAddrFlagName, cmd.lxdTLSAddr); err != nil {
			return err
		}
	}

	if cmd.checkConfig {
		return nil
	}

	_, stdout, stderr := cmdr.Stdio(ctx)
	logger := slog.New(l10n.NewLogHandler(ctx, slog.NewTextHandler(stderr, nil)))

	if cmd.statsSocketPath == "" {
		cmd.statsSocketPath = defaultStatsSocketPath()
	}

	if cmd.adminSocketPath == "" {
		cmd.adminSocketPath = defaultAdminSocketPath()
	}

	cmd.offlineSwitch.Logger = logger
	cmd.offlineSwitch.SetMode(cmd.offlineMode)

	switch cmd.offlineMode {
	case offline.ModeOffline:
		logger.Warn(i18n.MarkForTranslation("offline mode is on: serving only cached content, contacting no upstream"))
	case offline.ModeStoreOverloaded:
		logger.Info(i18n.MarkForTranslation("an upstream that shows trouble will be left alone for a while"))
	case offline.ModeNever: // the default: nothing to announce
	}

	if cmd.autoOffline != hostnet.TriggerOff {
		logger.Info(i18n.MarkForTranslation("going offline automatically while this machine is offline"), logKeyTrigger, cmd.autoOffline.String())
	}

	recorder, err := stats.Open(filepath.Join(cmd.cacheDir, statsFileName), logger)
	if err != nil {
		logger.Error(i18n.MarkForTranslation("cannot open the saved statistics"), logkey.Error, err)
		return err
	}

	aptHandler, err := cmd.newAptHandler(logger, recorder)
	if err != nil {
		return err
	}

	snapHandler, err := cmd.newSnapHandler(logger, recorder)
	if err != nil {
		return err
	}

	goHandler, err := cmd.newGoHandler(logger, recorder)
	if err != nil {
		return err
	}

	lxdHandler, lxdIndex, err := cmd.newLxdHandler(logger, recorder)
	if err != nil {
		return err
	}

	dockerHandler, err := cmd.newDockerHandler(logger, recorder)
	if err != nil {
		return err
	}

	// snapd retries a 503 for half a minute, so what is refused to it is
	// answered otherwise (see snapproxy.RefusedAnswer).
	gw := &gateway.Handler{Apt: aptHandler, Snap: offline.MiddlewareAnswer(&cmd.offlineSwitch, snapHandler, snapproxy.RefusedAnswer), Go: goHandler, GoBasePath: cmd.goBasePath}
	if dockerHandler != nil {
		// Guarded for the same reason as gw.Lxd below.
		gw.Docker = dockerHandler
	}

	if lxdHandler != nil {
		// Deliberately not set in the struct literal above: lxdHandler
		// is a *lxdproxy.Handler that may be a nil pointer (the LXD
		// side is optional, via -lxd-remote off), and assigning a nil
		// concrete pointer straight into an http.Handler interface
		// field produces a *non-nil* interface value — gateway's own
		// "h.Lxd != nil" dispatch check would then wrongly try to call
		// through it. Guarding the assignment itself, as done here,
		// keeps gw.Lxd a true nil interface when the side is disabled.
		gw.Lxd, gw.LxdBasePath = lxdHandler, cmd.lxdBasePath
	}

	// Offline mode answers what the cache cannot with a 503, not the 502
	// of a failed upstream fetch.
	offlineGW := cmd.offlineGateway(gw)

	// lxdCert is loaded/generated before the plain listener is built so
	// its certificate's PEM bytes can be served there (see
	// withLxdCertDownload — a client must fetch it over plain HTTP,
	// since fetching it over HTTPS first would be circular) as well as
	// used by the HTTPS listener itself, below.
	var (
		lxdCert          tls.Certificate
		plainAddrHandler http.Handler = offlineGW
	)

	if lxdHandler != nil && cmd.lxdTLSAddr != offSentinel {
		certDir := filepath.Join(cmd.cacheDir, lxdCacheSubdir, "tls")

		var certPEM []byte

		lxdCert, certPEM, err = ensureLxdTLSCert(certDir)
		if err != nil {
			logger.Error(i18n.MarkForTranslation("cannot load or generate LXD TLS certificate"), logKeyDir, certDir, logkey.Error, err)
			return err
		}

		plainAddrHandler = withLxdCertDownload(offlineGW, certPEM)
	}

	if cmd.setupPage {
		page := &setupPageConfig{
			addr:       cmd.addr,
			publicAddr: cmd.publicURL.addr,
			goBasePath: cmd.goBasePath,
			docker:     dockerHandler != nil,
			offline:    &cmd.offlineSwitch,
			version:    pkgproxyVersion(),
			cache:      newSetupPageCache(ctx, cmd.cacheDir, recorder),
		}

		if lxdHandler != nil && cmd.lxdTLSAddr != offSentinel {
			page.lxdRemotes, page.lxdBasePath, page.lxdTLSAddr = lxdHandler.Remotes, cmd.lxdBasePath, cmd.lxdTLSAddr
		}

		plainAddrHandler = withSetupPage(plainAddrHandler, page)
	}

	// Wrapped last, so the access log covers everything the plain
	// listener serves: apt/snap/go/lxd traffic through gw, and (when
	// present) the cert-download route withLxdCertDownload and the setup
	// page withSetupPage add ahead of it.
	plainAddrHandler = reqlog.Wrap(plainAddrHandler, logger)

	server := &http.Server{
		Addr:              cmd.addr,
		Handler:           plainAddrHandler,
		ReadHeaderTimeout: cmd.readHeaderTimeout,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}

	ln, err := listenAt(ctx, cmd.socketPath, cmd.addr)
	if err != nil {
		logger.Error(i18n.MarkForTranslation("cannot listen"), logKeyAddr, cmd.addr, logKeySocketPath, cmd.socketPath, logkey.Error, err)
		return err
	}

	// contentLn is a second, additional listener for the same handler as
	// ln, bound only when -content-socket-path is set — unlike
	// -socket-path (which replaces the TCP listener), this one is
	// additive, so a standalone install keeps serving its normal -addr
	// TCP listener for its own clients while also exposing this socket
	// for a bundling consumer (e.g. image-garden) to reuse via a content
	// interface. Bound here, before serving starts, for the same
	// fail-fast reason as ln above.
	contentLn, err := bindOptionalListener(ctx, cmd.contentSocketPath, i18n.MarkForTranslation("cannot listen for content socket"), logger)
	if err != nil {
		return err
	}

	eg, egCtx := errgroup.WithContext(ctx)

	// The LXD TLS listener is bound here — before printSetupInstructions
	// and before the plain server's own eg.Go below — specifically so a
	// bind failure (e.g. the port already in use) is caught and returned
	// before anything has started: no misleading "ready to use" setup
	// instructions get printed for a listener that never came up, and no
	// already-running plain-server goroutine is left needing an
	// out-of-band shutdown on this error path. newLxdTLSServer only
	// binds the socket and builds the *http.Server value here; it
	// doesn't start serving (runTLSServer, via eg.Go below, does that).
	var lxdTLSServer *http.Server

	var lxdTLSLn net.Listener

	if lxdHandler != nil && cmd.lxdTLSAddr != offSentinel {
		lxdTLSServer, lxdTLSLn, err = cmd.newLxdTLSServer(egCtx, reqlog.Wrap(offlineGW, logger), lxdCert, logger)
		if err != nil {
			return err
		}
	} else {
		// The LXD HTTPS listener isn't coming up at all (LXD side
		// disabled, or -lxd-tls-addr off), so any socket path meant
		// for it would otherwise be silently dropped below — warn
		// here so an operator who set one of these doesn't have to
		// guess why the expected socket never appears.
		warnIgnoredLxdTLSSocketFlag(logger, lxdTLSSocketPathFlagName, cmd.lxdTLSSocketPath)
		warnIgnoredLxdTLSSocketFlag(logger, lxdTLSContentSocketPathFlagName, cmd.lxdTLSContentSocketPath)
	}

	// lxdTLSContentLn is lxdTLSLn's counterpart to contentLn above: an
	// additional UNIX-socket listener for the same lxdTLSServer, bound
	// only when -lxd-tls-content-socket-path is set, alongside (not
	// instead of) -lxd-tls-addr/-lxd-tls-socket-path.
	var lxdTLSContentLn net.Listener

	if lxdTLSServer != nil {
		lxdTLSContentLn, err = bindOptionalListener(egCtx, cmd.lxdTLSContentSocketPath, i18n.MarkForTranslation("cannot listen for LXD content socket"), logger)
		if err != nil {
			return err
		}
	}

	var lxdRemotes map[string]*url.URL
	if lxdHandler != nil {
		lxdRemotes = lxdHandler.Remotes
	}

	logger.Info(i18n.MarkForTranslation("listening"), logKeyAddr, cmd.addr, logKeySocketPath, cmd.socketPath, "cache_dir", cmd.cacheDir,
		"revalidate_ttl", cmd.revalidateTTL, "snap_store_url", cmd.snapStoreURL, "snap_revalidate_ttl", cmd.snapRevalidateTTL,
		"go_upstream", cmd.goUpstream, "go_base_path", cmd.goBasePath, "go_sumdb", cmd.goSumdb,
		"lxd_remotes", strings.Join(sortedRemoteNames(lxdRemotes), ","), "lxd_base_path", cmd.lxdBasePath,
		"lxd_tls_addr", cmd.lxdTLSAddr, "lxd_tls_socket_path", cmd.lxdTLSSocketPath,
		"stats_socket_path", cmd.statsSocketPath, "admin_socket_path", cmd.adminSocketPath)
	printSetupInstructions(ctx, stdout, cmd.addr, cmd.goBasePath, cmd.lxdBasePath, cmd.lxdTLSAddr, lxdRemotes, dockerHandler != nil)

	eg.Go(func() error { return cmd.runServer(egCtx, server, ln, logger) })

	if contentLn != nil {
		logger.Info(i18n.MarkForTranslation("listening for content socket"), logKeySocketPath, cmd.contentSocketPath)

		eg.Go(func() error { return cmd.runServer(egCtx, server, contentLn, logger) })
	}

	if lxdTLSServer != nil {
		logger.Info(i18n.MarkForTranslation("listening for LXD over HTTPS"), logKeyAddr, cmd.lxdTLSAddr, logKeySocketPath, cmd.lxdTLSSocketPath)

		eg.Go(func() error { return cmd.runTLSServer(egCtx, lxdTLSServer, lxdTLSLn, logger) })

		if lxdTLSContentLn != nil {
			logger.Info(i18n.MarkForTranslation("listening for LXD content socket"), logKeySocketPath, cmd.lxdTLSContentSocketPath)

			eg.Go(func() error { return cmd.runTLSServer(egCtx, lxdTLSServer, lxdTLSContentLn, logger) })
		}
	}

	statsLn, err := listenAt(egCtx, cmd.statsSocketPath, "")
	if err != nil {
		logger.Error(i18n.MarkForTranslation("cannot listen for stats"), logKeySocketPath, cmd.statsSocketPath, logkey.Error, err)
		return err
	}

	statsServer := &http.Server{
		Handler:           &statsapi.Handler{Recorder: recorder, Info: cmd.info(lxdTLSServer != nil), Offline: &cmd.offlineSwitch},
		ReadHeaderTimeout: cmd.readHeaderTimeout,
		BaseContext:       func(net.Listener) context.Context { return egCtx },
	}

	logger.Info(i18n.MarkForTranslation("listening for stats"), logKeySocketPath, cmd.statsSocketPath)

	eg.Go(func() error { return cmd.runServer(egCtx, statsServer, statsLn, logger) })

	adminLn, err := listenAt(egCtx, cmd.adminSocketPath, "")
	if err != nil {
		logger.Error(i18n.MarkForTranslation("cannot listen for admin API"), logKeySocketPath, cmd.adminSocketPath, logkey.Error, err)
		return err
	}

	adminServer := &http.Server{
		Handler:           cmd.newAdminHandler(logger, aptHandler.Store),
		ReadHeaderTimeout: cmd.readHeaderTimeout,
		BaseContext:       func(net.Listener) context.Context { return egCtx },
	}

	logger.Info(i18n.MarkForTranslation("listening for admin API"), logKeySocketPath, cmd.adminSocketPath)

	eg.Go(func() error { return cmd.runServer(egCtx, adminServer, adminLn, logger) })

	eg.Go(func() error {
		recorder.Run(egCtx, cmd.statsCheckpointInterval)
		return nil
	})

	if cmd.hostSource != nil {
		eg.Go(func() error {
			(&hostnet.Watcher{Trigger: cmd.autoOffline, Source: cmd.hostSource, Switch: &cmd.offlineSwitch, Logger: logger}).Run(egCtx)
			return nil
		})
	}

	if lxdIndex != nil {
		eg.Go(func() error {
			lxdIndex.Run(egCtx, cmd.lxdCheckpointInterval)
			return nil
		})
	}

	return eg.Wait()
}

// listenAt opens a listener via net.ListenConfig, bound to ctx (canceling
// ctx — e.g. on shutdown — aborts a Listen call still in progress). It's a
// UNIX socket at socketPath if set, creating its parent directory first
// (mode 0755, matching fslocal.New's own MkdirAll for -cache-dir — needed
// now that a default like /run/pkgproxy/stats.sock names a directory
// nothing else necessarily created yet) and removing any stale socket
// file left behind by a previous run (a fresh Listen call fails
// otherwise); plain TCP on addr otherwise.
//
// bind(2) creates a UNIX socket file mode 0777 masked by the process
// umask, same as any other file: under snapd's umask 0022 that is 0755,
// which an unprivileged process on the other end of a bridge (such as
// QEMU's guestfwd unix: form) cannot connect to. So the umask is cleared
// for that call, leaving the socket 0777: world-writable is deliberate, as
// this is a local, single-host trust boundary (docs/design.md §12).
func listenAt(ctx context.Context, socketPath, addr string) (net.Listener, error) {
	network, address := "tcp", addr

	if socketPath != "" {
		network, address = "unix", socketPath

		if err := os.MkdirAll(filepath.Dir(socketPath), 0o755); err != nil {
			return nil, err
		}

		if err := os.Remove(socketPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}

		defer clearUmask()()
	}

	return (&net.ListenConfig{}).Listen(ctx, network, address)
}

// checkListenAddr checks addr, the value of the listen-address flag
// named flagName (-addr or -lxd-tls-addr), without binding anything, so
// that -check-config, which the snap's configure hook runs, refuses a
// value the daemon cannot start with or name in the setup it prints:
// host:port as net.SplitHostPort splits it, the host empty (every
// address), an IP address or a host name, and the port a number from 0
// to 65535. net.Listen also takes a service name or no port at all, but
// the setup instructions name the port (addrPort) and need its number.
// A host name that does not resolve is found only when the daemon
// starts: checking it would make the result depend on the network.
func checkListenAddr(flagName, addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		// TRANSLATORS: the flag name (addr or lxd-tls-addr), its value.
		return l10n.D.Errorf("cannot use -%s %q: it must be host:port or :port, such as \":3142\" or \"127.0.0.1:3142\"", flagName, addr)
	}

	if n, err := strconv.ParseUint(port, 10, 16); err != nil || strconv.FormatUint(n, 10) != port {
		// TRANSLATORS: the flag name (addr or lxd-tls-addr), its value.
		return l10n.D.Errorf("cannot use -%s %q: the port must be a number from 0 to 65535", flagName, addr)
	}

	if host != "" {
		if _, err := netip.ParseAddr(host); err != nil && !isDNSName(host) {
			// TRANSLATORS: the flag name (addr or lxd-tls-addr), its value, the host in it.
			return l10n.D.Errorf("cannot use -%s %q: %q is neither an IP address nor a host name", flagName, addr, host)
		}
	}

	return nil
}

// bindOptionalListener binds an additive UNIX-socket listener at
// socketPath, for a handler/server that's already being served some other
// way — used for -content-socket-path and -lxd-tls-content-socket-path,
// both of which add a second listener alongside an existing one rather
// than replacing it (see contentLn/lxdTLSContentLn in RunFlag). Returns
// (nil, nil) when socketPath is "" (not requested). failMsg is the
// message logged on failure, already marked for translation.
func bindOptionalListener(ctx context.Context, socketPath, failMsg string, logger *slog.Logger) (net.Listener, error) {
	if socketPath == "" {
		return nil, nil
	}

	ln, err := listenAt(ctx, socketPath, "")
	if err != nil {
		logger.Error(failMsg, logKeySocketPath, socketPath, logkey.Error, err)
		return nil, err
	}

	return ln, nil
}

// warnIgnoredLxdTLSSocketFlag logs a warning when socketPath (the value of
// an -lxd-tls-*-socket-path flag named flagName) is set but the LXD HTTPS
// listener it would attach to isn't coming up at all (LXD side disabled
// via -lxd-remote off, or -lxd-tls-addr off) — otherwise the flag is
// silently dropped, leaving an operator to guess why the socket they asked
// for never appears. A no-op when socketPath is "".
func warnIgnoredLxdTLSSocketFlag(logger *slog.Logger, flagName, socketPath string) {
	if socketPath == "" {
		return
	}

	logger.Warn(i18n.MarkForTranslation("ignoring the socket flag: the LXD HTTPS listener is off"), "flag", "-"+flagName, logKeySocketPath, socketPath)
}

// offlineGateway wraps the gateway so that, while offline, what the cache
// cannot answer is a 503, not the 502 of a failed upstream fetch.
func (cmd *pkgproxyCmd) offlineGateway(gw http.Handler) http.Handler {
	return offline.Middleware(&cmd.offlineSwitch, gw)
}

// newAdminHandler builds the admin API, sharing the offline switch the
// sides consult.
func (cmd *pkgproxyCmd) newAdminHandler(logger *slog.Logger, aptStore store.Store) *adminapi.Handler {
	return &adminapi.Handler{
		Logger:           logger,
		AptStore:         aptStore,
		Offline:          &cmd.offlineSwitch,
		OfflineStartMode: cmd.offlineMode,
		PersistOffline:   offlineModePersister(os.Getenv),
		AutoOffline:      cmd.autoOfflineName(),
	}
}

// upstreamTransport is the http.RoundTripper every side fetches from its
// upstream with: http.DefaultTransport, failing a request whose upstream
// makes no progress for -upstream-idle-timeout, and refusing every request
// while offline (see internal/offline).
func (cmd *pkgproxyCmd) upstreamTransport() http.RoundTripper {
	return cmd.offlineSwitch.Transport(&idletimeout.Transport{Base: http.DefaultTransport, Timeout: cmd.upstreamIdleTimeout})
}

// newAptHandler builds the apt caching side. Its Store is a separate
// fslocal instance rooted at an "apt" subdirectory of the cache root, so
// apt and snap each get their own top-level directory under -cache-dir
// rather than apt using the root directly — see docs/design/snap.md.
func (cmd *pkgproxyCmd) newAptHandler(logger *slog.Logger, recorder *stats.Recorder) (*proxy.Handler, error) {
	aptCacheDir := filepath.Join(cmd.cacheDir, cacheusage.AptDir)
	st, err := fslocal.New(aptCacheDir)

	if err != nil {
		logger.Error(i18n.MarkForTranslation("cannot open cache directory"), logKeyDir, aptCacheDir, logkey.Error, err)
		return nil, err
	}

	return &proxy.Handler{
		Resolver:                    cachekey.PathResolver{},
		Store:                       st,
		Origin:                      origin.NewHTTPFetcher(&http.Client{Transport: cmd.upstreamTransport()}),
		Index:                       index.NewStore(),
		RevalidateTTL:               cmd.revalidateTTL,
		MinForcedRevalidateInterval: cmd.minForcedRevalidateInterval,
		FillDrainTimeout:            cmd.fillDrainTimeout,
		Dial:                        cmd.offlineSwitch.Dial(proxy.DialContext),
		Offline:                     &cmd.offlineSwitch,
		Logger:                      logger,
		Stats:                       recorder,
	}, nil
}

// newSnapHandler builds the snap-store caching side. Its Store is a
// separate fslocal instance rooted at a "snap" subdirectory of the cache
// root, not a shared keyspace with the apt side — see docs/design/snap.md.
func (cmd *pkgproxyCmd) newSnapHandler(logger *slog.Logger, recorder *stats.Recorder) (*snapproxy.Handler, error) {
	storeURL, err := url.Parse(cmd.snapStoreURL)
	if err != nil {
		return nil, err
	}

	snapCacheDir := filepath.Join(cmd.cacheDir, cacheusage.SnapDir)
	st, err := fslocal.New(snapCacheDir)

	if err != nil {
		logger.Error(i18n.MarkForTranslation("cannot open snap cache directory"), logKeyDir, snapCacheDir, logkey.Error, err)
		return nil, err
	}

	return &snapproxy.Handler{
		Store:         st,
		StoreURL:      storeURL,
		ExternalURL:   cmd.snapExternalURL,
		Transport:     cmd.upstreamTransport(),
		RevalidateTTL: cmd.snapRevalidateTTL,
		Offline:       &cmd.offlineSwitch,
		Logger:        logger,
		Stats:         recorder,
	}, nil
}

// newGoHandler builds the go module proxy side. Its Store is a separate
// fslocal instance rooted at a "go" subdirectory of the cache root, not a
// shared keyspace with the apt/snap sides — see newAptHandler/
// newSnapHandler. The checksum database client's own lookup cache lives
// under a "sumdb" subdirectory of that, so it survives restarts without
// being mistaken for a module-content cache entry.
func (cmd *pkgproxyCmd) newGoHandler(logger *slog.Logger, recorder *stats.Recorder) (*gomodproxy.Handler, error) {
	upstream, err := url.Parse(cmd.goUpstream)
	if err != nil {
		return nil, err
	}

	goCacheDir := filepath.Join(cmd.cacheDir, cacheusage.GoDir)
	st, err := fslocal.New(goCacheDir)

	if err != nil {
		logger.Error(i18n.MarkForTranslation("cannot open the Go module cache directory"), logKeyDir, goCacheDir, logkey.Error, err)
		return nil, err
	}

	transport := cmd.upstreamTransport()

	sumdbClient, err := gomodproxy.NewSumdbClient(cmd.goSumdb, filepath.Join(goCacheDir, "sumdb"), transport, logger)
	if err != nil {
		return nil, err
	}

	return &gomodproxy.Handler{
		Store:         st,
		Upstream:      upstream,
		BasePath:      cmd.goBasePath,
		RevalidateTTL: cmd.goRevalidateTTL,
		Offline:       &cmd.offlineSwitch,
		Transport:     transport,
		Sumdb:         sumdbClient,
		Logger:        logger,
		Stats:         recorder,
	}, nil
}

// newDockerHandler builds the container registry mirror side, with its
// own fslocal.Store rooted at a "docker" subdirectory of -cache-dir. The
// returned handler is nil, not an error, when -docker-upstream off
// disabled the side — the caller must not assign it straight into the
// gateway's interface field then (see the comment on gw.Lxd).
func (cmd *pkgproxyCmd) newDockerHandler(logger *slog.Logger, recorder *stats.Recorder) (*registryproxy.Handler, error) {
	if cmd.dockerUpstream == offSentinel {
		return nil, nil
	}

	upstream, err := url.Parse(cmd.dockerUpstream)
	if err != nil {
		return nil, err
	}

	dockerCacheDir := filepath.Join(cmd.cacheDir, cacheusage.DockerDir)

	st, err := fslocal.New(dockerCacheDir)
	if err != nil {
		logger.Error(i18n.MarkForTranslation("cannot open the Docker image cache directory"), logKeyDir, dockerCacheDir, logkey.Error, err)

		return nil, err
	}

	return &registryproxy.Handler{
		Store:         st,
		Upstream:      upstream,
		RevalidateTTL: cmd.dockerRevalidateTTL,
		Offline:       &cmd.offlineSwitch,
		Transport:     cmd.upstreamTransport(),
		Logger:        logger,
		Stats:         recorder,
	}, nil
}

// lxdIndexFileName is the checkpoint file internal/lxdindex.Store reads/
// writes, directly under -cache-dir — a plain JSON snapshot, matching
// statsFileName's shape/location for the same reason (periodic-
// checkpoint persistence, not a store.Store object).
const lxdIndexFileName = "lxd-index.json"

// newLxdHandler builds the LXD simplestreams image-mirror caching side.
// Its Store is a separate fslocal instance rooted at an "lxd"
// subdirectory of the cache root, not a shared keyspace with the apt/
// snap/go sides — see newAptHandler/newSnapHandler. Returns (nil, nil,
// nil), not an error, when -lxd-remote off disabled the side entirely —
// the caller (RunFlag) must not assign a nil *lxdproxy.Handler straight
// into gateway.Handler's Lxd http.Handler field; see RunFlag's comment
// there. The returned *lxdindex.Store is handed back separately (not
// just embedded in the Handler's Lookup interface field) so RunFlag can
// start its checkpoint goroutine (see lxdindex.Store.Run) — see
// docs/design/lxd.md §17.12 for why this needs to persist across restarts
// at all: LXD's own client doesn't always re-fetch a remote's product
// catalog before requesting a blob it already trusts from an earlier
// session, so an in-memory-only Lookup wrongly 404s a blob this proxy
// had already legitimately verified once, right after every restart.
func (cmd *pkgproxyCmd) newLxdHandler(logger *slog.Logger, recorder *stats.Recorder) (*lxdproxy.Handler, *lxdindex.Store, error) {
	remotes, err := resolveLxdRemotes(cmd.lxdRemotes)
	if err != nil {
		return nil, nil, err
	}

	if remotes == nil {
		return nil, nil, nil
	}

	lxdCacheDir := filepath.Join(cmd.cacheDir, lxdCacheSubdir)
	st, err := fslocal.New(lxdCacheDir)

	if err != nil {
		logger.Error(i18n.MarkForTranslation("cannot open the LXD image cache directory"), logKeyDir, lxdCacheDir, logkey.Error, err)
		return nil, nil, err
	}

	lxdIndex, err := lxdindex.Open(filepath.Join(cmd.cacheDir, lxdIndexFileName), logger)
	if err != nil {
		logger.Error(i18n.MarkForTranslation("cannot open the saved hashes of LXD image files"), logkey.Error, err)
		return nil, nil, err
	}

	return &lxdproxy.Handler{
		Store:         st,
		Remotes:       remotes,
		BasePath:      cmd.lxdBasePath,
		RevalidateTTL: cmd.lxdRevalidateTTL,
		Offline:       &cmd.offlineSwitch,
		Transport:     cmd.upstreamTransport(),
		Lookup:        lxdIndex,
		Logger:        logger,
		Stats:         recorder,
	}, lxdIndex, nil
}

// newLxdTLSServer builds the second listener dedicated to serving the
// LXD side over HTTPS (see the -lxd-tls-addr flag's doc string and
// lxdtls.go's package doc comment for why this listener exists at all:
// lxc's own client refuses a plain http:// simplestreams remote, unlike
// every other pkgproxy side). handler is the same gateway.Handler the
// plain listener serves — only Lxd-shaped requests are ever expected
// here in practice, but there's no reason to restrict it further. cert
// is already loaded/generated by the caller (RunFlag), which also needs
// it to serve lxdCertDownloadPath on the plain listener.
//
// Binds via listenAt, same as the plain listener: a UNIX socket at
// -lxd-tls-socket-path if set, plain TCP on -lxd-tls-addr otherwise. This
// lets a bundling consumer (e.g. image-garden, bridging this into QEMU
// guests over guestfwd's unix: form) avoid ever binding a host TCP port
// for the LXD side at all — see gitlab.com/zygoon/pkgproxy#18.
func (cmd *pkgproxyCmd) newLxdTLSServer(ctx context.Context, handler http.Handler, cert tls.Certificate, logger *slog.Logger) (*http.Server, net.Listener, error) {
	ln, err := listenAt(ctx, cmd.lxdTLSSocketPath, cmd.lxdTLSAddr)
	if err != nil {
		logger.Error(i18n.MarkForTranslation("cannot listen for LXD over HTTPS"), logKeyAddr, cmd.lxdTLSAddr, logKeySocketPath, cmd.lxdTLSSocketPath, logkey.Error, err)
		return nil, nil, err
	}

	server := &http.Server{
		Addr:              cmd.lxdTLSAddr,
		Handler:           handler,
		TLSConfig:         &tls.Config{Certificates: []tls.Certificate{cert}},
		ReadHeaderTimeout: cmd.readHeaderTimeout,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}

	return server, ln, nil
}

// runServer serves server on ln until it fails or ctx is canceled, in
// which case it drains in-flight requests via Shutdown before returning.
func (cmd *pkgproxyCmd) runServer(ctx context.Context, server *http.Server, ln net.Listener, logger *slog.Logger) error {
	return cmd.runServing(ctx, server, logger, func() error { return server.Serve(ln) })
}

// runTLSServer is runServer's counterpart for the LXD HTTPS listener:
// server.TLSConfig already carries the certificate (see
// newLxdTLSServer), so ServeTLS needs no cert/key file paths of its own.
func (cmd *pkgproxyCmd) runTLSServer(ctx context.Context, server *http.Server, ln net.Listener, logger *slog.Logger) error {
	return cmd.runServing(ctx, server, logger, func() error { return server.ServeTLS(ln, "", "") })
}

// runServing runs serve (a blocking Serve/ServeTLS call already bound to
// its listener) until it fails or ctx is canceled, in which case it
// drains server's in-flight requests via Shutdown before returning —
// the shared shutdown logic behind runServer and runTLSServer.
func (cmd *pkgproxyCmd) runServing(ctx context.Context, server *http.Server, logger *slog.Logger, serve func() error) error {
	errCh := make(chan error, 1)

	go func() { errCh <- serve() }()

	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}

		return err

	case <-ctx.Done():
		logger.Info(i18n.MarkForTranslation("shutting down"), "grace", cmd.shutdownGrace)

		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cmd.shutdownGrace)
		defer cancel()

		if err := server.Shutdown(shutdownCtx); err != nil {
			return err
		}

		return nil
	}
}

func (cmd *pkgproxyCmd) Run(ctx context.Context, args []string) error {
	return flagcmd.MakeCmd(cmd).Run(ctx, args)
}

// info returns what the stats API's /pkgproxy/v1/info reports about this daemon:
// the addresses pkgproxyctl's setup commands should point clients at, and
// whether "pkgproxyctl open" has a setup page to open.
// lxdTLS is whether the LXD HTTPS side is actually served.
func (cmd *pkgproxyCmd) info(lxdTLS bool) statsapi.Info {
	info := statsapi.Info{Addr: cmd.addr, LXDTLSAddr: offSentinel, SetupPage: cmd.setupPage, Version: pkgproxyVersion()}
	if lxdTLS {
		info.LXDTLSAddr = cmd.lxdTLSAddr
	}

	return info
}

// Names of the two flags that choose the offline mode.
const (
	offlineFlagName     = "offline"
	offlineModeFlagName = "offline-mode"
)

// resolveOfflineMode settles the mode -offline and -offline-mode chose,
// whether from the command line or from PKGPROXY_OFFLINE and
// PKGPROXY_OFFLINE_MODE: either alone decides, and both together must name
// the same mode. Otherwise which one won would depend on the order of the
// flags, or on the alphabetical order the environment is applied in.
func (cmd *pkgproxyCmd) resolveOfflineMode(fl *flag.FlagSet) error {
	var shorthandSet, modeSet bool

	fl.Visit(func(f *flag.Flag) {
		switch f.Name {
		case offlineFlagName:
			shorthandSet = true
		case offlineModeFlagName:
			modeSet = true
		}
	})

	if !shorthandSet {
		return nil
	}

	if modeSet && cmd.offlineShorthand != cmd.offlineMode {
		return l10n.D.Errorf("cannot use \"-offline=%t\" with \"-offline-mode %s\": \"-offline=%t\" means \"-offline-mode %s\"",
			cmd.offlineShorthand == offline.ModeOffline, cmd.offlineMode, cmd.offlineShorthand == offline.ModeOffline, cmd.offlineShorthand)
	}

	cmd.offlineMode = cmd.offlineShorthand

	return nil
}

// autoOfflineFlagName is the flag that follows the machine's network.
const autoOfflineFlagName = "auto-offline"

// autoOfflineName is the -auto-offline trigger as the admin API reports
// it: "" when it is off.
func (cmd *pkgproxyCmd) autoOfflineName() string {
	return cmd.autoOffline.String()
}

// defaultAutoOffline is the -auto-offline trigger the daemon follows
// unless told otherwise: the network on Linux, so a machine that loses it
// is served from the cache with no setup, and none elsewhere, where no
// trigger works and the daemon would refuse to start.
func defaultAutoOffline() hostnet.Trigger {
	if runtime.GOOS == "linux" {
		return hostnet.TriggerNetwork
	}

	return hostnet.TriggerOff
}

// autoOfflineFlag is the -auto-offline flag's value: a trigger's name,
// checked by Set. It is a string, not a hostnet.Trigger, so that the help
// shows the default, which depends on the OS, quoted like that of other
// string flags.
type autoOfflineFlag string

func (f *autoOfflineFlag) String() string {
	if f == nil {
		return ""
	}

	return string(*f)
}

func (f *autoOfflineFlag) Set(s string) error {
	t, err := hostnet.ParseTrigger(s)
	if err != nil {
		return err
	}

	*f = autoOfflineFlag(t.String())

	return nil
}

// offlineModeFlag is the -offline-mode flag's value.
type offlineModeFlag offline.Mode

func (f *offlineModeFlag) String() string {
	if f == nil {
		return offline.ModeNever.String()
	}

	return offline.Mode(*f).String()
}

func (f *offlineModeFlag) Set(s string) error {
	m, err := offline.ParseMode(s)
	if err != nil {
		return err
	}

	*f = offlineModeFlag(m)

	return nil
}
