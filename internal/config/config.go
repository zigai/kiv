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

	"github.com/zigai/kiv/internal/keymap"
	"github.com/zigai/kiv/internal/kitty"
	"github.com/zigai/kiv/internal/media"
)

const (
	AppName   = "kiv"
	EnvPrefix = "KIV_"

	ThemeTerminal = "terminal"

	defaultZoomStep        = 1.1
	defaultPanStep         = 6.0
	defaultFinePanStep     = 1.0
	defaultZoomPopupHeight = 90
	maxPercent             = 100
	maxANSIColor           = 255
	shortHexLen            = 3
	longHexLen             = 6

	// configDirPerm keeps the config directory traversable so other tools can
	// reach the file while the file itself keeps its own mode.
	configDirPerm = 0o755
)

var (
	errInvalidColor      = errors.New("invalid color: want #RGB, #RRGGBB, or 0-255")
	errTerminalOnly      = errors.New(`"terminal" is only allowed for theme.bg`)
	errNotFinite         = errors.New("must be a finite number")
	errZoomStepTooSmall  = errors.New("must be greater than 1")
	errNotPositive       = errors.New("must be greater than 0")
	errNotPercent        = errors.New("must be between 1 and 100")
	errBlankOpener       = errors.New("opener command must not be empty")
	errUnterminatedQuote = errors.New("unterminated quote in environment list")
	errEnvCommaSeparator = errors.New(
		`comma separates items in environment variables; quote (",") or escape (\,) a literal comma`,
	)
)

type envListParser struct {
	buf     strings.Builder
	quoted  bool
	inQuote bool
	escaped bool
}

type Options struct {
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
	// ZoomPopupHeight is the tmux popup height after zooming in, in percent of
	// the terminal height.
	ZoomPopupHeight int     `toml:"zoom_popup_height"`
	PanStep         float64 `toml:"pan_step"`
	FinePanStep     float64 `toml:"fine_pan_step"`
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

//nolint:recvcheck // SetDefaults must mutate; ToMap and Compile are read-only and keep value receivers
type KeysConfig struct {
	Global  map[string][]string `toml:"global"`
	Viewer  map[string][]string `toml:"viewer"`
	Overlay map[string][]string `toml:"overlay"`
	Help    map[string][]string `toml:"help"`
	Info    map[string][]string `toml:"info"`
	Picker  map[string][]string `toml:"picker"`
	Confirm map[string][]string `toml:"confirm"`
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
		BG:              "dark",
		Protocol:        "auto",
		Borderless:      false,
		Native:          false,
		Compare:         false,
		Watch:           false,
		Autoplay:        true,
		ResizePopup:     true,
		ZoomStep:        defaultZoomStep,
		PanStep:         defaultPanStep,
		FinePanStep:     defaultFinePanStep,
		ZoomPopupHeight: defaultZoomPopupHeight,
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
	defaults := keymap.DefaultBindings()
	k.Global = defaults[keymap.ScopeGlobal]
	k.Viewer = defaults[keymap.ScopeViewer]
	k.Overlay = defaults[keymap.ScopeOverlay]
	k.Help = defaults[keymap.ScopeHelp]
	k.Info = defaults[keymap.ScopeInfo]
	k.Picker = defaults[keymap.ScopePicker]
	k.Confirm = defaults[keymap.ScopeConfirm]
}

func (k KeysConfig) Bindings() map[keymap.Scope]map[string][]string {
	return map[keymap.Scope]map[string][]string{
		keymap.ScopeGlobal:  k.Global,
		keymap.ScopeViewer:  k.Viewer,
		keymap.ScopeOverlay: k.Overlay,
		keymap.ScopeHelp:    k.Help,
		keymap.ScopeInfo:    k.Info,
		keymap.ScopePicker:  k.Picker,
		keymap.ScopeConfirm: k.Confirm,
	}
}

func (k KeysConfig) Compile() (*keymap.Keymap, error) {
	km, validationErrs := keymap.Compile(k.Bindings())
	if len(validationErrs) > 0 {
		errs := make([]error, len(validationErrs))
		for i, e := range validationErrs {
			errs[i] = e
		}

		return nil, fmt.Errorf("compile keymap: %w", errors.Join(errs...))
	}

	return km, nil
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
	check("viewer.zoom_popup_height", validatePercent(c.Viewer.ZoomPopupHeight))

	if len(c.Actions.Opener) > 0 && strings.TrimSpace(c.Actions.Opener[0]) == "" {
		openerErr := errBlankOpener
		if origin, ok := meta.Where("actions.opener"); ok &&
			origin.Source == strata.SourceEnv &&
			strings.Contains(origin.RawValue, ",") {
			openerErr = fmt.Errorf("%w: %w", errBlankOpener, errEnvCommaSeparator)
		}

		check("actions.opener", openerErr)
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

func Load(opts Options) (Config, error) {
	cfg, err := strata.Load[Config](strataOptions(opts)...)
	if err != nil {
		return Config{}, fmt.Errorf("load config: %w", err)
	}

	return cfg, nil
}

func Init(opts Options) (string, error) {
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
		return errZoomStepTooSmall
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

func validatePercent(v int) error {
	if v < 1 || v > maxPercent {
		return errNotPercent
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
	_, validationErrs := keymap.Compile(keys.Bindings())

	errs := make([]error, 0, len(validationErrs))

	for _, e := range validationErrs {
		e = attributeConflict(e, meta)

		configKey := strataKey("keys", string(e.Scope))
		if e.Action != "" {
			configKey = strataKey("keys", string(e.Scope), e.Action)
		}

		errs = append(errs, wrapMetaError(meta, configKey, e.Err))
	}

	return errs
}

func attributeConflict(e keymap.ValidationError, meta *strata.Metadata) keymap.ValidationError {
	if meta == nil || e.ConflictWith == "" || e.ConflictWith == e.Action {
		return e
	}

	actionOrigin, actionOK := meta.Where(strataKey("keys", string(e.Scope), e.Action))
	otherOrigin, otherOK := meta.Where(strataKey("keys", string(e.Scope), e.ConflictWith))

	actionIsDefault := !actionOK || actionOrigin.Source == strata.SourceDefault
	otherFromLayer := otherOK && otherOrigin.Source != strata.SourceDefault

	if actionIsDefault && otherFromLayer {
		return e.FlippedConflict()
	}

	return e
}

func strataKey(tokens ...string) string {
	escaped := make([]string, len(tokens))
	for i, token := range tokens {
		token = strings.ReplaceAll(token, `\`, `\\`)
		escaped[i] = strings.ReplaceAll(token, `.`, `\.`)
	}

	return strings.Join(escaped, ".")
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

func applyEnvListOverrides(cfg *Config, rec *strata.Recorder) error {
	meta := rec.Metadata()
	if meta == nil {
		return nil
	}

	origin, ok := meta.Where("actions.opener")
	if !ok || origin.Source != strata.SourceEnv {
		return nil
	}

	items, err := parseEnvList(origin.RawValue)
	if err != nil {
		return wrapMetaError(meta, "actions.opener", err)
	}

	cfg.Actions.Opener = items

	return nil
}

func parseEnvList(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return []string{}, nil
	}

	var items []string

	rest := raw
	for {
		item, next, hasMore, err := nextEnvListItem(rest)
		if err != nil {
			return nil, err
		}

		items = append(items, item)
		if !hasMore {
			return items, nil
		}

		rest = next
	}
}

func nextEnvListItem(raw string) (string, string, bool, error) {
	var state envListParser

	for i, ch := range raw {
		if done := state.step(ch); done {
			return finishEnvListItem(state.buf.String(), state.quoted), raw[i+1:], true, nil
		}
	}

	if state.inQuote {
		return "", "", false, errUnterminatedQuote
	}

	if state.escaped {
		state.buf.WriteByte('\\')
	}

	return finishEnvListItem(state.buf.String(), state.quoted), "", false, nil
}

func (p *envListParser) step(ch rune) bool {
	if p.escaped {
		if ch != ',' && ch != '"' && ch != '\\' {
			p.buf.WriteByte('\\')
		}

		p.buf.WriteRune(ch)
		p.escaped = false

		return false
	}

	if ch == '\\' {
		p.escaped = true

		return false
	}

	if p.inQuote {
		if ch == '"' {
			p.inQuote = false
		} else {
			p.buf.WriteRune(ch)
		}

		return false
	}

	if ch == '"' {
		if strings.TrimSpace(p.buf.String()) == "" {
			p.buf.Reset()
		}

		p.inQuote = true
		p.quoted = true

		return false
	}

	if ch == ',' {
		return true
	}

	p.buf.WriteRune(ch)

	return false
}

func finishEnvListItem(item string, quoted bool) string {
	if quoted {
		return item
	}

	return strings.TrimSpace(item)
}

func strataOptions(opts Options) []strata.Option {
	strataOpts := []strata.Option{
		strata.WithAppName(AppName),
		strata.WithFormats("toml"),
		strata.WithEnvPrefix(EnvPrefix),
		strata.WithStrict(),
		strata.WithContribution[Config](applyEnvListOverrides),
	}

	if opts.NoConfig {
		strataOpts = append(strataOpts, strata.WithoutFileDiscovery())
	}

	if opts.Path != "" {
		strataOpts = append(strataOpts, strata.WithPath(opts.Path))
	}

	return strataOpts
}
