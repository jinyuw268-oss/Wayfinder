// Command wayfinder 是 Wayfinder（寻路）的单一服务进程:内嵌前端、提供 REST / WebSocket 接口,
// 并按登记的模块驱动内核。
//
// 用法:
//
//	wayfinder [serve] [--listen :2026] [--data DIR] [--run DIR] [--kernel-bin PATH]
//	wayfinder version
//	wayfinder <子命令> [参数]   (各功能包经 ports.RegisterCommand 登记)
//
// 参数也可用环境变量给出:WAYFINDER_LISTEN、WAYFINDER_DATA、WAYFINDER_RUN、
// WAYFINDER_KERNEL_BIN、WAYFINDER_LOG(debug / info / warn / error)。
// 本文件与 features.go 是契约文件:改动需同步 contracts.lock。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
	_ "time/tzdata" // OpenWrt 一般没有 zoneinfo,内嵌时区数据以支持面板时区设置

	"wayfinder/internal/buildinfo"
	"wayfinder/internal/httpserver"
	"wayfinder/internal/ports"
	"wayfinder/internal/runtime"
	"wayfinder/web"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "wayfinder:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	name := "serve"
	if len(args) > 0 && len(args[0]) > 0 && args[0][0] != '-' {
		name, args = args[0], args[1:]
	}
	switch name {
	case "serve":
		return serve(args)
	case "version":
		m := buildinfo.Meta()
		fmt.Printf("wayfinder %s (commit %s, built %s, %s)\n", m.Version, orDash(m.Commit), orDash(m.BuildTime), m.GoVersion)
		return nil
	case "help", "-h", "--help":
		usage()
		return nil
	}
	for _, c := range ports.Commands() {
		if c.Name == name {
			fs := newFlags("wayfinder " + name)
			opts := bindPaths(fs)
			if err := fs.Parse(args); err != nil {
				return err
			}
			env := newEnv(opts, ports.NewHub())
			return c.Run(context.Background(), env, fs.Args())
		}
	}
	usage()
	return fmt.Errorf("unknown command %q", name)
}

type pathOpts struct {
	listen, data, run, kernelBin *string
}

func newFlags(name string) *flag.FlagSet {
	return flag.NewFlagSet(name, flag.ContinueOnError)
}

func bindPaths(fs *flag.FlagSet) pathOpts {
	return pathOpts{
		listen:    fs.String("listen", envOr("WAYFINDER_LISTEN", ":2026"), "监听地址"),
		data:      fs.String("data", envOr("WAYFINDER_DATA", "/opt/wayfinder/data"), "持久数据目录（数据盘上）"),
		run:       fs.String("run", envOr("WAYFINDER_RUN", "/var/run/wayfinder"), "运行时目录"),
		kernelBin: fs.String("kernel-bin", envOr("WAYFINDER_KERNEL_BIN", "/opt/wayfinder/bin/kernel"), "内核可执行文件"),
	}
}

func newEnv(o pathOpts, hub *ports.Hub) *ports.Env {
	return &ports.Env{
		Hub: hub,
		Paths: ports.Paths{
			DataDir:    *o.data,
			RunDir:     *o.run,
			KernelBin:  *o.kernelBin,
			KernelDir:  filepath.Join(*o.data, "kernel"),
			RuleSetDir: filepath.Join(*o.data, "rulesets"),
		},
		Logger: newLogger(),
	}
}

func serve(args []string) error {
	return serveWithStrictSources(args, strictLocalSources{})
}

func serveWithStrictSources(args []string, sources strictLocalSources) error {
	fs := newFlags("wayfinder serve")
	opts := bindPaths(fs)
	strictGateway := fs.Bool("strict-gateway-preview", false, "启用仅回环可用的网关只读快照")
	strictChecks := fs.Bool("strict-network-check-local", false, "仅回环；须有可信固定出站")
	fieldLive := fs.Bool("strict-field-live", false, "启用三方独立本机观察器与受保护终端回执")
	pairLive := fs.Bool("strict-pair-live", false, "启用本地批准的双出口测量与独立核验")
	strictProfile := fs.String("strict-network-fixed-profile", "", "trusted local fixed network measurement profile (JSON)")
	domainConsole := fs.Bool("strict-domain-console", false, "启用 Linux 私有管理终端审核与固定轮次 DNS 观察，须指定本机固定配置")
	if err := fs.Parse(args); err != nil {
		return err
	}
	preview, err := strictGatewayPreviewConfig(*strictGateway, *opts.listen)
	if err != nil {
		return err
	}
	if *fieldLive || *pairLive {
		if !*strictChecks || !strictNetworkListenAllowed(*opts.listen) || *strictProfile == "" {
			return errors.New("受信现场来源必须显式指定回环和固定配置")
		}
		release, setupErr := configureStrictLiveSources(&sources, *opts.run, *opts.kernelBin, *strictProfile, *fieldLive, *pairLive)
		if setupErr != nil {
			return setupErr
		}
		defer release()
	}
	hub, err := newStrictServeHub(*strictChecks, *opts.listen, *strictProfile, sources)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var console *strictDomainConsole
	if *domainConsole {
		if !*strictChecks || !strictNetworkListenAllowed(*opts.listen) || *strictProfile == "" || sources.domainReview != nil || sources.domainObservation != nil {
			return errStrictDomainLocalHost
		}
		console, err = openStrictDomainConsole(ctx, hub)
		if err != nil {
			return err
		}
		defer console.close()
	}
	env := newEnv(opts, hub)
	// 模块与 httpserver 直接持有 env.Logger,不经默认 logger:在这里包一层,info 及以上的面板日志
	// 才会进实时态模块的最近日志(模块未启动时只转发)。子命令不启动模块,没有最近日志可写,不包。
	env.Logger = slog.New(runtime.NewLogTee(env.Logger.Handler(), hub))
	slog.SetDefault(env.Logger)
	ports.Provide[ports.Bus](hub, ports.NewBus())

	ctx = ports.WithHub(ctx, hub)

	started, err := startModules(ctx, env)
	defer stopModules(env.Logger, started)
	if err != nil {
		return err
	}

	checks, err := strictNetworkCheckConfig(*strictChecks, *opts.listen, hub)
	if err != nil {
		return err
	}
	assets, ok := web.Assets()
	if !ok {
		env.Logger.Warn("web assets not built; UI paths will answer 503")
	}
	srv := &http.Server{
		Addr:              *opts.listen,
		Handler:           httpserver.New(httpserver.Config{Hub: hub, Assets: assets, Logger: env.Logger, StrictGatewayPreview: preview, StrictNetworkPreview: checks}),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		BaseContext:       httpserver.BaseContext(hub),
	}
	ln, err := net.Listen("tcp", *opts.listen)
	if err != nil {
		return err
	}
	if console != nil {
		if err := console.start(ctx); err != nil {
			_ = ln.Close()
			return err
		}
		defer console.close()
	}
	env.Logger.Info("wayfinder listening", "addr", ln.Addr().String(), "version", buildinfo.Version)

	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
		env.Logger.Info("shutting down")
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}
	return nil
}

func startModules(ctx context.Context, env *ports.Env) ([]ports.Module, error) {
	var started []ports.Module
	for _, m := range ports.Modules() {
		if err := m.Start(ctx, env); err != nil {
			return started, fmt.Errorf("module %s: %w", m.Name, err)
		}
		started = append(started, m)
		env.Logger.Debug("module started", "module", m.Name)
	}
	return started, nil
}

func stopModules(log *slog.Logger, started []ports.Module) {
	for i := len(started) - 1; i >= 0; i-- {
		m := started[i]
		if m.Stop == nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if err := m.Stop(ctx); err != nil {
			log.Warn("module stop failed", "module", m.Name, "err", err)
		}
		cancel()
	}
}

func newLogger() *slog.Logger {
	var level slog.Level
	if err := level.UnmarshalText([]byte(envOr("WAYFINDER_LOG", "info"))); err != nil {
		level = slog.LevelInfo
	}
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: wayfinder [serve] [--listen ADDR] [--data DIR] [--run DIR] [--kernel-bin PATH]")
	fmt.Fprintln(os.Stderr, "       wayfinder version")
	for _, c := range ports.Commands() {
		fmt.Fprintf(os.Stderr, "       wayfinder %s    %s\n", c.Name, c.Summary)
	}
}
