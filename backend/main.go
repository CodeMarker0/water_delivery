package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/CodeMarker0/water_delivery/backend/internal/api"
	"github.com/CodeMarker0/water_delivery/backend/internal/config"
	"github.com/CodeMarker0/water_delivery/backend/internal/shop"
	"github.com/CodeMarker0/water_delivery/backend/internal/storage"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

func main() {
	var opts config.Options
	var imageSync string
	flag.StringVar(&opts.File, "c", "", "YAML configuration file (optional)")
	flag.StringVar(&opts.Addr, "addr", "", "override HTTP listen address, e.g. 127.0.0.1:8090")
	flag.StringVar(&opts.LogLevel, "log-level", "", "override log level (debug, info, warn, error)")
	flag.StringVar(&imageSync, "sync-product-images", "", "copy or check referenced product images (push, pull, verify), then exit")
	initOwner := flag.Bool("init-owner", false, "bind the first owner from standard input, then exit")
	flag.Parse()
	if flag.NArg() != 0 || (*initOwner && imageSync != "") {
		flag.Usage()
		os.Exit(2)
	}
	var owner string
	if *initOwner {
		fmt.Fprintln(os.Stderr, "请核对并输入首位老板在小程序中的 12 位会员编号")
		line, err := bufio.NewReader(io.LimitReader(os.Stdin, 64)).ReadString('\n')
		owner = strings.ToUpper(strings.TrimSpace(line))
		if (err != nil && !errors.Is(err, io.EOF)) || len(owner) != 12 {
			slog.Error("invalid member code")
			os.Exit(2)
		}
	}
	if err := run(opts, imageSync, owner); err != nil {
		slog.Error("water delivery API stopped", "error", err)
		os.Exit(1)
	}
}

func run(opts config.Options, imageSync, owner string) error {
	cfg, err := config.Load(opts)
	if err != nil {
		return err
	}
	var output io.Writer = os.Stderr
	if cfg.LogPath != "" {
		if err := os.MkdirAll(cfg.LogPath, 0750); err != nil {
			return err
		}
		file, err := os.OpenFile(filepath.Join(cfg.LogPath, "water.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		defer file.Close()
		output = io.MultiWriter(os.Stderr, file)
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(output, &slog.HandlerOptions{Level: cfg.LogLevel})))
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	startup, stop := context.WithTimeout(ctx, 15*time.Second)
	defer stop()
	db, err := storage.Open(startup, cfg.DBDriver, cfg.DBDSN)
	if err != nil {
		return err
	}
	pool, _ := db.DB()
	defer pool.Close()
	pool.SetMaxOpenConns(cfg.MaxOpenConns)
	pool.SetMaxIdleConns(cfg.MaxIdleConns)
	if owner != "" {
		if cfg.AuthMode != "wechat" {
			return errors.New("owner initialization requires wechat mode")
		}
		if err := shop.New(db).BootstrapOwner(startup, owner); err != nil {
			return errors.New("owner not initialized, check the station, membership and existing owner")
		}
		slog.Info("initial owner bound")
		return nil
	}
	if imageSync != "" {
		stop()
		count, err := api.SyncProductImages(ctx, cfg, db, imageSync)
		slog.Info("product image sync", "operation", imageSync, "completed", count)
		return err
	}
	cache := redis.NewClient(&redis.Options{
		Addr: cfg.RedisAddr, Password: cfg.RedisPassword, DB: cfg.RedisDB,
		DialTimeout: 3 * time.Second, ReadTimeout: 2 * time.Second, WriteTimeout: 2 * time.Second,
		ContextTimeoutEnabled: true, MaxRetries: 1,
	})
	defer cache.Close()
	if err = cache.Ping(startup).Err(); err != nil {
		return errors.New("Redis not reachable, check REDIS_ADDR and REDIS_PASSWORD")
	}
	if cfg.Migrate {
		if err = shop.Migrate(db.WithContext(startup)); err != nil {
			return err
		}
	} else if err = shop.InstallStation(db.WithContext(startup)); err != nil {
		return errors.New("station table initialization failed")
	}
	if cfg.Seed {
		if err = shop.Seed(db.WithContext(startup)); err != nil {
			return err
		}
	}
	if _, err = shop.New(db).Catalog(startup); err != nil {
		return errors.New("catalog unavailable, check the database schema or set AUTO_MIGRATE=true")
	}
	stop()
	gin.SetMode(cfg.GinMode)
	handler, err := api.Runtime(ctx, cfg, shop.New(db), cache)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Addr: cfg.HTTPAddr, Handler: handler,
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 12 * time.Second,
		WriteTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16384,
	}
	exited := make(chan error, 1)
	go func() { exited <- srv.ListenAndServe() }()
	slog.Info("water delivery API", "address", cfg.HTTPAddr, "database", cfg.DBDriver, "auth", cfg.AuthMode)
	select {
	case err = <-exited:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdown, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		return srv.Shutdown(shutdown)
	}
}
