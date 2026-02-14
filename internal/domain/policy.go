package domain

import (
	"fmt"
	"time"
)

// Policy defines a rate limiting rule for a specific descriptor.
type Policy struct {
	// Descriptor is the resource identifier this policy applies to.
	Descriptor string `yaml:"descriptor" mapstructure:"descriptor"`

	// Limit is the maximum number of tokens allowed per window.
	Limit int64 `yaml:"limit" mapstructure:"limit"`

	// Window is the duration of the rate limiting window.
	Window time.Duration `yaml:"window" mapstructure:"window"`

	// Strategy specifies the rate limiting algorithm ("sliding_window" or "fixed_window").
	Strategy string `yaml:"strategy" mapstructure:"strategy"`
}

// Validate ensures a policy has valid configuration.
func (p Policy) Validate() error {
	if p.Descriptor == "" {
		return fmt.Errorf("policy descriptor is required")
	}
	if p.Limit <= 0 {
		return fmt.Errorf("policy limit must be positive, got %d", p.Limit)
	}
	if p.Window <= 0 {
		return fmt.Errorf("policy window must be positive, got %v", p.Window)
	}
	return nil
}

// WindowSeconds returns the window duration in seconds for Redis operations.
func (p Policy) WindowSeconds() int64 {
	return int64(p.Window.Seconds())
}

// PolicyStore provides access to rate limiting policies.
// Implementations can load from YAML, etcd, Consul, or any other source.
type PolicyStore interface {
	// GetPolicy returns the policy for the given descriptor.
	// Returns nil if no policy is configured.
	GetPolicy(descriptor string) *Policy

	// GetAllPolicies returns all configured policies.
	GetAllPolicies() []Policy
}

// InMemoryPolicyStore is a simple in-memory implementation of PolicyStore.
// It supports atomic swapping for hot-reload.
type InMemoryPolicyStore struct {
	policies map[string]Policy
}

// NewInMemoryPolicyStore creates a new InMemoryPolicyStore from a slice of policies.
func NewInMemoryPolicyStore(policies []Policy) *InMemoryPolicyStore {
	m := make(map[string]Policy, len(policies))
	for _, p := range policies {
		m[p.Descriptor] = p
	}
	return &InMemoryPolicyStore{policies: m}
}

// GetPolicy returns the policy for the given descriptor, or nil if not found.
func (s *InMemoryPolicyStore) GetPolicy(descriptor string) *Policy {
	p, ok := s.policies[descriptor]
	if !ok {
		return nil
	}
	return &p
}

// GetAllPolicies returns all configured policies.
func (s *InMemoryPolicyStore) GetAllPolicies() []Policy {
	policies := make([]Policy, 0, len(s.policies))
	for _, p := range s.policies {
		policies = append(policies, p)
	}
	return policies
}
