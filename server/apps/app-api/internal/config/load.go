package config

import "github.com/zeromicro/go-zero/core/conf"

// Load decodes configuration and framework defaults without invoking Config's
// final validation before environment overrides and resource bindings exist.
// A defined type (not an alias) deliberately excludes Config.Validate.
func Load(path string) (Config, error) {
	type decodedConfig Config
	var raw decodedConfig
	if err := conf.Load(path, &raw); err != nil {
		return Config{}, err
	}
	return Config(raw), nil
}
