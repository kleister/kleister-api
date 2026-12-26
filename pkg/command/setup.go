package command

import (
	"context"
	"io"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/kleister/kleister-api/pkg/authz"
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/kleister/kleister-api/pkg/metrics"
	"github.com/kleister/kleister-api/pkg/upload"
	"github.com/oklog/run"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/spf13/viper"
)

func setupLogger() error {
	applyLogger(
		viper.GetString("log.level"),
		viper.GetBool("log.pretty"),
		viper.GetBool("log.color"),
	)

	return nil
}

// logOutput is the writer behind the global logger. The logger is set up once
// and never replaced: a change of the format swaps what the writer writes to,
// atomically, so no goroutine reads a logger that another one is assigning.
type logOutput struct {
	target atomic.Pointer[io.Writer]
}

// Write passes the line on to the current format.
func (o *logOutput) Write(p []byte) (int, error) {
	return (*o.target.Load()).Write(p)
}

// use switches the format.
func (o *logOutput) use(w io.Writer) {
	o.target.Store(&w)
}

var logWriter = newLogOutput()

// slogLevel is the level of the structured logs of the libraries and of the
// config watcher, it follows the level of the global logger.
var slogLevel slog.LevelVar

func newLogOutput() *logOutput {
	o := &logOutput{}
	o.use(os.Stderr)

	log.Logger = zerolog.New(o).With().Timestamp().Logger()

	// The watcher of the configuration logs with log/slog: bring those
	// records into the format and the writer of the global logger.
	slog.SetDefault(slog.New(slog.NewJSONHandler(o, &slog.HandlerOptions{
		Level: &slogLevel,
		ReplaceAttr: func(_ []string, attr slog.Attr) slog.Attr {
			switch attr.Key {
			case slog.MessageKey:
				attr.Key = "message"
			case slog.LevelKey:
				attr.Value = slog.StringValue(strings.ToLower(attr.Value.String()))
			case slog.TimeKey:
				attr.Value = slog.StringValue(attr.Value.Time().Format(time.RFC3339))
			}

			return attr
		},
	})))

	return o
}

// slogLevelOf maps the configured level to the one of log/slog.
func slogLevelOf(level string) slog.Level {
	switch strings.ToLower(level) {
	case "panic", "fatal", "error":
		return slog.LevelError
	case "warn":
		return slog.LevelWarn
	case "debug", "trace":
		return slog.LevelDebug
	}

	return slog.LevelInfo
}

// applyLogger sets the level and the format of the global logger, at start
// and again whenever the configuration reloads.
func applyLogger(level string, pretty, color bool) {
	slogLevel.Set(slogLevelOf(level))

	switch strings.ToLower(level) {
	case "panic":
		zerolog.SetGlobalLevel(zerolog.PanicLevel)
	case "fatal":
		zerolog.SetGlobalLevel(zerolog.FatalLevel)
	case "error":
		zerolog.SetGlobalLevel(zerolog.ErrorLevel)
	case "warn":
		zerolog.SetGlobalLevel(zerolog.WarnLevel)
	case "info":
		zerolog.SetGlobalLevel(zerolog.InfoLevel)
	case "debug":
		zerolog.SetGlobalLevel(zerolog.DebugLevel)
	case "trace":
		zerolog.SetGlobalLevel(zerolog.TraceLevel)
	default:
		zerolog.SetGlobalLevel(zerolog.InfoLevel)
	}

	if pretty {
		logWriter.use(zerolog.ConsoleWriter{
			Out:     os.Stderr,
			NoColor: !color,
		})

		return
	}

	logWriter.use(os.Stderr)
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
		log.Error().
			Err(err).
			Msg("Failed to read config file")
	}

	if err := viper.Unmarshal(cfg, config.DecodeOption()); err != nil {
		log.Error().
			Err(err).
			Msg("Failed to parse config file")
	}

	if _, err := config.ResolveSecrets(cfg); err != nil {
		log.Error().
			Err(err).
			Msg("Failed to resolve secrets")

		os.Exit(1)
	}

	cfg.Normalize()
}

// checkConfig stops the start of a process that serves requests when the
// configuration is invalid, and logs the unsafe combinations for several
// replicas as long as server.strict does not refuse them.
func checkConfig() {
	if !cfg.Server.Strict {
		for _, warning := range cfg.ReplicaWarnings() {
			log.Warn().
				Str("problem", warning).
				Msg("Unsafe combination for several replicas")
		}
	}

	if len(cfg.Encrypt.Passphrase) != 32 {
		log.Error().
			Msg("Encryption passphrase got to be 32 chars")

		os.Exit(1)
	}

	if err := cfg.MergeAuthFile(); err != nil {
		log.Error().
			Err(err).
			Msg("Invalid configuration")

		os.Exit(1)
	}

	if err := cfg.Validate(); err != nil {
		log.Error().
			Err(err).
			Msg("Invalid configuration")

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
		log.Fatal().
			Err(err).
			Msg("Failed to set up the reload of the configuration")
	}

	watcher.Subscribe(func(change config.Change) {
		if slices.ContainsFunc(change.Keys, func(key string) bool {
			return strings.HasPrefix(key, "log.")
		}) {
			applyLogger(
				change.New.Logs.Level,
				change.New.Logs.Pretty,
				change.New.Logs.Color,
			)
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

func setupUploads(cfg *config.Config) (upload.Upload, error) {
	switch cfg.Upload.Driver {
	case "file":
		return upload.NewFileUpload(cfg.Upload)
	case "s3":
		return upload.NewS3Upload(cfg.Upload)
	case "minio":
		return upload.NewS3Upload(cfg.Upload)
	}

	return nil, upload.ErrUnknownDriver
}

func setupAuthz(cfg *config.Config) (authz.Checker, error) {
	return authz.New(cfg.Authz)
}
