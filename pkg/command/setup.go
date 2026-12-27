package command

import (
	"context"
	"io"
	"log/slog"
	"os"
	"slices"
	"strings"

	"github.com/jeffry-luqman/zlog"
	"github.com/kleister/kleister-api/pkg/command/common"
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/kleister/kleister-api/pkg/metrics"
	"github.com/kleister/kleister-api/pkg/tracing"
	"github.com/mattn/go-colorable"
	"github.com/oklog/run"
	"github.com/spf13/viper"
)

// logLevel is the level of the logger, it is changed live when the
// configuration file is reloaded.
var logLevel slog.LevelVar

// logOut is where the logs go, tests replace it.
var logOut io.Writer = os.Stdout

func setupLogger() error {
	applyLogging(config.Logs{
		Level:  viper.GetString("log.level"),
		Pretty: viper.GetBool("log.pretty"),
		Color:  viper.GetBool("log.color"),
	})

	return nil
}

// applyLogging sets the level and the format of the logger, it is used at
// start and again for every reload that changes log.*.
func applyLogging(logs config.Logs) {
	switch strings.ToLower(logs.Level) {
	case "panic", "fatal", "error":
		logLevel.Set(slog.LevelError)
	case "warn":
		logLevel.Set(slog.LevelWarn)
	case "debug", "trace":
		logLevel.Set(slog.LevelDebug)
	default:
		logLevel.Set(slog.LevelInfo)
	}

	if logs.Pretty {
		zlog.HandlerOptions = &slog.HandlerOptions{
			Level: &logLevel,
		}

		if logs.Color {
			zlog.Writer = logOut
		} else {
			zlog.Writer = colorable.NewNonColorable(logOut)
		}

		slog.SetDefault(
			zlog.New(),
		)

		return
	}

	slog.SetDefault(
		slog.New(
			slog.NewJSONHandler(logOut, &slog.HandlerOptions{
				Level: &logLevel,
			}),
		),
	)
}

func setupConfig() {
	config.ApplyDefaults(config.Defaults())

	// The environment is bound first, so that KLEISTER_API_CONFIG_FILE finds
	// the config file like the flag does; the chart passes the flag.
	viper.SetEnvPrefix("kleister_api")
	viper.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	viper.AutomaticEnv()

	if viper.GetString("config.file") != "" {
		viper.SetConfigFile(viper.GetString("config.file"))
	} else {
		viper.SetConfigName("server")
		viper.AddConfigPath("/etc/kleister")
		viper.AddConfigPath("$HOME/.kleister")
		viper.AddConfigPath(".")
	}

	if err := readConfig(); err != nil {
		slog.Error(
			"Failed to read config file",
			slog.Any("error", err),
		)
	}

	if err := viper.Unmarshal(cfg, config.DecodeOption()); err != nil {
		slog.Error(
			"Failed to parse config file",
			slog.Any("error", err),
		)
	}

	if _, err := config.ResolveSecrets(cfg); err != nil {
		slog.Error(
			"Failed to resolve secrets",
			slog.Any("error", err),
		)

		os.Exit(1)
	}

	cfg.Normalize()
}

// checkConfig stops the start of a process that serves requests when the
// configuration is invalid, and logs the unsafe combinations for several
// replicas as long as server.strict does not refuse them.
func checkConfig(cfg *config.Config) {
	if len(cfg.Encrypt.Passphrase) != 32 {
		slog.Error(
			"Encryption passphrase got to be 32 chars",
		)

		os.Exit(1)
	}

	if !cfg.Server.Strict {
		for _, warning := range cfg.ReplicaWarnings() {
			slog.Warn(
				"Unsafe combination for several replicas",
				slog.String("problem", warning),
			)
		}
	}

	if err := cfg.MergeAuthFile(); err != nil {
		slog.Error(
			"Invalid configuration",
			slog.Any("error", err),
		)

		os.Exit(1)
	}

	if err := cfg.Validate(); err != nil {
		slog.Error(
			"Invalid configuration",
			slog.Any("error", err),
		)

		os.Exit(1)
	}
}

// setupReload makes the process apply the hot settings of the config file
// (config.HotKeys) when it changes. It returns the watcher, whose Current is
// the configuration in effect, and adds the watch loop to the group when
// there is a file to watch.
func setupReload(registry *metrics.Metrics, gr *run.Group) *config.Watcher {
	watcher, err := config.NewWatcher(
		config.ViperLoader,
		config.WithRecorder(registry),
	)

	if err != nil {
		common.Fail(err, "Failed to set up the reload of the configuration")
	}

	watcher.Subscribe(func(change config.Change) {
		if slices.Contains(change.Keys, "tracing.sample_ratio") {
			tracing.SetSampleRatio(change.New.Tracing.SampleRatio)
		}

		if slices.ContainsFunc(change.Keys, func(key string) bool {
			return strings.HasPrefix(key, "log.")
		}) {
			applyLogging(change.New.Logs)
		}
	})

	if !config.WatchFile(watcher) {
		return watcher
	}

	ctx, cancel := context.WithCancel(context.Background())

	gr.Add(func() error {
		watcher.Run(ctx)
		return nil
	}, func(_ error) {
		cancel()
	})

	return watcher
}

func readConfig() error {
	err := viper.ReadInConfig()

	if err == nil {
		return nil
	}

	if _, ok := err.(viper.ConfigFileNotFoundError); ok {
		return nil
	}

	if _, ok := err.(*os.PathError); ok {
		return nil
	}

	return err
}
