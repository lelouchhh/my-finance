package main

import (
	"log"
	"os"
	_ "time/tzdata" // embed timezone database (required on Windows)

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

	token := os.Getenv("TELEGRAM_TOKEN")
	if token == "" {
		log.Fatal("TELEGRAM_TOKEN env variable is not set")
	}

	h, err := bot.New(token, svc, cfg)
	if err != nil {
		log.Fatalf("init bot: %v", err)
	}

	log.Println("Bot started")
	h.Run()
}
