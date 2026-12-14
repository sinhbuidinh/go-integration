package config

import (
	"fmt"
	"log/slog"
	"net"
	"os"
	"strconv"
	"strings"
)

type API struct {
	Address  string
	LogLevel slog.Level
}

func LoadAPI() (API, error) {
	level, err := LoadLogLevel()
	if err != nil {
		return API{}, err
	}

	host := envOrDefault("HTTP_HOST", "127.0.0.1")
	if host == "" || strings.ContainsAny(host, " /\t\r\n[]") ||
		(strings.Contains(host, ":") && net.ParseIP(host) == nil) {
		return API{}, fmt.Errorf("HTTP_HOST must be a hostname or an unbracketed IP address")
	}

	port := envOrDefault("HTTP_PORT", "8080")
	number, err := strconv.ParseUint(port, 10, 16)
	if err != nil || number == 0 {
		return API{}, fmt.Errorf("HTTP_PORT must be an integer from 1 to 65535")
	}

	return API{Address: net.JoinHostPort(host, strconv.FormatUint(number, 10)), LogLevel: level}, nil
}

func LoadLogLevel() (slog.Level, error) {
	switch strings.ToUpper(envOrDefault("LOG_LEVEL", "INFO")) {
	case "DEBUG":
		return slog.LevelDebug, nil
	case "INFO":
		return slog.LevelInfo, nil
	case "WARN":
		return slog.LevelWarn, nil
	case "ERROR":
		return slog.LevelError, nil
	default:
		return 0, fmt.Errorf("LOG_LEVEL must be DEBUG, INFO, WARN, or ERROR")
	}
}

func envOrDefault(key, fallback string) string {
	value, present := os.LookupEnv(key)
	if !present {
		return fallback
	}
	return value
}
