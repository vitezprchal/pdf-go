package config

import (
	"os"
	"strconv"
)

type Config struct {
	Server struct {
		Port string
		Host string
		Mode string
	}
	Qdrant struct {
		URL      string
		APIKey   string
		Port     int
		UseTLS   bool
	}
	OpenAI struct {
		APIKey string
	}
}


func LoadConfig() (*Config, error) {
	config := &Config{}

	config.Server.Port = getEnvOrDefault("SERVER_PORT", "8080")
	config.Server.Host = getEnvOrDefault("SERVER_HOST", "0.0.0.0")
	config.Server.Mode = getEnvOrDefault("GIN_MODE", "debug")

	config.Qdrant.URL = getEnvOrDefault("QDRANT_URL", "")
	config.Qdrant.APIKey = getEnvOrDefault("QDRANT_API_KEY", "")
	config.Qdrant.Port = getEnvIntOrDefault("QDRANT_PORT", 6334)
	config.Qdrant.UseTLS = getEnvBoolOrDefault("QDRANT_USE_TLS", true)

	config.OpenAI.APIKey = getEnvOrDefault("OPENAI_API_KEY", "")

	return config, nil
}

func getEnvOrDefault(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

func getEnvIntOrDefault(key string, defaultValue int) int {
	if value := os.Getenv(key); value != "" {
		if intValue, err := strconv.Atoi(value); err == nil {
			return intValue
		}
	}
	return defaultValue
}

func getEnvBoolOrDefault(key string, defaultValue bool) bool {
	if value := os.Getenv(key); value != "" {
		if boolValue, err := strconv.ParseBool(value); err == nil {
			return boolValue
		}
	}
	return defaultValue
} 