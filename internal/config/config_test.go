package config_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/zigai/strata"
	"golang.org/x/sys/unix"

	"github.com/zigai/kiv/internal/config"
	"github.com/zigai/kiv/internal/keymap"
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

	cfg, err := config.Load(config.Options{})
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	wantViewer := config.ViewerConfig{
		BG:              "dark",
		Protocol:        "auto",
		Borderless:      false,
		Native:          false,
		Compare:         false,
		Watch:           false,
		Autoplay:        true,
		ResizePopup:     true,
		ZoomStep:        1.1,
		PanStep:         6.0,
		FinePanStep:     1.0,
		ZoomPopupHeight: 90,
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

	assertKeys(t, "keys.global.quit", cfg.Keys.Global["quit"], []string{"ctrl+c"})
	assertKeys(t, "keys.viewer.quit", cfg.Keys.Viewer["quit"], []string{"q", "esc"})
	assertKeys(t, "keys.viewer.zoom_in", cfg.Keys.Viewer["zoom_in"], []string{"+", "=", "z"})
	assertKeys(t, "keys.picker.accept", cfg.Keys.Picker["accept"], []string{"enter"})
	assertKeys(t, "keys.confirm.confirm", cfg.Keys.Confirm["confirm"], []string{"y", "Y"})

	panLeft, ok := cfg.Keys.Viewer["pan_left"]
	if !ok || panLeft == nil || len(panLeft) != 0 {
		t.Fatalf("keys.viewer.pan_left = %#v, want empty non-nil slice", panLeft)
	}

	if _, err := cfg.Keys.Compile(); err != nil {
		t.Fatalf("Keys.Compile() error = %v", err)
	}
}

func TestKeysConfigToMapToleratesNilScopes(t *testing.T) {
	var keys config.KeysConfig

	if got := keys.Bindings(); len(got) != len(keymap.AllScopes()) {
		t.Fatalf("ToMap() has %d scopes, want %d", len(got), len(keymap.AllScopes()))
	}

	km, err := keys.Compile()
	if err != nil {
		t.Fatalf("Compile() of empty keys error = %v", err)
	}

	if km == nil {
		t.Fatal("Compile() of empty keys returned nil keymap")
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

[keys.global]
quit = []

[keys.viewer]
quit = ["q"]
first_image = ["g g", "home"]
pan_edge_top = ["t"]
cycle_bg = []
trash = []

[keys.overlay]
quit = []
close_overlay = ["q"]

[keys.picker]
cancel = ["ctrl+c", "esc"]

[keys.confirm]
confirm = ["enter"]
`)

	cfg, err := config.Load(config.Options{})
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

	assertKeys(t, "keys.global.quit", cfg.Keys.Global["quit"], []string{})
	assertKeys(t, "keys.viewer.quit", cfg.Keys.Viewer["quit"], []string{"q"})
	assertKeys(
		t,
		"keys.viewer.first_image",
		cfg.Keys.Viewer["first_image"],
		[]string{"g g", "home"},
	)
	assertKeys(t, "keys.viewer.pan_edge_top", cfg.Keys.Viewer["pan_edge_top"], []string{"t"})
	assertKeys(t, "keys.viewer.cycle_bg", cfg.Keys.Viewer["cycle_bg"], []string{})
	assertKeys(t, "keys.viewer.trash", cfg.Keys.Viewer["trash"], []string{})
	assertKeys(t, "keys.overlay.close_overlay", cfg.Keys.Overlay["close_overlay"], []string{"q"})
	assertKeys(t, "keys.picker.cancel", cfg.Keys.Picker["cancel"], []string{"ctrl+c", "esc"})
	assertKeys(t, "keys.confirm.confirm", cfg.Keys.Confirm["confirm"], []string{"enter"})

	assertKeys(t, "keys.viewer.zoom_in", cfg.Keys.Viewer["zoom_in"], []string{"+", "=", "z"})
	assertKeys(t, "keys.viewer.reload", cfg.Keys.Viewer["reload"], []string{"ctrl+r"})
	assertKeys(t, "keys.overlay.toggle_help", cfg.Keys.Overlay["toggle_help"], []string{"?"})
	assertKeys(t, "keys.overlay.quit", cfg.Keys.Overlay["quit"], []string{})
	assertKeys(
		t,
		"keys.overlay.scroll_down",
		cfg.Keys.Overlay["scroll_down"],
		[]string{"down", "j"},
	)
	assertKeys(t, "keys.picker.accept", cfg.Keys.Picker["accept"], []string{"enter"})
	assertKeys(t, "keys.confirm.cancel", cfg.Keys.Confirm["cancel"], []string{"n", "N", "esc"})
	assertKeys(t, "keys.help.toggle_unbound", cfg.Keys.Help["toggle_unbound"], []string{"u"})

	if _, err := cfg.Keys.Compile(); err != nil {
		t.Fatalf("Keys.Compile() error = %v", err)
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

	cfg, err := config.Load(config.Options{Path: overridePath})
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

	cfg, err = config.Load(config.Options{NoConfig: true})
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

	cfg, err = config.Load(config.Options{Path: overridePath, NoConfig: true})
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

		path, err := config.Init(config.Options{})
		if err != nil {
			t.Fatalf("Init() error = %v", err)
		}

		wantPath := filepath.Join(xdg, "kiv", "config.toml")
		if path != wantPath {
			t.Fatalf("Init() path = %q, want %q", path, wantPath)
		}

		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read template: %v", err)
		}

		sections := []string{
			"[viewer]", "[gallery]", "[actions]", "[theme]",
			"[keys.global]", "[keys.viewer]", "[keys.overlay]", "[keys.help]",
			"[keys.info]", "[keys.picker]", "[keys.confirm]",
		}
		for _, section := range sections {
			if !strings.Contains(string(data), section) {
				t.Fatalf("template lacks %s:\n%s", section, data)
			}
		}

		cfg, err := config.Load(config.Options{})
		if err != nil {
			t.Fatalf("Load() of generated template error = %v", err)
		}

		if !strings.Contains(string(data), "pan_left = []") {
			t.Fatalf("template lacks unbound actions:\n%s", data)
		}

		wantCfg := config.Default()
		if cfg.Viewer != wantCfg.Viewer || cfg.Gallery != wantCfg.Gallery ||
			cfg.Theme != wantCfg.Theme || cfg.Actions.ConfirmTrash != wantCfg.Actions.ConfirmTrash ||
			len(cfg.Actions.Opener) != 0 || !reflect.DeepEqual(cfg.Keys, wantCfg.Keys) {
			t.Fatalf("generated template does not load back to defaults: %+v", cfg)
		}
	})

	t.Run("second init refuses to overwrite", func(t *testing.T) {
		isolateXDG(t)

		if _, err := config.Init(config.Options{}); err != nil {
			t.Fatalf("first Init() error = %v", err)
		}

		if _, err := config.Init(config.Options{}); !errors.Is(err, strata.ErrFileExists) {
			t.Fatalf("second Init() error = %v, want strata.ErrFileExists", err)
		}
	})

	t.Run("explicit path", func(t *testing.T) {
		isolateXDG(t)

		target := filepath.Join(t.TempDir(), "nested", "kiv.toml")

		path, err := config.Init(config.Options{Path: target})
		if err != nil {
			t.Fatalf("Init(Path) error = %v", err)
		}

		if path != target {
			t.Fatalf("Init(Path) path = %q, want %q", path, target)
		}

		if _, err := config.Load(config.Options{Path: target, NoConfig: true}); err != nil {
			t.Fatalf("Load() of generated file error = %v", err)
		}
	})

	t.Run("no config without path fails", func(t *testing.T) {
		isolateXDG(t)

		if _, err := config.Init(config.Options{NoConfig: true}); err == nil {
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
			name:    "unknown keys scope",
			content: "[keys.bogus]\nquit = [\"q\"]\n",
			checkIs: strata.ErrUnknownKey,
		},
		{
			name:    "flat keys action",
			content: "[keys]\nzoom_in = [\"+\"]\n",
			checkIs: strata.ErrUnknownKey,
		},
		{
			name:    "unknown action in scope",
			content: "[keys.viewer]\nzoon_in = [\"+\"]\n",
			wantErr: "did you mean \"zoom_in\"",
			checkIs: keymap.ErrUnknownAction,
		},
		{
			name:    "action from another scope",
			content: "[keys.picker]\nzoom_in = [\"+\"]\n",
			wantErr: "keys.picker.zoom_in",
			checkIs: keymap.ErrUnknownAction,
		},
		{
			name:    "prefix conflict",
			content: "[keys.viewer]\nfirst_image = [\"g g\"]\nlast_image = [\"g\"]\n",
			wantErr: "keys.viewer",
			checkIs: keymap.ErrPrefixConflict,
		},
		{
			name:    "invalid key syntax",
			content: "[keys.viewer]\nquit = [\"ctr+q\"]\n",
			wantErr: "keys.viewer.quit",
			checkIs: keymap.ErrInvalidKey,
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
			content: "[keys.viewer]\nquit = [\"+\"]\n",
			wantErr: "keys.viewer.quit",
			checkIs: keymap.ErrDuplicateBinding,
		},
		{
			name:    "blank key binding",
			content: "[keys.viewer]\nquit = [\"   \"]\n",
			wantErr: "keys.viewer.quit",
			checkIs: keymap.ErrBlankBinding,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			isolateXDG(t)

			path := filepath.Join(t.TempDir(), "bad.toml")
			writeConfig(t, path, tt.content)

			_, err := config.Load(config.Options{Path: path, NoConfig: true})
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

			if _, err := config.Load(config.Options{Path: path, NoConfig: true}); err != nil {
				t.Fatalf("Load() error = %v", err)
			}
		})
	}
}

func TestLoadAcceptsSameKeyInDifferentScopes(t *testing.T) {
	tests := []struct {
		name    string
		content string
	}{
		{
			name:    "viewer and overlay",
			content: "[keys.viewer]\nquit = [\"q\"]\n\n[keys.overlay]\nquit = []\nclose_overlay = [\"q\"]\n",
		},
		{name: "picker ctrl+c", content: "[keys.picker]\ncancel = [\"ctrl+c\"]\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			isolateXDG(t)

			path := filepath.Join(t.TempDir(), "ok.toml")
			writeConfig(t, path, tt.content)

			if _, err := config.Load(config.Options{Path: path, NoConfig: true}); err != nil {
				t.Fatalf("Load() error = %v", err)
			}
		})
	}
}

func TestLoadKeyErrorProvenance(t *testing.T) {
	tests := []struct {
		name      string
		content   string
		checkIs   error
		wantParts []string
	}{
		{
			name:      "duplicate blames user file instead of default",
			content:   "[keys.viewer]\nquit = [\"+\"]\n",
			checkIs:   keymap.ErrDuplicateBinding,
			wantParts: []string{"keys.viewer.quit", "bad.toml", "zoom_in"},
		},
		{
			name:      "prefix conflict blames user file instead of default",
			content:   "[keys.viewer]\nquit = [\"g g\"]\n",
			checkIs:   keymap.ErrPrefixConflict,
			wantParts: []string{"keys.viewer.quit", "bad.toml", "first_image"},
		},
		{
			name:      "dotted unknown action preserves file origin",
			content:   "[keys.viewer]\n\"pan.left\" = [\"h\"]\n",
			checkIs:   keymap.ErrUnknownAction,
			wantParts: []string{"bad.toml", "pan.left"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			isolateXDG(t)

			path := filepath.Join(t.TempDir(), "bad.toml")
			writeConfig(t, path, tt.content)

			_, err := config.Load(config.Options{Path: path, NoConfig: true})
			if err == nil {
				t.Fatal("Load() succeeded, want error")
			}

			if !errors.Is(err, tt.checkIs) {
				t.Fatalf("error = %v, want errors.Is(_, %v)", err, tt.checkIs)
			}

			msg := err.Error()
			for _, part := range tt.wantParts {
				if !strings.Contains(msg, part) {
					t.Errorf("error %q missing %q", msg, part)
				}
			}
		})
	}
}

func TestLoadRejectsMissingExplicitPath(t *testing.T) {
	isolateXDG(t)

	_, err := config.Load(config.Options{Path: filepath.Join(t.TempDir(), "nope.toml")})
	if err == nil {
		t.Fatal("Load() succeeded for missing explicit path, want error")
	}
}

func TestLoadRejectsFIFOWithoutBlocking(t *testing.T) {
	isolateXDG(t)

	fifo := filepath.Join(t.TempDir(), "cfg.toml")
	if err := unix.Mkfifo(fifo, 0o600); err != nil {
		t.Fatalf("mkfifo: %v", err)
	}

	_, err := config.Load(config.Options{Path: fifo})
	if !errors.Is(err, strata.ErrPathNotRegular) {
		t.Fatalf("Load(FIFO) error = %v, want strata.ErrPathNotRegular", err)
	}
}

func TestRelativeXDGConfigPathsAreIgnored(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	relHome := filepath.Join(root, "rel-home")
	relDirs := filepath.Join(root, "rel-dirs")

	writeConfig(
		t,
		filepath.Join(home, ".config", "kiv", "config.toml"),
		"[viewer]\nborderless = true\n",
	)
	writeConfig(t, filepath.Join(relHome, "kiv", "config.toml"), "[viewer]\nborderless = false\n")
	writeConfig(t, filepath.Join(relDirs, "kiv", "config.toml"), "[viewer]\nborderless = false\n")

	t.Chdir(root)
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "rel-home")
	t.Setenv("XDG_CONFIG_DIRS", "rel-dirs")

	cfg, err := config.Load(config.Options{})
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if !cfg.Viewer.Borderless {
		t.Fatal("relative XDG_CONFIG_HOME/XDG_CONFIG_DIRS overrode $HOME/.config")
	}

	initPath, err := config.Init(config.Options{})
	if !errors.Is(err, strata.ErrFileExists) {
		t.Fatalf(
			"Init() with existing $HOME config error = %v, want ErrFileExists (path=%q)",
			err,
			initPath,
		)
	}
}

func TestEnvListCommaAndQuoting(t *testing.T) {
	t.Run("quoted and escaped commas in opener", func(t *testing.T) {
		isolateXDG(t)
		t.Setenv("KIV_ACTIONS_OPENER", `my-open,--opt="a,b",x\,y`)

		cfg, err := config.Load(config.Options{NoConfig: true})
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}

		want := []string{"my-open", "--opt=a,b", "x,y"}
		if !slices.Equal(cfg.Actions.Opener, want) {
			t.Fatalf("actions.opener = %q, want %q", cfg.Actions.Opener, want)
		}
	})

	t.Run("bare comma explains separator rule", func(t *testing.T) {
		isolateXDG(t)
		t.Setenv("KIV_ACTIONS_OPENER", ",")

		_, err := config.Load(config.Options{NoConfig: true})
		if err == nil {
			t.Fatal("Load() succeeded for bare comma, want error")
		}

		if !strings.Contains(err.Error(), "comma separates items") {
			t.Fatalf("error = %q, want separator explanation", err.Error())
		}
	})

	t.Run("unterminated quote fails", func(t *testing.T) {
		isolateXDG(t)
		t.Setenv("KIV_ACTIONS_OPENER", `"`)

		if _, err := config.Load(config.Options{NoConfig: true}); err == nil {
			t.Fatal("Load() succeeded for unterminated quote, want error")
		}
	})
}

func assertKeys(t *testing.T, name string, got []string, want []string) {
	t.Helper()

	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", name, got, want)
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
