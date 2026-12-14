package config_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/zigai/strata"

	"github.com/zigai/kiv/internal/config"
)

func isolateXDG(t *testing.T) string {
	t.Helper()

	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("XDG_CONFIG_DIRS", t.TempDir())

	return xdg
}

func TestLoadDefaultsWhenNoFilesExist(t *testing.T) {
	isolateXDG(t)

	cfg, err := config.Load(config.LoadOptions{})
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	want := config.Default()
	if !slices.Equal(cfg.Keys.Quit, want.Keys.Quit) {
		t.Fatalf("keys.quit = %v, want %v", cfg.Keys.Quit, want.Keys.Quit)
	}

	wantViewer := config.ViewerConfig{
		BG:          "dark",
		Protocol:    "auto",
		Borderless:  false,
		Native:      false,
		Compare:     false,
		Watch:       false,
		Autoplay:    true,
		ResizePopup: true,
		ZoomStep:    1.1,
		PanStep:     6.0,
		FinePanStep: 1.0,
	}
	if cfg.Viewer != wantViewer {
		t.Fatalf("viewer = %+v, want %+v", cfg.Viewer, wantViewer)
	}

	wantGallery := config.GalleryConfig{
		Recursive: false,
		Sort:      "name",
		Reverse:   false,
		NoGallery: false,
	}
	if cfg.Gallery != wantGallery {
		t.Fatalf("gallery = %+v, want %+v", cfg.Gallery, wantGallery)
	}

	if cfg.Actions.Opener == nil || len(cfg.Actions.Opener) != 0 || !cfg.Actions.ConfirmTrash {
		t.Fatalf("actions = %+v, want empty non-nil opener and confirm_trash", cfg.Actions)
	}

	if cfg.Theme != config.DefaultTheme() {
		t.Fatalf("theme = %+v, want %+v", cfg.Theme, config.DefaultTheme())
	}

	wantTheme := config.ThemeConfig{
		BG:       "#000000",
		Border:   "#3a3a3a",
		FG:       "#f2f2f2",
		Muted:    "#9a9a9a",
		Dim:      "#6e6e6e",
		Accent:   "#e5e5e5",
		AccentFG: "",
	}
	if cfg.Theme != wantTheme {
		t.Fatalf("theme = %+v, want %+v", cfg.Theme, wantTheme)
	}

	if !slices.Equal(cfg.Keys.ZoomIn, []string{"+", "=", "z"}) {
		t.Fatalf("keys.zoom_in = %v, want defaults", cfg.Keys.ZoomIn)
	}
}

func TestLoadPartialOverridesKeepDefaults(t *testing.T) {
	xdg := isolateXDG(t)

	writeConfig(t, filepath.Join(xdg, "kiv", "config.toml"), `
[viewer]
bg = "checker"
borderless = true
zoom_step = 2.0

[gallery]
sort = "mtime"
no_gallery = true

[actions]
opener = ["feh", "--fullscreen"]

[theme]
accent = "#112233"
accent_fg = "15"

[keys]
quit = ["Q"]
trash = []
cycle_bg = ["B"]
`)

	cfg, err := config.Load(config.LoadOptions{})
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	want := config.Default()

	if cfg.Viewer.BG != "checker" || !cfg.Viewer.Borderless || cfg.Viewer.ZoomStep != 2.0 {
		t.Fatalf("unexpected viewer overrides: %+v", cfg.Viewer)
	}

	if cfg.Viewer.Protocol != want.Viewer.Protocol || !cfg.Viewer.Autoplay ||
		cfg.Viewer.PanStep != want.Viewer.PanStep ||
		cfg.Viewer.FinePanStep != want.Viewer.FinePanStep {
		t.Fatalf("viewer defaults lost: %+v", cfg.Viewer)
	}

	if cfg.Gallery.Sort != "mtime" || !cfg.Gallery.NoGallery || cfg.Gallery.Recursive {
		t.Fatalf("unexpected gallery: %+v", cfg.Gallery)
	}

	if !slices.Equal(cfg.Actions.Opener, []string{"feh", "--fullscreen"}) ||
		!cfg.Actions.ConfirmTrash {
		t.Fatalf("unexpected actions: %+v", cfg.Actions)
	}

	if cfg.Theme.Accent != "#112233" || cfg.Theme.AccentFG != "15" ||
		cfg.Theme.BG != want.Theme.BG || cfg.Theme.Border != want.Theme.Border ||
		cfg.Theme.FG != want.Theme.FG || cfg.Theme.Muted != want.Theme.Muted ||
		cfg.Theme.Dim != want.Theme.Dim {
		t.Fatalf("unexpected theme: %+v", cfg.Theme)
	}

	if !slices.Equal(cfg.Keys.Quit, []string{"Q"}) {
		t.Fatalf("keys.quit = %v, want [Q]", cfg.Keys.Quit)
	}

	if len(cfg.Keys.Trash) != 0 {
		t.Fatalf("keys.trash = %v, want empty (unbound)", cfg.Keys.Trash)
	}

	if !slices.Equal(cfg.Keys.CycleBG, []string{"B"}) {
		t.Fatalf("keys.cycle_bg = %v, want [B]", cfg.Keys.CycleBG)
	}

	if !slices.Equal(cfg.Keys.ZoomIn, []string{"+", "=", "z"}) {
		t.Fatalf("keys.zoom_in = %v, want defaults", cfg.Keys.ZoomIn)
	}
}

func TestLoadEnvAndNoConfigAndExplicitPath(t *testing.T) {
	xdg := isolateXDG(t)

	writeConfig(
		t,
		filepath.Join(xdg, "kiv", "config.toml"),
		"[viewer]\nbg = \"light\"\nborderless = true\n",
	)

	overridePath := filepath.Join(t.TempDir(), "custom.toml")
	writeConfig(t, overridePath, "[viewer]\nbg = \"checker\"\n")

	cfg, err := config.Load(config.LoadOptions{Path: overridePath})
	if err != nil {
		t.Fatalf("Load(Path) error = %v", err)
	}

	if cfg.Viewer.BG != "checker" || !cfg.Viewer.Borderless {
		t.Fatalf(
			"explicit path should layer over user config: bg=%q borderless=%v",
			cfg.Viewer.BG,
			cfg.Viewer.Borderless,
		)
	}

	t.Setenv("KIV_VIEWER_BG", "dark")
	t.Setenv("KIV_ACTIONS_CONFIRM_TRASH", "false")

	cfg, err = config.Load(config.LoadOptions{NoConfig: true})
	if err != nil {
		t.Fatalf("Load(NoConfig) error = %v", err)
	}

	if cfg.Viewer.BG != "dark" || cfg.Viewer.Borderless {
		t.Fatalf(
			"NoConfig should ignore user file and keep env: bg=%q borderless=%v",
			cfg.Viewer.BG,
			cfg.Viewer.Borderless,
		)
	}

	if cfg.Actions.ConfirmTrash {
		t.Fatal("KIV_ACTIONS_CONFIRM_TRASH=false was not applied")
	}

	cfg, err = config.Load(config.LoadOptions{Path: overridePath, NoConfig: true})
	if err != nil {
		t.Fatalf("Load(Path, NoConfig) error = %v", err)
	}

	if cfg.Viewer.BG != "dark" || cfg.Viewer.Borderless {
		t.Fatalf("env should beat explicit file and user file is skipped: %+v", cfg.Viewer)
	}
}

func TestInit(t *testing.T) {
	t.Run("creates loadable file at XDG path", func(t *testing.T) {
		xdg := isolateXDG(t)

		path, err := config.Init(config.LoadOptions{})
		if err != nil {
			t.Fatalf("Init() error = %v", err)
		}

		want := filepath.Join(xdg, "kiv", "config.toml")
		if path != want {
			t.Fatalf("Init() path = %q, want %q", path, want)
		}

		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read template: %v", err)
		}

		for _, section := range []string{"[viewer]", "[gallery]", "[actions]", "[theme]", "[keys]"} {
			if !strings.Contains(string(data), section) {
				t.Fatalf("template lacks %s:\n%s", section, data)
			}
		}

		cfg, err := config.Load(config.LoadOptions{})
		if err != nil {
			t.Fatalf("Load() of generated template error = %v", err)
		}

		want2 := config.Default()
		if cfg.Viewer != want2.Viewer || cfg.Gallery != want2.Gallery ||
			cfg.Theme != want2.Theme || cfg.Actions.ConfirmTrash != want2.Actions.ConfirmTrash ||
			len(cfg.Actions.Opener) != 0 ||
			!slices.Equal(cfg.Keys.Quit, want2.Keys.Quit) {
			t.Fatalf("generated template does not load back to defaults: %+v", cfg)
		}
	})

	t.Run("second init refuses to overwrite", func(t *testing.T) {
		isolateXDG(t)

		if _, err := config.Init(config.LoadOptions{}); err != nil {
			t.Fatalf("first Init() error = %v", err)
		}

		if _, err := config.Init(config.LoadOptions{}); !errors.Is(err, strata.ErrFileExists) {
			t.Fatalf("second Init() error = %v, want strata.ErrFileExists", err)
		}
	})

	t.Run("explicit path", func(t *testing.T) {
		isolateXDG(t)

		target := filepath.Join(t.TempDir(), "nested", "kiv.toml")

		path, err := config.Init(config.LoadOptions{Path: target})
		if err != nil {
			t.Fatalf("Init(Path) error = %v", err)
		}

		if path != target {
			t.Fatalf("Init(Path) path = %q, want %q", path, target)
		}

		if _, err := config.Load(config.LoadOptions{Path: target, NoConfig: true}); err != nil {
			t.Fatalf("Load() of generated file error = %v", err)
		}
	})

	t.Run("no config without path fails", func(t *testing.T) {
		isolateXDG(t)

		if _, err := config.Init(config.LoadOptions{NoConfig: true}); err == nil {
			t.Fatal("Init(NoConfig) succeeded, want error")
		}
	})
}

func TestLoadRejectsInvalidConfigs(t *testing.T) {
	tests := []struct {
		name    string
		content string
		wantErr string
		checkIs error
	}{
		{name: "unknown top-level key", content: "bgg = \"dark\"\n", checkIs: strata.ErrUnknownKey},
		{
			name:    "unknown viewer key",
			content: "[viewer]\nbgg = \"dark\"\n",
			checkIs: strata.ErrUnknownKey,
		},
		{
			name:    "unknown theme key",
			content: "[theme]\nbgg = \"#000000\"\n",
			checkIs: strata.ErrUnknownKey,
		},
		{
			name:    "unknown keys key",
			content: "[keys]\nzoon_in = [\"+\"]\n",
			checkIs: strata.ErrUnknownKey,
		},
		{name: "invalid bg", content: "[viewer]\nbg = \"neon\"\n", wantErr: "viewer.bg"},
		{
			name:    "invalid protocol",
			content: "[viewer]\nprotocol = \"sixel\"\n",
			wantErr: "viewer.protocol",
		},
		{name: "invalid sort", content: "[gallery]\nsort = \"random\"\n", wantErr: "gallery.sort"},
		{name: "zoom step 1", content: "[viewer]\nzoom_step = 1.0\n", wantErr: "viewer.zoom_step"},
		{
			name:    "zoom step 0.5",
			content: "[viewer]\nzoom_step = 0.5\n",
			wantErr: "viewer.zoom_step",
		},
		{
			name:    "zoom step negative",
			content: "[viewer]\nzoom_step = -2\n",
			wantErr: "viewer.zoom_step",
		},
		{
			name:    "zoom step nan",
			content: "[viewer]\nzoom_step = nan\n",
			wantErr: "viewer.zoom_step",
		},
		{
			name:    "zoom step inf",
			content: "[viewer]\nzoom_step = inf\n",
			wantErr: "viewer.zoom_step",
		},
		{name: "pan step 0", content: "[viewer]\npan_step = 0\n", wantErr: "viewer.pan_step"},
		{
			name:    "pan step negative",
			content: "[viewer]\npan_step = -1\n",
			wantErr: "viewer.pan_step",
		},
		{name: "pan step nan", content: "[viewer]\npan_step = nan\n", wantErr: "viewer.pan_step"},
		{
			name:    "fine pan step 0",
			content: "[viewer]\nfine_pan_step = 0\n",
			wantErr: "viewer.fine_pan_step",
		},
		{
			name:    "fine pan step negative",
			content: "[viewer]\nfine_pan_step = -0.5\n",
			wantErr: "viewer.fine_pan_step",
		},
		{name: "empty opener", content: "[actions]\nopener = [\"\"]\n", wantErr: "actions.opener"},
		{
			name:    "blank opener",
			content: "[actions]\nopener = [\"  \"]\n",
			wantErr: "actions.opener",
		},
		{name: "theme bg empty", content: "[theme]\nbg = \"\"\n", wantErr: "theme.bg"},
		{name: "theme bg name", content: "[theme]\nbg = \"blue\"\n", wantErr: "theme.bg"},
		{name: "theme bg short hex", content: "[theme]\nbg = \"#12345\"\n", wantErr: "theme.bg"},
		{name: "theme bg ansi too big", content: "[theme]\nbg = \"256\"\n", wantErr: "theme.bg"},
		{name: "theme bg negative", content: "[theme]\nbg = \"-1\"\n", wantErr: "theme.bg"},
		{name: "theme bg plus sign", content: "[theme]\nbg = \"+1\"\n", wantErr: "theme.bg"},
		{name: "theme bg spaced", content: "[theme]\nbg = \" 1\"\n", wantErr: "theme.bg"},
		{
			name:    "theme border terminal",
			content: "[theme]\nborder = \"terminal\"\n",
			wantErr: "theme.border",
		},
		{name: "theme border empty", content: "[theme]\nborder = \"\"\n", wantErr: "theme.border"},
		{
			name:    "theme border bad hex",
			content: "[theme]\nborder = \"#zzzzzz\"\n",
			wantErr: "theme.border",
		},
		{name: "theme fg empty", content: "[theme]\nfg = \"\"\n", wantErr: "theme.fg"},
		{
			name:    "theme muted terminal",
			content: "[theme]\nmuted = \"terminal\"\n",
			wantErr: "theme.muted",
		},
		{name: "theme dim empty", content: "[theme]\ndim = \"\"\n", wantErr: "theme.dim"},
		{name: "theme accent empty", content: "[theme]\naccent = \"\"\n", wantErr: "theme.accent"},
		{
			name:    "theme accent_fg terminal",
			content: "[theme]\naccent_fg = \"terminal\"\n",
			wantErr: "theme.accent_fg",
		},
		{
			name:    "theme accent_fg invalid",
			content: "[theme]\naccent_fg = \"invalid\"\n",
			wantErr: "theme.accent_fg",
		},
		{
			name:    "duplicate key binding",
			content: "[keys]\nquit = [\"+\"]\n",
			wantErr: "already bound",
		},
		{
			name:    "blank key binding",
			content: "[keys]\nquit = [\"   \"]\n",
			wantErr: "must not be empty",
		},
		{name: "reserved ctrl+c", content: "[keys]\nquit = [\"ctrl+c\"]\n", wantErr: "reserved"},
		{name: "reserved esc", content: "[keys]\nquit = [\"esc\"]\n", wantErr: "reserved"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			isolateXDG(t)

			path := filepath.Join(t.TempDir(), "bad.toml")
			writeConfig(t, path, tt.content)

			_, err := config.Load(config.LoadOptions{Path: path, NoConfig: true})
			if err == nil {
				t.Fatalf("Load() succeeded, want error")
			}

			if tt.checkIs != nil && !errors.Is(err, tt.checkIs) {
				t.Fatalf("error = %v, want errors.Is(_, %v)", err, tt.checkIs)
			}

			if tt.wantErr != "" && !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tt.wantErr)
			}
		})
	}
}

func TestLoadAcceptsValidThemeColors(t *testing.T) {
	tests := []struct {
		name    string
		content string
	}{
		{name: "terminal bg", content: "[theme]\nbg = \"terminal\"\n"},
		{name: "terminal bg mixed case", content: "[theme]\nbg = \"Terminal\"\n"},
		{name: "short hex", content: "[theme]\nbg = \"#abc\"\n"},
		{name: "long hex", content: "[theme]\nbg = \"#1e1e2e\"\n"},
		{name: "ansi zero", content: "[theme]\nbg = \"0\"\n"},
		{name: "ansi max", content: "[theme]\nbg = \"255\"\n"},
		{name: "empty accent_fg", content: "[theme]\naccent_fg = \"\"\n"},
		{name: "hex accent_fg", content: "[theme]\naccent_fg = \"#111111\"\n"},
		{name: "ansi border", content: "[theme]\nborder = \"240\"\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			isolateXDG(t)

			path := filepath.Join(t.TempDir(), "ok.toml")
			writeConfig(t, path, tt.content)

			if _, err := config.Load(config.LoadOptions{Path: path, NoConfig: true}); err != nil {
				t.Fatalf("Load() error = %v", err)
			}
		})
	}
}

func TestLoadRejectsMissingExplicitPath(t *testing.T) {
	isolateXDG(t)

	_, err := config.Load(config.LoadOptions{Path: filepath.Join(t.TempDir(), "nope.toml")})
	if err == nil {
		t.Fatal("Load() succeeded for missing explicit path, want error")
	}
}

func writeConfig(t *testing.T, path string, content string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}

	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}
