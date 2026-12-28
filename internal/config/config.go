package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/santiagosayshey/cue/internal/metadata"
)

var (
	// ErrMissingEnvVar indicates a referenced ${ENV_VAR} placeholder was not set.
	ErrMissingEnvVar = errors.New("missing environment variable")
	// ErrInvalidConfig indicates the parsed configuration failed validation.
	ErrInvalidConfig = errors.New("invalid configuration")
)

// Config is the root declarative configuration loaded from config.yaml.
type Config struct {
	Server    ServerConfig    `yaml:"server"`
	DataDir   string          `yaml:"data_dir"`
	Log       LogConfig       `yaml:"log"`
	Metadata  MetadataConfig  `yaml:"metadata"`
	Libraries []LibraryConfig `yaml:"libraries"`
}

// MetadataConfig controls metadata layer priority order.
type MetadataConfig struct {
	LayerPriority []string `yaml:"layer_priority"`
}

// ServerConfig controls HTTP server binding and interactive API docs.
type ServerConfig struct {
	Addr string `yaml:"addr"`
	Docs *bool  `yaml:"docs"`
}

// DocsEnabled reports whether interactive API docs are enabled (defaults to true).
func (s ServerConfig) DocsEnabled() bool {
	if s.Docs == nil {
		return true
	}
	return *s.Docs
}

// LogConfig controls structured log output.
type LogConfig struct {
	Level  string `yaml:"level"`
	Format string `yaml:"format"`
}

// LibraryConfig declares a read-only media root.
type LibraryConfig struct {
	Name    string `yaml:"name"`
	Path    string `yaml:"path"`
	Workers int    `yaml:"workers"`
}

// Load reads and parses a YAML configuration file from disk.
func Load(path string, lookupEnv func(string) (string, bool)) (Config, error) {
	raw, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return Config{}, fmt.Errorf("read config %q: %w", path, err)
	}
	return Parse(raw, lookupEnv)
}

// Parse decodes YAML into a node tree, expands strict ${ENV_VAR} placeholders on
// string scalar values only, decodes with KnownFields(true), applies defaults,
// and validates the resulting configuration.
func Parse(raw []byte, lookupEnv func(string) (string, bool)) (Config, error) {
	if lookupEnv == nil {
		lookupEnv = os.LookupEnv
	}

	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return Config{}, fmt.Errorf("parse config yaml: %w", err)
	}

	var cfg Config
	if doc.Kind != 0 {
		if err := expandNodeEnv(&doc, lookupEnv); err != nil {
			return Config{}, err
		}

		encoded, err := yaml.Marshal(&doc)
		if err != nil {
			return Config{}, fmt.Errorf("re-encode expanded config yaml: %w", err)
		}

		dec := yaml.NewDecoder(bytes.NewReader(encoded))
		dec.KnownFields(true)
		if err := dec.Decode(&cfg); err != nil {
			return Config{}, fmt.Errorf("decode config yaml: %w", err)
		}
	}

	cfg.applyDefaults()
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func expandNodeEnv(node *yaml.Node, lookupEnv func(string) (string, bool)) error {
	if node == nil {
		return nil
	}

	switch node.Kind {
	case yaml.DocumentNode, yaml.SequenceNode:
		for _, child := range node.Content {
			if err := expandNodeEnv(child, lookupEnv); err != nil {
				return err
			}
		}
	case yaml.MappingNode:
		for i := 1; i < len(node.Content); i += 2 {
			if err := expandNodeEnv(node.Content[i], lookupEnv); err != nil {
				return err
			}
		}
	case yaml.ScalarNode:
		if node.Tag != "!!str" && node.Tag != "" {
			return nil
		}
		expanded, err := expandEnvStrict(node.Value, lookupEnv)
		if err != nil {
			return err
		}
		if expanded != node.Value {
			node.Value = expanded
			node.Style = 0
		}
	case yaml.AliasNode:
		return nil
	}
	return nil
}

func (c *Config) applyDefaults() {
	if c.Server.Addr == "" {
		c.Server.Addr = ":8080"
	}
	if c.Log.Level == "" {
		c.Log.Level = "info"
	}
	if c.Log.Format == "" {
		c.Log.Format = "text"
	}
	if c.Metadata.LayerPriority == nil {
		c.Metadata.LayerPriority = metadata.DefaultLayerPriority()
	}
	for i := range c.Libraries {
		if c.Libraries[i].Workers == 0 {
			c.Libraries[i].Workers = 4
		}
	}
}

// Validate checks invariants across the configuration.
func (c Config) Validate() error {
	if strings.TrimSpace(c.DataDir) == "" {
		return fmt.Errorf("%w: data_dir is required", ErrInvalidConfig)
	}
	if strings.TrimSpace(c.Server.Addr) == "" {
		return fmt.Errorf("%w: server.addr is required", ErrInvalidConfig)
	}
	switch strings.ToLower(c.Log.Level) {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("%w: unsupported log.level %q", ErrInvalidConfig, c.Log.Level)
	}
	switch strings.ToLower(c.Log.Format) {
	case "text", "json":
	default:
		return fmt.Errorf("%w: unsupported log.format %q", ErrInvalidConfig, c.Log.Format)
	}
	if err := metadata.ValidatePriority(c.Metadata.LayerPriority); err != nil {
		return fmt.Errorf("%w: metadata.layer_priority: %w", ErrInvalidConfig, err)
	}

	seen := make(map[string]struct{}, len(c.Libraries))
	for _, lib := range c.Libraries {
		if err := validateLibrary(lib, seen); err != nil {
			return err
		}
	}
	return nil
}

func validateLibrary(lib LibraryConfig, seen map[string]struct{}) error {
	name := strings.TrimSpace(lib.Name)
	if name == "" {
		return fmt.Errorf("%w: library name is required", ErrInvalidConfig)
	}
	if _, exists := seen[name]; exists {
		return fmt.Errorf("%w: duplicate library name %q", ErrInvalidConfig, name)
	}
	seen[name] = struct{}{}

	if strings.TrimSpace(lib.Path) == "" {
		return fmt.Errorf("%w: library %q path is required", ErrInvalidConfig, name)
	}
	if lib.Workers < 1 {
		return fmt.Errorf("%w: library %q workers must be >= 1", ErrInvalidConfig, name)
	}
	return nil
}

func expandEnvStrict(input string, lookupEnv func(string) (string, bool)) (string, error) {
	var b strings.Builder
	b.Grow(len(input))

	for i := 0; i < len(input); {
		if input[i] == '$' && i+1 < len(input) && input[i+1] == '{' {
			end := strings.IndexByte(input[i+2:], '}')
			if end < 0 {
				return "", fmt.Errorf("%w: unclosed env placeholder", ErrInvalidConfig)
			}
			key := input[i+2 : i+2+end]
			if key == "" {
				return "", fmt.Errorf("%w: empty env placeholder", ErrInvalidConfig)
			}
			val, ok := lookupEnv(key)
			if !ok {
				return "", fmt.Errorf("%w: %s", ErrMissingEnvVar, key)
			}
			b.WriteString(val)
			i += 2 + end + 1
			continue
		}
		b.WriteByte(input[i])
		i++
	}
	return b.String(), nil
}
