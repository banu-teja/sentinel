// Package config handles loading and hot-reloading of Sentinel configuration.
package config

import (
	"fmt"
	"time"

	"github.com/spf13/viper"
)

// Config is the root configuration for the Sentinel service.
type Config struct {
	Server  ServerConfig  `mapstructure:"server"`
	Redis   RedisConfig   `mapstructure:"redis"`
	Cache   CacheConfig   `mapstructure:"cache"`
	Metrics MetricsConfig `mapstructure:"metrics"`
	Tracing TracingConfig `mapstructure:"tracing"`
	Policies []PolicyConfig `mapstructure:"policies"`
}

// ServerConfig holds gRPC server configuration.
type ServerConfig struct {
	// Port is the gRPC server listen port.
	Port int `mapstructure:"port"`

	// MetricsPort is the HTTP port for Prometheus metrics.
	MetricsPort int `mapstructure:"metrics_port"`

	// GracefulShutdownTimeout is how long to wait for in-flight requests on shutdown.
	GracefulShutdownTimeout time.Duration `mapstructure:"graceful_shutdown_timeout"`

	// MaxRecvMsgSize is the maximum message size the server can receive (bytes).
	MaxRecvMsgSize int `mapstructure:"max_recv_msg_size"`

	// MaxConcurrentStreams limits concurrent streams per connection.
	MaxConcurrentStreams uint32 `mapstructure:"max_concurrent_streams"`
}

// RedisConfig holds Redis connection configuration.
type RedisConfig struct {
	// Addr is the Redis server address (host:port).
	Addr string `mapstructure:"addr"`

	// Password for Redis authentication.
	Password string `mapstructure:"password"`

	// DB is the Redis database number.
	DB int `mapstructure:"db"`

	// PoolSize is the maximum number of connections in the pool.
	PoolSize int `mapstructure:"pool_size"`

	// MinIdleConns is the minimum number of idle connections.
	MinIdleConns int `mapstructure:"min_idle_conns"`

	// DialTimeout is the timeout for establishing new connections.
	DialTimeout time.Duration `mapstructure:"dial_timeout"`

	// ReadTimeout is the timeout for Redis read operations.
	ReadTimeout time.Duration `mapstructure:"read_timeout"`

	// WriteTimeout is the timeout for Redis write operations.
	WriteTimeout time.Duration `mapstructure:"write_timeout"`

	// MaxRetries is the maximum number of retries before giving up.
	MaxRetries int `mapstructure:"max_retries"`

	// TLS enables TLS connections (required for Memorystore).
	TLSEnabled bool `mapstructure:"tls_enabled"`
}

// CacheConfig holds local L1 cache configuration.
type CacheConfig struct {
	// Enabled controls whether the local cache is active.
	Enabled bool `mapstructure:"enabled"`

	// NumCounters is the number of keys to track frequency for (10x max expected entries).
	NumCounters int64 `mapstructure:"num_counters"`

	// MaxCost is the maximum total "cost" the cache can hold (in bytes or arbitrary units).
	MaxCost int64 `mapstructure:"max_cost"`

	// BlockedKeyTTL is how long to cache "blocked" verdicts locally.
	BlockedKeyTTL time.Duration `mapstructure:"blocked_key_ttl"`
}

// MetricsConfig holds Prometheus metrics configuration.
type MetricsConfig struct {
	// Enabled controls whether metrics are exposed.
	Enabled bool `mapstructure:"enabled"`

	// Namespace is the Prometheus metric namespace prefix.
	Namespace string `mapstructure:"namespace"`
}

// TracingConfig holds OpenTelemetry tracing configuration.
type TracingConfig struct {
	// Enabled controls whether tracing is active.
	Enabled bool `mapstructure:"enabled"`

	// Endpoint is the OTLP collector endpoint.
	Endpoint string `mapstructure:"endpoint"`

	// ServiceName is the service name reported in traces.
	ServiceName string `mapstructure:"service_name"`

	// SampleRate is the trace sampling rate (0.0 to 1.0).
	SampleRate float64 `mapstructure:"sample_rate"`

	// Insecure disables TLS for the OTLP exporter.
	Insecure bool `mapstructure:"insecure"`
}

// PolicyConfig is the YAML-serializable version of a rate limit policy.
type PolicyConfig struct {
	// Descriptor is the resource identifier.
	Descriptor string `mapstructure:"descriptor"`

	// Limit is the maximum requests allowed per window.
	Limit int64 `mapstructure:"limit"`

	// Window is the rate limit window duration (e.g., "1m", "10s").
	Window time.Duration `mapstructure:"window"`

	// Strategy is the algorithm to use ("sliding_window").
	Strategy string `mapstructure:"strategy"`
}

// Load reads configuration from a YAML file and environment variables.
func Load(path string) (*Config, error) {
	v := viper.New()

	// Defaults
	v.SetDefault("server.port", 50051)
	v.SetDefault("server.metrics_port", 9090)
	v.SetDefault("server.graceful_shutdown_timeout", 30*time.Second)
	v.SetDefault("server.max_recv_msg_size", 4*1024*1024) // 4MB
	v.SetDefault("server.max_concurrent_streams", 1000)

	v.SetDefault("redis.addr", "localhost:6379")
	v.SetDefault("redis.db", 0)
	v.SetDefault("redis.pool_size", 100)
	v.SetDefault("redis.min_idle_conns", 10)
	v.SetDefault("redis.dial_timeout", 5*time.Second)
	v.SetDefault("redis.read_timeout", 3*time.Second)
	v.SetDefault("redis.write_timeout", 3*time.Second)
	v.SetDefault("redis.max_retries", 3)

	v.SetDefault("cache.enabled", true)
	v.SetDefault("cache.num_counters", 1e7) // 10M
	v.SetDefault("cache.max_cost", 1<<30)   // 1GB
	v.SetDefault("cache.blocked_key_ttl", 3*time.Second)

	v.SetDefault("metrics.enabled", true)
	v.SetDefault("metrics.namespace", "sentinel")

	v.SetDefault("tracing.enabled", false)
	v.SetDefault("tracing.service_name", "sentinel")
	v.SetDefault("tracing.sample_rate", 0.1)

	// Read config file
	v.SetConfigFile(path)
	v.SetConfigType("yaml")

	// Environment variable overrides (SENTINEL_SERVER_PORT, etc.)
	v.SetEnvPrefix("SENTINEL")
	v.AutomaticEnv()

	if err := v.ReadInConfig(); err != nil {
		return nil, fmt.Errorf("failed to read config file %s: %w", path, err)
	}

	var cfg Config
	if err := v.Unmarshal(&cfg); err != nil {
		return nil, fmt.Errorf("failed to unmarshal config: %w", err)
	}

	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("invalid config: %w", err)
	}

	return &cfg, nil
}

// Validate checks the configuration for logical errors.
func (c *Config) Validate() error {
	if c.Server.Port <= 0 || c.Server.Port > 65535 {
		return fmt.Errorf("server.port must be between 1 and 65535, got %d", c.Server.Port)
	}
	if c.Redis.PoolSize <= 0 {
		return fmt.Errorf("redis.pool_size must be positive, got %d", c.Redis.PoolSize)
	}
	for i, p := range c.Policies {
		if p.Descriptor == "" {
			return fmt.Errorf("policy[%d].descriptor is required", i)
		}
		if p.Limit <= 0 {
			return fmt.Errorf("policy[%d].limit must be positive", i)
		}
		if p.Window <= 0 {
			return fmt.Errorf("policy[%d].window must be positive", i)
		}
	}
	return nil
}
