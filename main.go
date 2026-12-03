package main

import (
	"context"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	ssoapi "github.com/Hacinsl/ssoAPI"
	"github.com/Hacinsl/ssoServer/config"
	"github.com/Hacinsl/ssoServer/logger"
)

func main() {
	if config.C == nil {
		logger.Error("Failed to get config, exiting...")
		return
	}

	logger.Level = config.C.LogLevel
	ssoapi.LogLevel = config.C.LogLevel

	logger.Info("Checking Playwright environment...")
	ssoapi.EnsureEnvironment(ssoapi.EnsureOptions{AutoInstall: true, WithDeps: true, Verbose: config.C.LogLevel >= logger.LevelInfo})

	srv := &http.Server{
		Addr:              ":" + strconv.Itoa(config.C.ListenPort),
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	// 监听 SIGINT 与 SIGTERM 信号。
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)

	go func() {
		logger.Info("Listening on %s.", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Error("Failed to listen on %s: %v.", srv.Addr, err)
			sig <- syscall.SIGTERM // 服务起不来作为被 SIGTERM 退出。
		}
	}()

	<-sig
	logger.Info("Exit signal received, shutting down gracefully.")

	// 接收到信号后停止接收新连接，在15s让现有连接处理完毕。
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		logger.Warn("Graceful shutdown failed, saving config anyway: %v.", err)
	}

	config.C.Update()
	logger.Info("Config saved to %q.", config.FileName)
}
