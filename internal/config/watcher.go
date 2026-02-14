package config

import (
	"context"
	"log/slog"
	"sync/atomic"

	"github.com/fsnotify/fsnotify"
	"github.com/spf13/viper"

	"github.com/banu-teja/sentinel/internal/domain"
)

// Watcher watches a configuration file for changes and hot-reloads policies
// using atomic pointer swaps for lock-free reads.
type Watcher struct {
	configPath string
	store      atomic.Pointer[domain.InMemoryPolicyStore]
	logger     *slog.Logger
	onReload   func([]domain.Policy) // callback on successful reload
}

// NewWatcher creates a new config watcher for the given path.
func NewWatcher(configPath string, initialPolicies []domain.Policy, logger *slog.Logger) *Watcher {
	w := &Watcher{
		configPath: configPath,
		logger:     logger,
	}
	w.store.Store(domain.NewInMemoryPolicyStore(initialPolicies))
	return w
}

// OnReload registers a callback that fires after a successful config reload.
func (w *Watcher) OnReload(fn func([]domain.Policy)) {
	w.onReload = fn
}

// PolicyStore returns the current PolicyStore (lock-free read via atomic pointer).
func (w *Watcher) PolicyStore() domain.PolicyStore {
	return w.store.Load()
}

// Watch starts watching the config file for changes.
// It blocks until the context is canceled.
func (w *Watcher) Watch(ctx context.Context) error {
	v := viper.New()
	v.SetConfigFile(w.configPath)
	v.SetConfigType("yaml")

	v.OnConfigChange(func(e fsnotify.Event) {
		w.logger.Info("config file changed, reloading",
			slog.String("file", e.Name),
			slog.String("op", e.Op.String()),
		)

		if err := w.reload(); err != nil {
			w.logger.Error("failed to reload config",
				slog.String("error", err.Error()),
			)
			return
		}

		w.logger.Info("config reloaded successfully")
	})

	v.WatchConfig()

	<-ctx.Done()
	return ctx.Err()
}

// reload reads the config file and atomically swaps the policy store.
func (w *Watcher) reload() error {
	cfg, err := Load(w.configPath)
	if err != nil {
		return err
	}

	policies := configToDomainPolicies(cfg.Policies)
	newStore := domain.NewInMemoryPolicyStore(policies)
	w.store.Store(newStore)

	if w.onReload != nil {
		w.onReload(policies)
	}

	return nil
}

// configToDomainPolicies converts config policies to domain policies.
func configToDomainPolicies(configs []PolicyConfig) []domain.Policy {
	policies := make([]domain.Policy, len(configs))
	for i, c := range configs {
		policies[i] = domain.Policy{
			Descriptor: c.Descriptor,
			Limit:      c.Limit,
			Window:     c.Window,
			Strategy:   c.Strategy,
		}
	}
	return policies
}
