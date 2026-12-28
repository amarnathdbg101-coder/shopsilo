// Package utils contains common project helpers and configuration loading.
package utils

import (
	"github.com/amarnathdbg101-coder/gox/envx"
)

type Config struct {
	Port          string   `env:"PORT,required,default=8080"`
	HTTPNetwork   string   `env:"HTTP_NETWORK"`
	DBURL         string   `env:"DATABASE_URL,required"`
	Jwt           string   `env:"JWT_SECRET,required"`
	Bucket        string   `env:"R2_BUCKET,required"`
	AccessKey     string   `env:"R2_ACCESS_KEY,required"`
	SecretKey     string   `env:"R2_SECRET_KEY,required"`
	Endpoint      string   `env:"R2_ENDPOINT,required"`
	PublicURL     string   `env:"R2_PUBLIC_URL"`
	GeminiAPIKeys []string `env:"GEMINI_API_KEYS"`
}

func MustLoad() (Config, error) {
	var cfg Config
	_ = envx.LoadFile()
	err := envx.Load(&cfg)
	return cfg, err
}
