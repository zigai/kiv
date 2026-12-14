package config

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/zigai/strata"

	"github.com/zigai/kiv/internal/kitty"
	"github.com/zigai/kiv/internal/media"
)

const (
	AppName   = "kiv"
	EnvPrefix = "KIV_"

	ThemeTerminal = "terminal"

	defaultZoomStep    = 1.1
	defaultPanStep     = 6.0
	defaultFinePanStep = 1.0
	maxANSIColor       = 255
	shortHexLen        = 3
	longHexLen         = 6

	// configDirPerm keeps the config directory traversable so other tools can
	// reach the file while the file itself keeps its own mode.
	configDirPerm = 0o755
)

var (
	errBlankKey     = errors.New("key binding must not be empty")
	errReservedKey  = errors.New("key is reserved")
	errDuplicateKey = errors.New("key already bound")
	errInvalidColor = errors.New("invalid color: want #RGB, #RRGGBB, or 0-255")
	errTerminalOnly = errors.New(`"terminal" is only allowed for theme.bg`)
	errNotFinite    = errors.New("must be a finite number")
	errZoomStep     = errors.New("must be greater than 1")
	errNotPositive  = errors.New("must be greater than 0")
	errBlankOpener  = errors.New("opener command must not be empty")
)

type LoadOptions struct {
	Path     string
	NoConfig bool
}

type Config struct {
	Viewer  ViewerConfig  `toml:"viewer"`
	Gallery GalleryConfig `toml:"gallery"`
	Actions ActionsConfig `toml:"actions"`
	Theme   ThemeConfig   `toml:"theme"`
	Keys    KeysConfig    `toml:"keys"`
}

type ViewerConfig struct {
	BG          string  `toml:"bg"`
	Protocol    string  `toml:"protocol"`
	Borderless  bool    `toml:"borderless"`
	Native      bool    `toml:"native"`
	Compare     bool    `toml:"compare"`
	Watch       bool    `toml:"watch"`
	Autoplay    bool    `toml:"autoplay"`
	ResizePopup bool    `toml:"resize_popup"`
	ZoomStep    float64 `toml:"zoom_step"`
	PanStep     float64 `toml:"pan_step"`
	FinePanStep float64 `toml:"fine_pan_step"`
}

type GalleryConfig struct {
	Recursive bool   `toml:"recursive"`
	Sort      string `toml:"sort"`
	Reverse   bool   `toml:"reverse"`
	NoGallery bool   `toml:"no_gallery"`
}

type ActionsConfig struct {
	Opener       []string `toml:"opener"`
	ConfirmTrash bool     `toml:"confirm_trash"`
}

type ThemeConfig struct {
	BG       string `toml:"bg"`
	Border   string `toml:"border"`
	FG       string `toml:"fg"`
	Muted    string `toml:"muted"`
	Dim      string `toml:"dim"`
	Accent   string `toml:"accent"`
	AccentFG string `toml:"accent_fg"`
}

type KeysConfig struct {
	ZoomIn           []string `toml:"zoom_in"`
	ZoomOut          []string `toml:"zoom_out"`
	Fit              []string `toml:"fit"`
	FitWidth         []string `toml:"fit_width"`
	FitHeight        []string `toml:"fit_height"`
	Native           []string `toml:"native"`
	PanLeft          []string `toml:"pan_left"`
	PanRight         []string `toml:"pan_right"`
	PanUp            []string `toml:"pan_up"`
	PanDown          []string `toml:"pan_down"`
	FinePanLeft      []string `toml:"fine_pan_left"`
	FinePanRight     []string `toml:"fine_pan_right"`
	FinePanUp        []string `toml:"fine_pan_up"`
	FinePanDown      []string `toml:"fine_pan_down"`
	NextImage        []string `toml:"next_image"`
	PrevImage        []string `toml:"prev_image"`
	FirstImage       []string `toml:"first_image"`
	LastImage        []string `toml:"last_image"`
	SetAnchor        []string `toml:"set_anchor"`
	Compare          []string `toml:"compare"`
	CycleBG          []string `toml:"cycle_bg"`
	RotateCW         []string `toml:"rotate_cw"`
	RotateCCW        []string `toml:"rotate_ccw"`
	FlipH            []string `toml:"flip_h"`
	FlipV            []string `toml:"flip_v"`
	TogglePlay       []string `toml:"toggle_play"`
	PrevFrame        []string `toml:"prev_frame"`
	NextFrame        []string `toml:"next_frame"`
	Borderless       []string `toml:"borderless"`
	Reload           []string `toml:"reload"`
	Watch            []string `toml:"watch"`
	Mark             []string `toml:"mark"`
	Trash            []string `toml:"trash"`
	CopyPath         []string `toml:"copy_path"`
	CopyImage        []string `toml:"copy_image"`
	OpenExternal     []string `toml:"open_external"`
	OpenExternalQuit []string `toml:"open_external_quit"`
	Help             []string `toml:"help"`
	Info             []string `toml:"info"`
	Jump             []string `toml:"jump"`
	Quit             []string `toml:"quit"`
}

type KeyBinding struct {
	Name string
	Keys []string
}

func Default() Config {
	var cfg Config
	cfg.SetDefaults()

	return cfg
}

func DefaultKeys() KeysConfig {
	var keys KeysConfig
	keys.SetDefaults()

	return keys
}

func DefaultTheme() ThemeConfig {
	return ThemeConfig{
		BG:       "#000000",
		Border:   "#3a3a3a",
		FG:       "#f2f2f2",
		Muted:    "#9a9a9a",
		Dim:      "#6e6e6e",
		Accent:   "#e5e5e5",
		AccentFG: "",
	}
}

func IsTerminalBG(bg string) bool {
	return strings.EqualFold(bg, ThemeTerminal)
}

func (c *Config) SetDefaults() {
	c.Viewer = ViewerConfig{
		BG:          "dark",
		Protocol:    "auto",
		Borderless:  false,
		Native:      false,
		Compare:     false,
		Watch:       false,
		Autoplay:    true,
		ResizePopup: true,
		ZoomStep:    defaultZoomStep,
		PanStep:     defaultPanStep,
		FinePanStep: defaultFinePanStep,
	}
	c.Gallery = GalleryConfig{
		Recursive: false,
		Sort:      "name",
		Reverse:   false,
		NoGallery: false,
	}
	c.Actions = ActionsConfig{
		Opener:       []string{},
		ConfirmTrash: true,
	}
	c.Theme = DefaultTheme()
	c.Keys.SetDefaults()
}

func (k *KeysConfig) SetDefaults() {
	k.ZoomIn = []string{"+", "=", "z"}
	k.ZoomOut = []string{"-", "_"}
	k.Fit = []string{"0", "f"}
	k.FitWidth = []string{"w"}
	k.FitHeight = []string{"e"}
	k.Native = []string{"1"}
	k.PanLeft = []string{"left", "h"}
	k.PanRight = []string{"right", "l"}
	k.PanUp = []string{"up", "k"}
	k.PanDown = []string{"down", "j"}
	k.FinePanLeft = []string{"H", "shift+left"}
	k.FinePanRight = []string{"L", "shift+right"}
	k.FinePanUp = []string{"K", "shift+up"}
	k.FinePanDown = []string{"J", "shift+down"}
	k.NextImage = []string{"]", "n", "pgdown"}
	k.PrevImage = []string{"[", "p", "pgup"}
	k.FirstImage = []string{"g", "home"}
	k.LastImage = []string{"G", "end"}
	k.SetAnchor = []string{"m"}
	k.Compare = []string{"space", "b"}
	k.CycleBG = []string{"t"}
	k.RotateCW = []string{"r"}
	k.RotateCCW = []string{"R"}
	k.FlipH = []string{"x"}
	k.FlipV = []string{"X"}
	k.TogglePlay = []string{"a"}
	k.PrevFrame = []string{","}
	k.NextFrame = []string{"."}
	k.Borderless = []string{"tab"}
	k.Reload = []string{"ctrl+r"}
	k.Watch = []string{"W"}
	k.Mark = []string{"s", "*"}
	k.Trash = []string{"d", "delete"}
	k.CopyPath = []string{"y"}
	k.CopyImage = []string{"Y"}
	k.OpenExternal = []string{"o"}
	k.OpenExternalQuit = []string{"O"}
	k.Help = []string{"?"}
	k.Info = []string{"i"}
	k.Jump = []string{"/"}
	k.Quit = []string{"q"}
}

func (k *KeysConfig) Bindings() []KeyBinding {
	return []KeyBinding{
		{Name: "zoom_in", Keys: k.ZoomIn},
		{Name: "zoom_out", Keys: k.ZoomOut},
		{Name: "fit", Keys: k.Fit},
		{Name: "fit_width", Keys: k.FitWidth},
		{Name: "fit_height", Keys: k.FitHeight},
		{Name: "native", Keys: k.Native},
		{Name: "pan_left", Keys: k.PanLeft},
		{Name: "pan_right", Keys: k.PanRight},
		{Name: "pan_up", Keys: k.PanUp},
		{Name: "pan_down", Keys: k.PanDown},
		{Name: "fine_pan_left", Keys: k.FinePanLeft},
		{Name: "fine_pan_right", Keys: k.FinePanRight},
		{Name: "fine_pan_up", Keys: k.FinePanUp},
		{Name: "fine_pan_down", Keys: k.FinePanDown},
		{Name: "next_image", Keys: k.NextImage},
		{Name: "prev_image", Keys: k.PrevImage},
		{Name: "first_image", Keys: k.FirstImage},
		{Name: "last_image", Keys: k.LastImage},
		{Name: "set_anchor", Keys: k.SetAnchor},
		{Name: "compare", Keys: k.Compare},
		{Name: "cycle_bg", Keys: k.CycleBG},
		{Name: "rotate_cw", Keys: k.RotateCW},
		{Name: "rotate_ccw", Keys: k.RotateCCW},
		{Name: "flip_h", Keys: k.FlipH},
		{Name: "flip_v", Keys: k.FlipV},
		{Name: "toggle_play", Keys: k.TogglePlay},
		{Name: "prev_frame", Keys: k.PrevFrame},
		{Name: "next_frame", Keys: k.NextFrame},
		{Name: "borderless", Keys: k.Borderless},
		{Name: "reload", Keys: k.Reload},
		{Name: "watch", Keys: k.Watch},
		{Name: "mark", Keys: k.Mark},
		{Name: "trash", Keys: k.Trash},
		{Name: "copy_path", Keys: k.CopyPath},
		{Name: "copy_image", Keys: k.CopyImage},
		{Name: "open_external", Keys: k.OpenExternal},
		{Name: "open_external_quit", Keys: k.OpenExternalQuit},
		{Name: "help", Keys: k.Help},
		{Name: "info", Keys: k.Info},
		{Name: "jump", Keys: k.Jump},
		{Name: "quit", Keys: k.Quit},
	}
}

func (c *Config) ValidateWith(meta *strata.Metadata) error {
	var errs []error

	check := func(key string, err error) {
		if err != nil {
			errs = append(errs, wrapMetaError(meta, key, err))
		}
	}

	_, err := media.ParseBackground(c.Viewer.BG)
	check("viewer.bg", err)

	_, err = kitty.ParseProtocol(c.Viewer.Protocol)
	check("viewer.protocol", err)

	_, err = media.ParseSortMode(c.Gallery.Sort)
	check("gallery.sort", err)

	check("viewer.zoom_step", validateZoomStep(c.Viewer.ZoomStep))
	check("viewer.pan_step", validatePositive(c.Viewer.PanStep))
	check("viewer.fine_pan_step", validatePositive(c.Viewer.FinePanStep))

	if len(c.Actions.Opener) > 0 && strings.TrimSpace(c.Actions.Opener[0]) == "" {
		check("actions.opener", errBlankOpener)
	}

	check("theme.bg", validateThemeBG(c.Theme.BG))
	check("theme.border", validateColor(c.Theme.Border))
	check("theme.fg", validateColor(c.Theme.FG))
	check("theme.muted", validateColor(c.Theme.Muted))
	check("theme.dim", validateColor(c.Theme.Dim))
	check("theme.accent", validateColor(c.Theme.Accent))

	if c.Theme.AccentFG != "" {
		check("theme.accent_fg", validateColor(c.Theme.AccentFG))
	}

	errs = append(errs, validateKeys(c.Keys, meta)...)

	return errors.Join(errs...)
}

func Load(opts LoadOptions) (Config, error) {
	cfg, err := strata.Load[Config](strataOptions(opts)...)
	if err != nil {
		return Config{}, fmt.Errorf("load config: %w", err)
	}

	return cfg, nil
}

func Init(opts LoadOptions) (string, error) {
	path, err := strata.EditPath(strataOptions(opts)...)
	if err != nil {
		return "", fmt.Errorf("resolve config path: %w", err)
	}

	if err := os.MkdirAll(filepath.Dir(path), configDirPerm); err != nil {
		return "", fmt.Errorf("create config directory: %w", err)
	}

	if err := strata.Init[Config](path); err != nil {
		return "", fmt.Errorf("init config: %w", err)
	}

	return path, nil
}

func validateZoomStep(v float64) error {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return errNotFinite
	}

	if v <= 1 {
		return errZoomStep
	}

	return nil
}

func validatePositive(v float64) error {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return errNotFinite
	}

	if v <= 0 {
		return errNotPositive
	}

	return nil
}

func validateThemeBG(s string) error {
	if IsTerminalBG(s) {
		return nil
	}

	return validateColor(s)
}

func validateColor(s string) error {
	if IsTerminalBG(s) {
		return errTerminalOnly
	}

	if hex, ok := strings.CutPrefix(s, "#"); ok {
		if (len(hex) == shortHexLen || len(hex) == longHexLen) && isHex(hex) {
			return nil
		}

		return fmt.Errorf("%w: %q", errInvalidColor, s)
	}

	if isDigits(s) {
		if n, err := strconv.Atoi(s); err == nil && n <= maxANSIColor {
			return nil
		}
	}

	return fmt.Errorf("%w: %q", errInvalidColor, s)
}

func isHex(s string) bool {
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') && (r < 'A' || r > 'F') {
			return false
		}
	}

	return true
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}

	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}

	return true
}

func validateKeys(keys KeysConfig, meta *strata.Metadata) []error {
	var errs []error

	seen := make(map[string]string)

	for _, binding := range keys.Bindings() {
		configKey := "keys." + binding.Name
		for _, raw := range binding.Keys {
			key := strings.TrimSpace(raw)
			if key == "" {
				errs = append(errs, wrapMetaError(meta, configKey, errBlankKey))

				continue
			}

			if key == "ctrl+c" || key == "esc" {
				errs = append(
					errs,
					wrapMetaError(meta, configKey, fmt.Errorf("%w: %q", errReservedKey, key)),
				)

				continue
			}

			if owner, ok := seen[key]; ok {
				errs = append(
					errs,
					wrapMetaError(
						meta,
						configKey,
						fmt.Errorf("%w: %q (also bound to %s)", errDuplicateKey, key, owner),
					),
				)

				continue
			}

			seen[key] = binding.Name
		}
	}

	return errs
}

func wrapMetaError(meta *strata.Metadata, key string, err error) error {
	if meta == nil {
		return fmt.Errorf("%s: %w", key, err)
	}

	// ConfigError already carries the key, the offending value, and the layer
	// that supplied it; wrapping it here would repeat the key and hide its
	// origin rendering.
	return meta.NewConfigError(key, err) //nolint:wrapcheck // pass-through diagnostic
}

func strataOptions(opts LoadOptions) []strata.Option {
	strataOpts := []strata.Option{
		strata.WithAppName(AppName),
		strata.WithFormats("toml"),
		strata.WithEnvPrefix(EnvPrefix),
		strata.WithStrict(),
	}

	if opts.NoConfig {
		strataOpts = append(strataOpts, strata.WithoutFileDiscovery())
	}

	if opts.Path != "" {
		strataOpts = append(strataOpts, strata.WithPath(opts.Path))
	}

	return strataOpts
}
