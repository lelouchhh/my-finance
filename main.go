package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"
	_ "time/tzdata" // embed timezone database (required on Windows/Docker)

	"finance/bot"
	"finance/config"
	"finance/service"
	"finance/storage"
)

func main() {
	cfg, err := config.Load("config.yaml")
	if err != nil {
		log.Fatalf("load config: %v", err)
	}

	store := storage.NewJSONStorage("data")

	svc, err := service.New(store, cfg)
	if err != nil {
		log.Fatalf("init service: %v", err)
	}

	// token := os.Getenv("TELEGRAM_TOKEN")
	token := "8617420024:AAH85hWYG1RC_mza9I2NJA99PztBoCs9T2s"
	if token == "" {
		log.Fatal("TELEGRAM_TOKEN env variable is not set")
	}

	h, err := bot.New(token, svc, cfg)
	if err != nil {
		log.Fatalf("init bot: %v", err)
	}

	// Graceful shutdown context.
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
		<-sig
		log.Println("Shutting down...")
		// StopReceivingUpdates closes the updates channel immediately,
		// so h.Run()'s for-range exits without waiting for the 60s long-poll timeout.
		h.Bot().StopReceivingUpdates()
		cancel()
	}()

	// Start daily report scheduler in background.
	scheduler := bot.NewScheduler(h.Bot(), svc)
	go scheduler.Start(ctx, cfg.ReportTime)

	log.Println("Bot started")
	h.Run()
}
