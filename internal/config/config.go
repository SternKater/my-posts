package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

type Config struct {
	RedisConnStr string

	RateLimit              int
	RateLimitWindowSeconds int
	RateLimiterScriptPath  string
	RedisScriptLoadTimeout time.Duration

	BruteForceLimit          int
	BruteForceWindowSeconds  int
	BruteForceCleanupTimeout time.Duration

	JWTSecret                   string
	AuthAccessTokenTTL          time.Duration
	AuthRefreshTokenTTL         time.Duration
	AuthRefreshTokenGracePeriod time.Duration
	AuthBcryptCost              int

	PostgresConnStr string

	PostDefaultPageSize int
	PostMaxPageSize     int

	GRPCAddr string
	HTTPAddr string
}

func Load() (*Config, error) {
	cfg := &Config{}
	var err error

	// Redis
	cfg.RedisConnStr, err = requiredEnv("REDIS_CONN_STR")
	if err != nil {
		return nil, err
	}

	cfg.RedisScriptLoadTimeout, err = requiredEnvDuration("REDIS_SCRIPT_LOAD_TIMEOUT")
	if err != nil {
		return nil, err
	}

	// Rate limiter
	cfg.RateLimit, err = requiredEnvInt("RATE_LIMIT")
	if err != nil {
		return nil, err
	}

	cfg.RateLimitWindowSeconds, err = requiredEnvInt("RATE_LIMIT_WINDOW_SECONDS")
	if err != nil {
		return nil, err
	}

	cfg.RateLimiterScriptPath, err = requiredEnv("RATE_LIMITER_SCRIPT_PATH")
	if err != nil {
		return nil, err
	}

	// Brute-force limiter
	cfg.BruteForceLimit, err = requiredEnvInt("BRUTE_FORCE_LIMIT")
	if err != nil {
		return nil, err
	}

	cfg.BruteForceWindowSeconds, err = requiredEnvInt("BRUTE_FORCE_WINDOW_SECONDS")
	if err != nil {
		return nil, err
	}

	cfg.BruteForceCleanupTimeout, err = requiredEnvDuration("BRUTE_FORCE_CLEANUP_TIMEOUT")
	if err != nil {
		return nil, err
	}

	// Auth
	cfg.JWTSecret, err = requiredEnv("JWT_SECRET")
	if err != nil {
		return nil, err
	}

	cfg.AuthAccessTokenTTL, err = requiredEnvDuration("AUTH_ACCESS_TOKEN_TTL")
	if err != nil {
		return nil, err
	}

	cfg.AuthRefreshTokenTTL, err = requiredEnvDuration("AUTH_REFRESH_TOKEN_TTL")
	if err != nil {
		return nil, err
	}

	cfg.AuthRefreshTokenGracePeriod, err = requiredEnvDuration("AUTH_REFRESH_TOKEN_GRACE_PERIOD")
	if err != nil {
		return nil, err
	}
	if cfg.AuthRefreshTokenGracePeriod < 5*time.Second || cfg.AuthRefreshTokenGracePeriod > 10*time.Second {
		return nil, errors.New("[CONFIG]: AUTH_REFRESH_TOKEN_GRACE_PERIOD must be between 5s and 10s")
	}

	cfg.AuthBcryptCost, err = requiredEnvInt("AUTH_BCRYPT_COST")
	if err != nil {
		return nil, err
	}

	if cfg.AuthBcryptCost < bcrypt.MinCost || cfg.AuthBcryptCost > bcrypt.MaxCost {
		return nil, fmt.Errorf(
			"[CONFIG]: AUTH_BCRYPT_COST must be between %d and %d",
			bcrypt.MinCost,
			bcrypt.MaxCost,
		)
	}

	// PostgreSQL
	cfg.PostgresConnStr, err = requiredEnv("POSTGRES_CONN_STR")
	if err != nil {
		return nil, err
	}

	// Pagination
	cfg.PostDefaultPageSize, err = envIntOrDefault("POST_DEFAULT_PAGE_SIZE", 20)
	if err != nil {
		return nil, err
	}

	cfg.PostMaxPageSize, err = envIntOrDefault("POST_MAX_PAGE_SIZE", 100)
	if err != nil {
		return nil, err
	}

	if cfg.PostDefaultPageSize > cfg.PostMaxPageSize {
		return nil, errors.New(
			"[CONFIG]: POST_DEFAULT_PAGE_SIZE must not exceed POST_MAX_PAGE_SIZE",
		)
	}

	// Server
	cfg.GRPCAddr, err = requiredEnv("GRPC_ADDR")
	if err != nil {
		return nil, err
	}
	cfg.HTTPAddr, err = requiredEnv("HTTP_ADDR")
	if err != nil {
		return nil, err
	}

	return cfg, nil
}

func requiredEnv(name string) (string, error) {
	value := os.Getenv(name)

	if strings.TrimSpace(value) == "" {
		return "", fmt.Errorf("[CONFIG]: %s is required", name)
	}

	return value, nil
}

func requiredEnvInt(name string) (int, error) {
	value, err := requiredEnv(name)
	if err != nil {
		return 0, err
	}

	parsed, err := strconv.ParseInt(strings.TrimSpace(value), 10, 32)
	if err != nil || parsed <= 0 {
		return 0, fmt.Errorf("[CONFIG]: %s must be a positive int32", name)
	}

	return int(parsed), nil
}

func requiredEnvDuration(name string) (time.Duration, error) {
	value, err := requiredEnv(name)
	if err != nil {
		return 0, err
	}

	parsed, err := time.ParseDuration(strings.TrimSpace(value))
	if err != nil || parsed <= 0 {
		return 0, fmt.Errorf("[CONFIG]: %s must be a positive duration", name)
	}

	return parsed, nil
}

func envIntOrDefault(name string, defaultValue int) (int, error) {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return defaultValue, nil
	}

	parsed, err := strconv.ParseInt(value, 10, 32)
	if err != nil || parsed <= 0 {
		return 0, fmt.Errorf("[CONFIG]: %s must be a positive int32", name)
	}

	return int(parsed), nil
}
