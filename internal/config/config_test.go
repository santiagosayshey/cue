package config_test

import (
	"errors"
	"testing"

	"github.com/santiagosayshey/cue/internal/config"
)

func TestParseValidWithEnvExpansionAndDefaults(t *testing.T) {
	t.Parallel()

	raw := []byte(`
data_dir: ${CUE_DATA_DIR}
libraries:
  - name: main
    path: ${CUE_MEDIA_DIR}/music
`)

	env := map[string]string{
		"CUE_DATA_DIR":  "/var/lib/cue",
		"CUE_MEDIA_DIR": "/mnt/nas",
	}
	lookup := func(key string) (string, bool) {
		v, ok := env[key]
		return v, ok
	}

	cfg, err := config.Parse(raw, lookup)
	if err != nil {
		t.Fatalf("Parse() unexpected error: %v", err)
	}

	if cfg.DataDir != "/var/lib/cue" {
		t.Errorf("DataDir = %q, want %q", cfg.DataDir, "/var/lib/cue")
	}
	if cfg.Server.Addr != ":8080" {
		t.Errorf("Server.Addr = %q, want default %q", cfg.Server.Addr, ":8080")
	}
	if !cfg.Server.DocsEnabled() {
		t.Errorf("Server.DocsEnabled() = false, want default true")
	}
	if cfg.Log.Level != "info" {
		t.Errorf("Log.Level = %q, want default %q", cfg.Log.Level, "info")
	}
	if cfg.Log.Format != "text" {
		t.Errorf("Log.Format = %q, want default %q", cfg.Log.Format, "text")
	}
	if len(cfg.Metadata.LayerPriority) != 2 || cfg.Metadata.LayerPriority[0] != "user" || cfg.Metadata.LayerPriority[1] != "file" {
		t.Errorf("Metadata.LayerPriority = %v, want [user file]", cfg.Metadata.LayerPriority)
	}
	if len(cfg.Libraries) != 1 {
		t.Fatalf("len(Libraries) = %d, want 1", len(cfg.Libraries))
	}
	if cfg.Libraries[0].Path != "/mnt/nas/music" {
		t.Errorf("Libraries[0].Path = %q, want %q", cfg.Libraries[0].Path, "/mnt/nas/music")
	}
	if cfg.Libraries[0].Workers != 4 {
		t.Errorf("Libraries[0].Workers = %d, want default 4", cfg.Libraries[0].Workers)
	}
}

func TestParseRejectsUnknownYAMLFields(t *testing.T) {
	t.Parallel()

	raw := []byte(`
data_dir: /var/lib/cue
unknown_top_level: true
`)

	_, err := config.Parse(raw, func(string) (string, bool) { return "", false })
	if err == nil {
		t.Fatal("Parse() expected error for unknown YAML key, got nil")
	}
}

func TestParseFailsOnMissingEnvVar(t *testing.T) {
	t.Parallel()

	raw := []byte(`
data_dir: ${MISSING_DATA_DIR}
`)

	_, err := config.Parse(raw, func(string) (string, bool) { return "", false })
	if err == nil {
		t.Fatal("Parse() expected error for missing env var, got nil")
	}
	if !errors.Is(err, config.ErrMissingEnvVar) {
		t.Errorf("Parse() error = %v, want errors.Is(_, config.ErrMissingEnvVar)", err)
	}
}

func TestParseIgnoresEnvPlaceholdersInComments(t *testing.T) {
	t.Parallel()

	raw := []byte(`
# data_dir: ${MISSING_COMMENTED_VAR}
data_dir: /var/lib/cue # inline comment ${ALSO_MISSING}
# libraries:
#   - name: ${UNSET_LIB}
`)

	cfg, err := config.Parse(raw, func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatalf("Parse() unexpected error for commented placeholder: %v", err)
	}
	if cfg.DataDir != "/var/lib/cue" {
		t.Errorf("DataDir = %q, want %q", cfg.DataDir, "/var/lib/cue")
	}
}

func TestParsePreservesYAMLSpecialCharsInEnvValues(t *testing.T) {
	t.Parallel()

	raw := []byte(`
data_dir: ${CUE_DATA_DIR}
libraries:
  - name: ${CUE_LIB_NAME}
    path: ${CUE_LIB_PATH}
`)

	trickyName := "key: value # comment 'single' \"double\"\nline2: injected"
	trickyPath := "/mnt/music: # 'quoted' \"dir\""
	env := map[string]string{
		"CUE_DATA_DIR": "/var/lib/cue",
		"CUE_LIB_NAME": trickyName,
		"CUE_LIB_PATH": trickyPath,
	}
	lookup := func(key string) (string, bool) {
		v, ok := env[key]
		return v, ok
	}

	cfg, err := config.Parse(raw, lookup)
	if err != nil {
		t.Fatalf("Parse() unexpected error for special-char env value: %v", err)
	}
	if len(cfg.Libraries) != 1 {
		t.Fatalf("len(Libraries) = %d, want 1", len(cfg.Libraries))
	}
	if cfg.Libraries[0].Name != trickyName {
		t.Errorf("Libraries[0].Name = %q, want %q", cfg.Libraries[0].Name, trickyName)
	}
	if cfg.Libraries[0].Path != trickyPath {
		t.Errorf("Libraries[0].Path = %q, want %q", cfg.Libraries[0].Path, trickyPath)
	}
}

func TestValidateRules(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		cfg  config.Config
	}{
		{
			name: "missing data_dir",
			cfg: config.Config{
				Server: config.ServerConfig{Addr: ":8080"},
				Log:    config.LogConfig{Level: "info", Format: "text"},
			},
		},
		{
			name: "invalid log level",
			cfg: config.Config{
				DataDir: "/tmp/cue",
				Server:  config.ServerConfig{Addr: ":8080"},
				Log:     config.LogConfig{Level: "verbose", Format: "text"},
			},
		},
		{
			name: "invalid log format",
			cfg: config.Config{
				DataDir: "/tmp/cue",
				Server:  config.ServerConfig{Addr: ":8080"},
				Log:     config.LogConfig{Level: "info", Format: "xml"},
			},
		},
		{
			name: "duplicate library names",
			cfg: config.Config{
				DataDir: "/tmp/cue",
				Server:  config.ServerConfig{Addr: ":8080"},
				Log:     config.LogConfig{Level: "info", Format: "text"},
				Libraries: []config.LibraryConfig{
					{Name: "main", Path: "/music/a", Workers: 2},
					{Name: "main", Path: "/music/b", Workers: 2},
				},
			},
		},
		{
			name: "negative library workers",
			cfg: config.Config{
				DataDir: "/tmp/cue",
				Server:  config.ServerConfig{Addr: ":8080"},
				Log:     config.LogConfig{Level: "info", Format: "text"},
				Libraries: []config.LibraryConfig{
					{Name: "main", Path: "/music/a", Workers: -1},
				},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			err := tc.cfg.Validate()
			if err == nil {
				t.Fatalf("Validate() expected error for %s, got nil", tc.name)
			}
			if !errors.Is(err, config.ErrInvalidConfig) {
				t.Errorf("Validate() error = %v, want errors.Is(_, config.ErrInvalidConfig)", err)
			}
		})
	}
}

func TestParseServerDocsSetting(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		raw  string
		want bool
	}{
		{
			name: "omitted defaults to true",
			raw: `
data_dir: /var/lib/cue
`,
			want: true,
		},
		{
			name: "explicit true",
			raw: `
data_dir: /var/lib/cue
server:
  docs: true
`,
			want: true,
		},
		{
			name: "explicit false",
			raw: `
data_dir: /var/lib/cue
server:
  docs: false
`,
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			cfg, err := config.Parse([]byte(tc.raw), func(string) (string, bool) { return "", false })
			if err != nil {
				t.Fatalf("Parse() unexpected error: %v", err)
			}
			if got := cfg.Server.DocsEnabled(); got != tc.want {
				t.Errorf("Server.DocsEnabled() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestParseMetadataLayerPriority(t *testing.T) {
	t.Parallel()

	t.Run("custom valid order", func(t *testing.T) {
		t.Parallel()
		raw := []byte(`
data_dir: /var/lib/cue
metadata:
  layer_priority:
    - user
    - musicbrainz
    - file
`)
		cfg, err := config.Parse(raw, func(string) (string, bool) { return "", false })
		if err != nil {
			t.Fatalf("Parse() unexpected error: %v", err)
		}
		want := []string{"user", "musicbrainz", "file"}
		if len(cfg.Metadata.LayerPriority) != len(want) {
			t.Fatalf("LayerPriority = %v, want %v", cfg.Metadata.LayerPriority, want)
		}
		for i := range want {
			if cfg.Metadata.LayerPriority[i] != want[i] {
				t.Errorf("LayerPriority[%d] = %q, want %q", i, cfg.Metadata.LayerPriority[i], want[i])
			}
		}
	})

	invalidCases := []struct {
		name string
		raw  string
	}{
		{
			name: "explicit empty list",
			raw: `
data_dir: /var/lib/cue
metadata:
  layer_priority: []
`,
		},
		{
			name: "blank entry",
			raw: `
data_dir: /var/lib/cue
metadata:
  layer_priority:
    - user
    - "   "
`,
		},
		{
			name: "whitespace in source name",
			raw: `
data_dir: /var/lib/cue
metadata:
  layer_priority:
    - user
    - "my source"
`,
		},
		{
			name: "duplicate entries",
			raw: `
data_dir: /var/lib/cue
metadata:
  layer_priority:
    - user
    - file
    - user
`,
		},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := config.Parse([]byte(tc.raw), func(string) (string, bool) { return "", false })
			if !errors.Is(err, config.ErrInvalidConfig) {
				t.Errorf("Parse() error = %v, want ErrInvalidConfig", err)
			}
		})
	}
}
