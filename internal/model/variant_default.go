//go:build !keenproxy_micro

package model

// Micro reports whether this build is the keenproxy_micro variant.
const Micro = false

// ValidateVariant enforces variant-specific configuration rules. The default
// (full and lite) builds accept every configuration Validate accepts, so it
// imposes no additional constraints. The micro build overrides this in
// variant_micro.go.
func (c *Config) ValidateVariant() error {
	return nil
}