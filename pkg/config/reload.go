package config

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/spf13/viper"
)

// DefaultDebounce is how long the watcher waits for further events before it
// reads the file: the swap of a mounted ConfigMap fires several of them.
const DefaultDebounce = time.Second

// DefaultPoll is the interval of the safety net that resolves the settings
// again without an event, so that a rotated file:// secret is noticed.
const DefaultPoll = time.Minute

// The results of a reload, the values of the label of the metric.
const (
	// ResultApplied is a new configuration that is in effect now.
	ResultApplied = "applied"
	// ResultRejected is a file that cannot be read, is invalid or changes a
	// setting that needs a restart, the previous configuration keeps running.
	ResultRejected = "rejected"
	// ResultUnchanged is a file that holds what runs already.
	ResultUnchanged = "unchanged"
)

// Recorder is told the result of every reload, pkg/metrics implements it.
type Recorder interface {
	Reloaded(result string)
}

// Loader reads the settings again from the file, flags and environment and
// returns them as they are, a fresh value each time: without resolved
// secrets and without Normalize. An error keeps the configuration that runs.
type Loader func() (*Config, error)

// Change describes one applied reload.
type Change struct {
	// Old and New are the snapshots before and after, New is what Current
	// returns now.
	Old, New *Config
	// Keys are the settings that changed, a rotated file:// secret counts as
	// a change of the key that points to it. Values are never part of it.
	Keys []string
}

// Watcher holds the configuration of a process as an atomic snapshot and
// reads it again when the config file changes, which viper reports through
// WatchConfig, and when a file:// secret is rotated. A configuration that
// cannot be read, is invalid or changes a setting that needs a restart is
// logged and dropped, the previous one keeps running.
type Watcher struct {
	load     Loader
	debounce time.Duration
	poll     time.Duration
	recorder Recorder
	validate func(*Config) error
	current  atomic.Pointer[Config]
	trigger  chan struct{}

	mu           sync.Mutex
	subs         []func(Change)
	raw          *Config
	lastRejected string
}

// WatcherOption configures a Watcher.
type WatcherOption func(*Watcher)

// WithDebounce sets how long the watcher waits for the events of one change.
func WithDebounce(d time.Duration) WatcherOption {
	return func(w *Watcher) { w.debounce = d }
}

// WithPoll sets the interval of the safety net, zero switches it off.
func WithPoll(d time.Duration) WatcherOption {
	return func(w *Watcher) { w.poll = d }
}

// WithRecorder reports the result of every reload to the recorder.
func WithRecorder(r Recorder) WatcherOption {
	return func(w *Watcher) { w.recorder = r }
}

// WithValidator replaces Config.Validate, for a process that uses a part of
// the configuration only (the runner).
func WithValidator(fn func(*Config) error) WatcherOption {
	return func(w *Watcher) { w.validate = fn }
}

// NewWatcher reads the configuration once through the loader, resolves its
// secrets, normalizes and validates it, and returns a watcher that holds it.
func NewWatcher(load Loader, opts ...WatcherOption) (*Watcher, error) {
	w := &Watcher{
		load:     load,
		debounce: DefaultDebounce,
		poll:     DefaultPoll,
		validate: (*Config).Validate,
		trigger:  make(chan struct{}, 1),
	}

	for _, opt := range opts {
		opt(w)
	}

	raw, err := load()

	if err != nil {
		return nil, err
	}

	next, err := w.prepare(raw)

	if err != nil {
		return nil, err
	}

	w.raw = raw
	w.current.Store(next)

	return w, nil
}

// Current returns the configuration that is in effect, never nil. Consumers of
// hot settings read it at use time and never keep the pointer.
func (w *Watcher) Current() *Config {
	return w.current.Load()
}

// Subscribe registers a function that is called after every applied reload,
// in the goroutine of the watcher.
func (w *Watcher) Subscribe(fn func(Change)) {
	w.mu.Lock()
	defer w.mu.Unlock()

	w.subs = append(w.subs, fn)
}

// Trigger asks for a reload, several calls within the debounce time are one.
func (w *Watcher) Trigger() {
	select {
	case w.trigger <- struct{}{}:
	default:
	}
}

// Run handles the triggers and the safety poll until the context ends.
func (w *Watcher) Run(ctx context.Context) {
	var tick <-chan time.Time

	if w.poll > 0 {
		ticker := time.NewTicker(w.poll)
		defer ticker.Stop()

		tick = ticker.C
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-tick:
			w.Recheck()
		case <-w.trigger:
			timer := time.NewTimer(w.debounce)

		settle:
			for {
				select {
				case <-w.trigger:
					timer.Reset(w.debounce)
				case <-timer.C:
					break settle
				case <-ctx.Done():
					timer.Stop()
					return
				}
			}

			w.Reload()
		}
	}
}

// Reload reads the configuration again from all sources and applies it.
func (w *Watcher) Reload() {
	raw, err := w.load()

	if err != nil {
		slog.Error(
			"Failed to read the configuration again, keeping the running one",
			slog.Any("error", err),
		)

		w.record(ResultRejected)

		return
	}

	w.apply(raw, true)
}

// Recheck resolves the settings of the last file again, which is how a
// rotated file:// secret shows up as a changed value. It stays silent when
// nothing changed.
func (w *Watcher) Recheck() {
	w.mu.Lock()
	raw := w.raw
	w.mu.Unlock()

	w.apply(raw, false)
}

func (w *Watcher) record(result string) {
	if w.recorder != nil {
		w.recorder.Reloaded(result)
	}
}

// prepare turns the settings as read into the configuration in effect.
func (w *Watcher) prepare(raw *Config) (*Config, error) {
	next := *raw

	if _, err := ResolveSecrets(&next); err != nil {
		return nil, err
	}

	next.Normalize()

	if err := w.validate(&next); err != nil {
		return nil, err
	}

	return &next, nil
}

// apply compares the settings with the running configuration and either
// applies, rejects or ignores them. Only an event counts "unchanged".
func (w *Watcher) apply(raw *Config, event bool) {
	w.mu.Lock()

	old := w.current.Load()
	next, err := w.prepare(raw)

	if err != nil {
		w.mu.Unlock()

		slog.Error(
			"Rejected the new configuration, keeping the running one",
			slog.Any("error", err),
		)

		w.record(ResultRejected)

		return
	}

	changed := diff(old, next)

	if len(changed) == 0 {
		w.lastRejected = ""
		w.raw = raw
		w.mu.Unlock()

		if event {
			slog.Debug("Configuration reloaded, nothing changed")
			w.record(ResultUnchanged)
		}

		return
	}

	if restart := slices.DeleteFunc(slices.Clone(changed), IsHot); len(restart) > 0 {
		fingerprint := fingerprintOf(next, restart)
		repeated := fingerprint == w.lastRejected
		w.lastRejected = fingerprint
		w.mu.Unlock()

		if !repeated {
			slog.Warn(
				"Rejected the new configuration, these settings need a restart",
				slog.String("keys", strings.Join(restart, ",")),
			)

			w.record(ResultRejected)
		}

		return
	}

	w.lastRejected = ""
	w.raw = raw
	w.current.Store(next)
	subs := slices.Clone(w.subs)
	w.mu.Unlock()

	slog.Info(
		"Applied the new configuration",
		slog.String("keys", strings.Join(changed, ",")),
	)

	w.record(ResultApplied)

	change := Change{Old: old, New: next, Keys: changed}

	for _, sub := range subs {
		sub(change)
	}
}

// diff lists the keys whose value differs, sorted.
func diff(a, b *Config) []string {
	left, right := flatten(a), flatten(b)

	var keys []string

	for key, val := range right {
		if !reflect.DeepEqual(left[key], val) {
			keys = append(keys, key)
		}
	}

	slices.Sort(keys)

	return keys
}

// fingerprintOf identifies a rejected change, so that the poll does not log
// the same rejection every minute. The values are hashed, never logged.
func fingerprintOf(c *Config, keys []string) string {
	flat := flatten(c)
	sum := sha256.New()

	for _, key := range keys {
		_, _ = fmt.Fprintf(sum, "%s=%v;", key, flat[key])
	}

	return hex.EncodeToString(sum.Sum(nil))
}

// ViperLoader reads the settings that viper holds into a fresh Config. viper
// has read the file already when it reports a change, so this does not read
// the file again.
func ViperLoader() (*Config, error) {
	next := Load()

	if err := viper.Unmarshal(next, DecodeOption()); err != nil {
		return nil, err
	}

	return next, nil
}

// WatchFile makes viper watch the config file it has read and asks the
// watcher for a reload on every change. viper follows the symlink swap of a
// mounted ConfigMap by itself. Without a config file there is nothing to
// watch and it returns false.
func WatchFile(w *Watcher) bool {
	file := viper.ConfigFileUsed()

	if file == "" {
		return false
	}

	viper.OnConfigChange(func(_ fsnotify.Event) {
		w.Trigger()
	})

	viper.WatchConfig()

	slog.Debug("Watching the config file", slog.String("file", file))

	return true
}
