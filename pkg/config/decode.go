package config

import (
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/spf13/viper"
)

// decodeHook turns the text of an environment variable or a flag into the
// types of the configuration: durations like 5m, comma separated lists and
// comma separated key=value pairs. It does what the default hooks of viper do
// and adds the pairs, which the migrate hook of the chart needs for
// database.options.
func decodeHook(from, to reflect.Type, data any) (any, error) {
	if from.Kind() != reflect.String {
		return data, nil
	}

	text, _ := data.(string)

	switch {
	case to == reflect.TypeOf(time.Duration(0)):
		return time.ParseDuration(text)
	case to.Kind() == reflect.Slice && to.Elem().Kind() == reflect.String:
		if text == "" {
			return []string{}, nil
		}

		return strings.Split(text, ","), nil
	case to.Kind() == reflect.Map && to.Key().Kind() == reflect.String && to.Elem().Kind() == reflect.String:
		out := map[string]string{}

		if text == "" {
			return out, nil
		}

		for _, pair := range strings.Split(text, ",") {
			key, val, ok := strings.Cut(pair, "=")

			if !ok {
				return nil, fmt.Errorf("invalid pair %q, expected key=value", pair)
			}

			out[strings.TrimSpace(key)] = val
		}

		return out, nil
	}

	return data, nil
}

// DecodeOption is the viper option that decodes the settings into a Config.
func DecodeOption() viper.DecoderConfigOption {
	return viper.DecodeHook(decodeHook)
}
