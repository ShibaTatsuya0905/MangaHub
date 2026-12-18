package main

import (
	"flag"
	"log"

	"mangahub/internal/config"
	"mangahub/internal/tui"
)

func main() {
	cfg := config.Load()
	sessionID := flag.String("session", "", "optional session ID for distinguishing TUI instances")
	flag.Parse()

	app := tui.NewApp(cfg, *sessionID)
	if err := app.Run(); err != nil {
		log.Fatalf("[TUI] exited with error: %v", err)
	}
}
