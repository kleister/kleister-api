package config

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type recorder struct {
	mu      sync.Mutex
	results []string
}

func (r *recorder) Reloaded(result string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.results = append(r.results, result)
}

func (r *recorder) last() string {
	r.mu.Lock()
	defer r.mu.Unlock()

	if len(r.results) == 0 {
		return ""
	}

	return r.results[len(r.results)-1]
}

// source is a configuration that a test edits between reloads.
type source struct {
	mu  sync.Mutex
	cfg *Config
}

func (s *source) edit(fn func(*Config)) {
	s.mu.Lock()
	defer s.mu.Unlock()

	fn(s.cfg)
}

func (s *source) load() (*Config, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	next := *s.cfg

	return &next, nil
}

func newTestWatcher(t *testing.T) (*Watcher, *source, *recorder) {
	t.Helper()

	src := &source{cfg: valid(t)}
	src.cfg.Logs = Logs{Level: "info"}
	rec := &recorder{}

	w, err := NewWatcher(src.load, WithRecorder(rec), WithDebounce(10*time.Millisecond), WithPoll(0))
	require.NoError(t, err)

	return w, src, rec
}

func TestReloadApplied(t *testing.T) {
	w, src, rec := newTestWatcher(t)

	var got Change

	w.Subscribe(func(c Change) { got = c })

	src.edit(func(c *Config) { c.Logs.Level = "debug" })
	w.Reload()

	assert.Equal(t, ResultApplied, rec.last())
	assert.Equal(t, "debug", w.Current().Logs.Level)
	assert.Equal(t, []string{"log.level"}, got.Keys)
	assert.Equal(t, "info", got.Old.Logs.Level)
	assert.Equal(t, "debug", got.New.Logs.Level)
}

func TestReloadUnchanged(t *testing.T) {
	w, _, rec := newTestWatcher(t)

	w.Reload()

	assert.Equal(t, ResultUnchanged, rec.last())
}

func TestReloadRejectedInvalid(t *testing.T) {
	w, src, rec := newTestWatcher(t)

	src.edit(func(c *Config) { c.Logs.Level = "debug"; c.Auth.Provision = "jit" })
	w.Reload()

	assert.Equal(t, ResultRejected, rec.last())
	assert.Equal(t, "info", w.Current().Logs.Level, "the running configuration stays")
}

func TestReloadRejectedRestartOnly(t *testing.T) {
	w, src, rec := newTestWatcher(t)

	src.edit(func(c *Config) { c.Logs.Level = "debug"; c.Server.Host = "https://other" })
	w.Reload()

	assert.Equal(t, ResultRejected, rec.last())
	assert.Equal(t, "info", w.Current().Logs.Level, "a hot change next to a restart-only one is not applied either")
	assert.Equal(t, Defaults().Server.Host, w.Current().Server.Host)

	w.Reload()
	w.Reload()

	assert.Len(t, rec.results, 1, "the same rejection is counted once")
}

func TestReloadSecretRotation(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "password")
	require.NoError(t, os.WriteFile(file, []byte("one"), 0o600))

	src := &source{cfg: valid(t)}
	src.cfg.Logs = Logs{Level: "info"}
	src.cfg.Database.Password = "file://" + file
	rec := &recorder{}

	w, err := NewWatcher(src.load, WithRecorder(rec), WithPoll(0))
	require.NoError(t, err)
	assert.Equal(t, "one", w.Current().Database.Password)

	w.Recheck()
	assert.Empty(t, rec.results, "the poll is silent when nothing changed")

	require.NoError(t, os.WriteFile(file, []byte("two"), 0o600))
	w.Recheck()

	assert.Equal(t, ResultRejected, rec.last(), "the database password needs a restart")
	assert.Equal(t, "one", w.Current().Database.Password)
}

func TestRunDebouncesTriggers(t *testing.T) {
	w, src, rec := newTestWatcher(t)

	ctx, cancel := t.Context(), func() {}
	defer cancel()

	go w.Run(ctx)

	src.edit(func(c *Config) { c.Logs.Level = "warn" })

	for range 5 {
		w.Trigger()
		time.Sleep(2 * time.Millisecond)
	}

	assert.Eventually(t, func() bool { return rec.last() == ResultApplied }, 2*time.Second, 10*time.Millisecond)
	assert.Equal(t, "warn", w.Current().Logs.Level)
	assert.Len(t, rec.results, 1)
}

func TestNewWatcherInvalid(t *testing.T) {
	src := &source{cfg: valid(t)}
	src.cfg.Auth.Mode = "nope"

	_, err := NewWatcher(src.load)

	assert.Error(t, err)
}
