package config

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

type Config struct {
	MinimaxAPIKey string
	MinimaxModel  string
	MinimaxURL    string

	SheetID   string
	SheetName string

	GoogleCredentials string
	WADBPath          string

	DebounceWindow time.Duration
}

func Load() (*Config, error) {
	cfg := &Config{
		MinimaxAPIKey:     os.Getenv("MINIMAX_API_KEY"),
		MinimaxModel:      getenv("MINIMAX_MODEL", "MiniMax-M3"),
		MinimaxURL:        getenv("MINIMAX_URL", "https://api.minimax.io/v1/chat/completions"),
		SheetID:           os.Getenv("SHEET_ID"),
		SheetName:         getenv("SHEET_NAME", "Leads"),
		GoogleCredentials: os.Getenv("GOOGLE_APPLICATION_CREDENTIALS"),
		WADBPath:          getenv("WA_DB_PATH", "data/whatsmeow.db"),
		DebounceWindow:    4 * time.Second,
	}

	if v := os.Getenv("DEBOUNCE_SECONDS"); v != "" {
		secs, err := strconv.Atoi(v)
		if err != nil {
			return nil, fmt.Errorf("DEBOUNCE_SECONDS: %w", err)
		}
		cfg.DebounceWindow = time.Duration(secs) * time.Second
	}

	if cfg.MinimaxAPIKey == "" {
		return nil, fmt.Errorf("MINIMAX_API_KEY is required")
	}
	if cfg.SheetID == "" {
		return nil, fmt.Errorf("SHEET_ID is required")
	}
	if cfg.GoogleCredentials == "" {
		return nil, fmt.Errorf("GOOGLE_APPLICATION_CREDENTIALS is required")
	}

	return cfg, nil
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
