package authn

import "github.com/kleister/kleister-api/pkg/config"

// Option defines a single option function.
type Option func(o *Options)

// Options defines the available options for this package.
type Options struct {
	Providers []config.AuthProvider
}

// newOptions initializes the available default options.
func newOptions(opts ...Option) Options {
	opt := Options{}

	for _, o := range opts {
		o(&opt)
	}

	return opt
}

// WithProviders provides a function to set the providers option.
func WithProviders(v []config.AuthProvider) Option {
	return func(o *Options) {
		o.Providers = v
	}
}
