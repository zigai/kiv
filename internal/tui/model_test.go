package tui_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/color/palette"
	"image/gif"
	"image/png"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/zigai/kiv/internal/config"
	"github.com/zigai/kiv/internal/kitty"
	"github.com/zigai/kiv/internal/media"
	"github.com/zigai/kiv/internal/sys"
	"github.com/zigai/kiv/internal/tui"
)

const (
	paintWait   = 25 * time.Millisecond
	loadingWait = 80 * time.Millisecond
	gifDelay    = 2 * time.Second
	statusWait  = 3 * time.Second
)

var (
	errLoad = errors.New("broken file")

	ansiSequence  = regexp.MustCompile(`\x1b\[[0-9;:?]*[a-zA-Z]`)
	uploadPayload = regexp.MustCompile(`a=t,f=100,i=\d+,q=2,m=0;([^\x1b]*)`)
	uploadID      = regexp.MustCompile(`a=t,f=100,i=(\d+),`)
	placementID   = regexp.MustCompile(`a=p,i=(\d+),`)
	fileUpload    = regexp.MustCompile(`a=t,f=100,t=f,i=\d+,q=2;([^\x1b]*)`)
	sharedUpload  = regexp.MustCompile(`a=t,f=32,s=(\d+),v=(\d+),t=s,i=\d+,q=2;([^\x1b]*)`)

	galleryPosition = regexp.MustCompile(`\d+/\d+`)
)

// session drives a model the way Bubble Tea does, running commands in
// goroutines on the synthetic clock of a synctest bubble. Like kiv's runner, it
// reports each frame as flushed once the model waits for that.
type session struct {
	model tea.Model
	inbox chan tea.Msg
	raw   strings.Builder
	quit  bool
}

func newSession(t *testing.T, opts tui.Options) *session {
	t.Helper()

	if opts.CellW == 0 {
		opts.CellW, opts.CellH = 10, 20
	}

	return &session{model: tui.NewModel(t.Context(), opts), inbox: make(chan tea.Msg, 4096)}
}

func newBubbleSession(t *testing.T, opts tui.Options) *session {
	t.Helper()

	// A bubble may not end while timers started by the model are pending.
	t.Cleanup(func() { time.Sleep(time.Minute) })

	return newSession(t, opts)
}

func (s *session) start(cmd tea.Cmd) {
	if cmd != nil {
		go func() { s.inbox <- cmd() }()
	}
}

func (s *session) handle(msg tea.Msg) {
	switch msg := msg.(type) {
	case nil:
	case tea.QuitMsg:
		s.quit = true
	case tea.RawMsg:
		fmt.Fprint(&s.raw, msg.Msg)
	case tea.BatchMsg:
		for _, cmd := range msg {
			s.start(cmd)
		}
	default:
		// tea.Sequence produces an unexported slice of commands.
		if seq := reflect.ValueOf(msg); seq.Kind() == reflect.Slice {
			for i := range seq.Len() {
				cmd, ok := reflect.TypeAssert[tea.Cmd](seq.Index(i))
				if !ok {
					panic(fmt.Sprintf("sequence item %d has type %T", i, seq.Index(i).Interface()))
				}

				s.handle(cmd())
			}

			return
		}

		var cmd tea.Cmd

		s.model, cmd = s.model.Update(msg)
		s.start(cmd)

		if model, ok := s.model.(tui.Model); ok && model.NeedsPaint() {
			s.handle(tui.FrameFlushedMsg{})
		}
	}
}

func (s *session) settle() {
	for {
		synctest.Wait()

		select {
		case msg := <-s.inbox:
			s.handle(msg)
		default:
			return
		}
	}
}

// step delivers msg, lets every resulting load and placement finish, and
// returns the raw terminal sequences that were emitted.
func (s *session) step(msg tea.Msg) string {
	s.raw.Reset()
	s.handle(msg)
	s.settle()

	return s.raw.String() + s.advance(paintWait)
}

func (s *session) advance(d time.Duration) string {
	s.raw.Reset()

	for deadline := time.After(d); ; {
		select {
		case msg := <-s.inbox:
			s.handle(msg)
		case <-deadline:
			s.settle()

			return s.raw.String()
		}
	}
}

func (s *session) resize(width int, height int) string {
	return s.step(tea.WindowSizeMsg{Width: width, Height: height})
}

func (s *session) press(keys ...string) string {
	var raw strings.Builder

	for _, key := range keys {
		raw.WriteString(s.step(keyPress(key)))
	}

	return raw.String()
}

func (s *session) screen() string {
	return ansiSequence.ReplaceAllString(s.model.View().Content, "")
}

func (s *session) footer() string {
	lines := strings.Split(s.screen(), "\n")

	return lines[len(lines)-2]
}

func (s *session) marked() []string {
	model, ok := s.model.(tui.Model)
	if !ok {
		panic(fmt.Sprintf("session model has type %T", s.model))
	}

	return model.MarkedPaths()
}

func (s *session) close() {
	model, ok := s.model.(tui.Model)
	if !ok {
		panic(fmt.Sprintf("unexpected model %T", s.model))
	}

	model.Close()
}

func keyPress(key string) tea.KeyPressMsg {
	special := map[string]tea.Key{
		"space":     {Code: tea.KeySpace, Text: " "},
		"esc":       {Code: tea.KeyEscape},
		"enter":     {Code: tea.KeyEnter},
		"tab":       {Code: tea.KeyTab},
		"up":        {Code: tea.KeyUp},
		"down":      {Code: tea.KeyDown},
		"right":     {Code: tea.KeyRight},
		"home":      {Code: tea.KeyHome},
		"end":       {Code: tea.KeyEnd},
		"delete":    {Code: tea.KeyDelete},
		"backspace": {Code: tea.KeyBackspace},
		"ctrl+d":    {Code: 'd', Mod: tea.ModCtrl},
		"ctrl+c":    {Code: 'c', Mod: tea.ModCtrl},
		"ctrl+n":    {Code: 'n', Mod: tea.ModCtrl},
		"ctrl+p":    {Code: 'p', Mod: tea.ModCtrl},
		"left":      {Code: tea.KeyLeft},
		"pgup":      {Code: tea.KeyPgUp},
		"pgdown":    {Code: tea.KeyPgDown},
		"f1":        {Code: tea.KeyF1},
		"ctrl+r":    {Code: 'r', Mod: tea.ModCtrl},
		"ctrl+u":    {Code: 'u', Mod: tea.ModCtrl},
		"ctrl+w":    {Code: 'w', Mod: tea.ModCtrl},
	}
	if k, ok := special[key]; ok {
		return tea.KeyPressMsg(k)
	}

	return tea.KeyPressMsg{Code: []rune(key)[0], Text: key}
}

func stubLoader(
	dims map[string][2]int,
) func(context.Context, string) (*media.Image, error) {
	return func(_ context.Context, path string) (*media.Image, error) {
		d := dims[path]

		return &media.Image{
			Path:     path,
			Width:    d[0],
			Height:   d[1],
			Format:   "PNG",
			PNGBytes: []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a},
		}, nil
	}
}

func galleryOptions(count int) tui.Options {
	opts := tui.Options{}
	dims := make(map[string][2]int, count)

	for i := range count {
		path := fmt.Sprintf("/photos/img%02d.png", i+1)
		opts.Paths = append(opts.Paths, path)
		dims[path] = [2]int{200, 200}
	}

	opts.Loader = stubLoader(dims)

	return opts
}

func pngData(t *testing.T, width int, height int, fill color.Color) []byte {
	t.Helper()

	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			img.Set(x, y, fill)
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}

	return buf.Bytes()
}

func gifData(t *testing.T, frames int) []byte {
	t.Helper()

	anim := &gif.GIF{}

	for i := range frames {
		frame := image.NewPaletted(image.Rect(0, 0, 40, 20), palette.Plan9)
		for p := range frame.Pix {
			frame.Pix[p] = uint8(i + 1)
		}

		anim.Image = append(anim.Image, frame)
		anim.Delay = append(anim.Delay, int(gifDelay/(10*time.Millisecond)))
	}

	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, anim); err != nil {
		t.Fatalf("encode gif: %v", err)
	}

	return buf.Bytes()
}

func bytesOptions(files map[string][]byte, paths ...string) tui.Options {
	return tui.Options{
		Paths: paths,
		Loader: func(ctx context.Context, path string) (*media.Image, error) {
			return media.LoadBytes(ctx, path, files[path])
		},
	}
}

func uploadedImage(t *testing.T, raw string) image.Image {
	t.Helper()

	match := uploadPayload.FindStringSubmatch(raw)
	if match == nil {
		t.Fatalf("no single-chunk upload in %q", raw)
	}

	data, err := base64.StdEncoding.DecodeString(match[1])
	if err != nil {
		t.Fatalf("decode upload: %v", err)
	}

	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("decode uploaded png: %v", err)
	}

	return img
}

func requireContains(t *testing.T, text string, wants ...string) {
	t.Helper()

	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in:\n%s", want, text)
		}
	}
}

func requireMissing(t *testing.T, text string, unwanted ...string) {
	t.Helper()

	for _, s := range unwanted {
		if strings.Contains(text, s) {
			t.Fatalf("unexpected %q in:\n%s", s, text)
		}
	}
}

// slowPixels calls wait when a render starts reading its pixels.
type slowPixels struct {
	image.Image

	wait func()
}

func (p slowPixels) At(x int, y int) color.Color {
	if x == 0 && y == 0 {
		p.wait()
	}

	return p.Image.At(x, y)
}

func (p slowPixels) Opaque() bool { return false }

func slowOptions(t *testing.T, wait func()) tui.Options {
	t.Helper()

	img, err := media.LoadBytes(t.Context(), "wide.png", pngData(t, 60, 30, color.Transparent))
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	slow := &media.Image{
		Path: img.Path, Width: img.Width, Height: img.Height, Format: img.Format,
		HasAlpha: true, PNGBytes: img.PNGBytes,
		SourceImage: slowPixels{Image: img.FrameImage(0), wait: wait},
	}

	return tui.Options{
		Paths:  []string{"wide.png"},
		Loader: func(context.Context, string) (*media.Image, error) { return slow, nil },
	}
}

func sharedFiles(t *testing.T) []string {
	t.Helper()

	files, err := filepath.Glob(fmt.Sprintf("/dev/shm/kiv-%d-*", os.Getpid()))
	if err != nil {
		t.Fatal(err)
	}

	return files
}

func requireSharedMemory(t *testing.T) {
	t.Helper()

	if runtime.GOOS != "linux" {
		t.Skip("shared memory uploads need Linux")
	}
}

func TestRotateRendersOffUIThreadAndDropsStaleViews(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gate := make(chan struct{})
		s := newBubbleSession(t, slowOptions(t, func() { <-gate }))
		requireContains(t, s.resize(80, 30), "a=p,i=1")

		// A render inside Update would block on the gate and deadlock the bubble.
		requireMissing(t, s.press("r", "r"), "a=t", "a=p", "a=d")

		// The viewport already describes a rotation that is not on screen yet.
		requireMissing(t, s.press("+"), "a=p")

		close(gate)

		raw := s.advance(paintWait)
		if got := uploadedImage(t, raw).Bounds().Size(); got != image.Pt(60, 30) {
			t.Fatalf("displayed a %v upload, want the half turn at 60x30", got)
		}

		if strings.Count(raw, "a=t,") != 1 || strings.Count(raw, "a=p,") != 1 {
			t.Fatalf("expected only the final rotation, got %q", raw)
		}

		requireContains(t, raw, "a=d,d=i,i=1,p=1")
	})
}

func TestHeldTransformKeyEndsOnFinalView(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gate := make(chan struct{})
		s := newBubbleSession(t, slowOptions(t, func() { <-gate }))
		s.resize(80, 30)

		// More distinct views than may render at the same time.
		s.press("r", "r", "r", "x")
		requireContains(t, s.footer(), "270° H", "30×60")
		close(gate)

		if got := uploadedImage(t, s.advance(paintWait)).Bounds().Size(); got != image.Pt(30, 60) {
			t.Fatalf("displayed a %v upload, want the final view at 30x60", got)
		}
	})
}

func TestBackgroundChangeKeepsImageOnScreenWhileRendering(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gate := make(chan struct{})
		s := newBubbleSession(t, slowOptions(t, func() { <-gate }))
		s.resize(80, 30)

		raw := s.press("t")
		requireContains(t, raw, "a=p,i=1")
		requireMissing(t, raw, "a=t", "a=d")
		requireContains(t, s.press("+"), "a=p,i=1")

		close(gate)
		requireContains(t, s.advance(paintWait), "a=t,f=100,i=2", "a=p,i=2", "a=d,d=i,i=1,p=1")
	})
}

func TestFrameRenderedBeforeRepaintIsPlacedByIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newBubbleSession(t, slowOptions(t, func() {}))
		s.resize(80, 30)

		s.raw.Reset()
		s.handle(keyPress("t"))
		s.settle()
		requireMissing(t, s.raw.String(), "a=p", "a=d")
		requireContains(t, s.advance(paintWait), "a=t,f=100,i=2", "a=p,i=2", "a=d,d=i,i=1,p=1")
	})
}

func TestReloadDropsRenderOfOldImage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gate := make(chan struct{})
		opts := slowOptions(t, func() { <-gate })
		slow := opts.Loader
		reloaded := false
		opts.Loader = func(ctx context.Context, path string) (*media.Image, error) {
			if reloaded {
				return media.LoadBytes(ctx, path, pngData(t, 60, 30, color.White))
			}

			return slow(ctx, path)
		}
		s := newBubbleSession(t, opts)
		s.resize(80, 30)
		s.press("r")

		reloaded = true

		uploaded := uploadedImage(t, s.press("ctrl+r"))
		if got := color.GrayModel.Convert(uploaded.At(0, 0)); got != (color.Gray{Y: 255}) {
			t.Fatalf("reload uploaded stale pixels: %v", got)
		}

		close(gate)
		requireMissing(t, s.advance(paintWait), "a=t", "a=p", "a=d")
	})
}

func TestAnimationSlowerThanItsDelayStillAdvances(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		img, err := media.LoadBytes(t.Context(), "anim.gif", gifData(t, 4))
		if err != nil {
			t.Fatalf("load: %v", err)
		}

		for i, frame := range img.Frames {
			img.Frames[i].Image = slowPixels{
				Image: frame.Image,
				wait:  func() { time.Sleep(gifDelay + time.Second) },
			}
		}

		s := newBubbleSession(t, tui.Options{
			Paths:  []string{"anim.gif"},
			Loader: func(context.Context, string) (*media.Image, error) { return img, nil },
		})
		s.resize(80, 30)

		placed := placementID.FindAllStringSubmatch(s.advance(13*time.Second), -1)
		shown := make([]string, 0, len(placed))

		for _, match := range placed {
			shown = append(shown, match[1])
		}

		if want := []string{"1", "2", "3", "4"}; !slices.Equal(shown, want) {
			t.Fatalf("placed uploads %v, want %v", shown, want)
		}
	})
}

func TestAnimationLookaheadIsDroppedOnNavigation(t *testing.T) {
	requireSharedMemory(t)

	synctest.Test(t, func(t *testing.T) {
		gate := make(chan struct{})

		img, err := media.LoadBytes(t.Context(), "anim.gif", gifData(t, 3))
		if err != nil {
			t.Fatalf("load: %v", err)
		}

		img.Frames[1].Image = slowPixels{Image: img.Frames[1].Image, wait: func() { <-gate }}
		files := map[string][]byte{"next.png": pngData(t, 10, 10, color.White)}
		opts := bytesOptions(files, "anim.gif", "next.png")
		opts.Preloaded = map[string]*media.Image{"anim.gif": img}
		opts.LocalTransport = true
		s := newBubbleSession(t, opts)

		defer s.close()

		s.resize(80, 30)
		s.press("]")

		before := sharedFiles(t)

		close(gate)
		requireMissing(t, s.advance(paintWait), "a=t", "a=p", "a=d")

		if after := sharedFiles(t); !slices.Equal(before, after) {
			t.Fatalf("shared memory went from %v to %v", before, after)
		}
	})
}

func TestLocalTransportReadsUntouchedPNGFromDisk(t *testing.T) {
	requireSharedMemory(t)

	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	shot, replaced := filepath.Join(dir, "a.png"), filepath.Join(dir, "b.png")
	for _, path := range []string{shot, replaced} {
		if err := os.WriteFile(path, pngData(t, 60, 30, color.White), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	synctest.Test(t, func(t *testing.T) {
		s := newBubbleSession(t, tui.Options{Paths: []string{shot, replaced}, LocalTransport: true})

		defer s.close()

		raw := s.resize(80, 30)

		match := fileUpload.FindStringSubmatch(raw)
		if match == nil {
			t.Fatalf("no file upload in %q", raw)
		}

		if path, _ := base64.StdEncoding.DecodeString(match[1]); string(path) != shot {
			t.Fatalf("uploaded file %q, want %q", path, shot)
		}

		requireContains(t, raw, "a=p,i=1")

		rotated := sharedUpload.FindStringSubmatch(s.press("r"))
		if len(rotated) == 0 || rotated[1] != "30" || rotated[2] != "60" {
			t.Fatalf("rotated upload = %q, want 30x60 shared pixels", rotated)
		}

		name, err := base64.StdEncoding.DecodeString(rotated[3])
		if err != nil {
			t.Fatal(err)
		}

		pixels, err := os.ReadFile("/dev/shm" + string(name))
		if err != nil || !bytes.Equal(pixels, bytes.Repeat([]byte{0xff}, 60*30*4)) {
			t.Fatalf("shared %d bytes (err %v), want white RGBA pixels", len(pixels), err)
		}

		// The terminal must not read a file that changed after it was decoded.
		if err := os.WriteFile(replaced, pngData(t, 90, 90, color.Black), 0o600); err != nil {
			t.Fatal(err)
		}

		swapped := sharedUpload.FindStringSubmatch(s.press("]"))
		if len(swapped) == 0 || swapped[1] != "60" || swapped[2] != "30" {
			t.Fatalf("replaced file upload = %q, want the loaded 60x30 pixels", swapped)
		}

		s.close()

		if files := sharedFiles(t); len(files) != 0 {
			t.Fatalf("closing left shared memory behind: %v", files)
		}
	})
}

func TestDroppedSharedMemoryUploadsAreRemoved(t *testing.T) {
	requireSharedMemory(t)

	t.Run("stale rotation", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			gate := make(chan struct{})
			opts := slowOptions(t, func() { <-gate })
			opts.LocalTransport = true
			s := newBubbleSession(t, opts)

			defer s.close()

			s.resize(80, 30)

			before := len(sharedFiles(t))

			s.press("r", "r")
			close(gate)

			raw := s.advance(paintWait)
			if strings.Count(raw, "t=s") != 1 {
				t.Fatalf("expected one shared memory upload, got %q", raw)
			}

			if files := sharedFiles(t); len(files) != before+1 {
				t.Fatalf("shared memory = %v, want only the displayed frame", files)
			}
		})
	})

	t.Run("closed while rendering", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			gate := make(chan struct{})
			opts := slowOptions(t, func() { <-gate })
			opts.LocalTransport = true
			s := newBubbleSession(t, opts)
			s.resize(80, 30)
			s.press("r", "q")
			s.close()
			close(gate)
			s.settle()

			if files := sharedFiles(t); len(files) != 0 {
				t.Fatalf("shared memory left behind: %v", files)
			}
		})
	})

	t.Run("closed while converting", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			gate := make(chan struct{})
			opts := slowOptions(t, func() { <-gate })
			opts.LocalTransport = true

			// Opaque pixels go to shared memory without being composited first.
			img, err := opts.Loader(t.Context(), "wide.png")
			if err != nil {
				t.Fatal(err)
			}

			img.HasAlpha = false

			s := newBubbleSession(t, opts)
			s.resize(80, 30)
			s.close()
			close(gate)
			s.settle()

			if files := sharedFiles(t); len(files) != 0 {
				t.Fatalf("shared memory left behind: %v", files)
			}
		})
	})
}

func TestHalfblockDecodesPixelsWhileLoading(t *testing.T) {
	const side = 512

	data := pngData(t, side, side, color.White)

	for _, preload := range []bool{false, true} {
		t.Run(fmt.Sprintf("preloaded=%t", preload), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				img, err := media.LoadBytes(t.Context(), "a.png", data)
				if err != nil {
					t.Fatalf("load: %v", err)
				}

				opts := tui.Options{
					Paths:    []string{"a.png"},
					Protocol: kitty.ProtocolHalfblock,
					Loader:   func(context.Context, string) (*media.Image, error) { return img, nil },
				}
				if preload {
					opts.Preloaded = map[string]*media.Image{"a.png": img}
				}

				s := newBubbleSession(t, opts)
				s.resize(80, 30)

				// No view has been drawn, so only the load can have decoded the pixels.
				var before, after runtime.MemStats

				runtime.ReadMemStats(&before)
				img.FrameImage(0)
				runtime.ReadMemStats(&after)

				if allocated := after.TotalAlloc - before.TotalAlloc; allocated >= side*side {
					t.Fatalf("first view would decode: allocated %d bytes", allocated)
				}
			})
		})
	}
}

func TestSingleUploadCachedAcrossZoomPanAndCompare(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		paths := []string{"/tmp/before.png", "/tmp/after.png"}
		s := newBubbleSession(t, tui.Options{
			Paths: paths,
			Loader: stubLoader(map[string][2]int{
				paths[0]: {1600, 900},
				paths[1]: {1600, 900},
			}),
		})

		// Uploads sent before the alternate screen is up would go to the main screen.
		s.handle(tea.WindowSizeMsg{Width: 100, Height: 40})
		s.settle()
		requireMissing(t, s.raw.String(), "a=t")

		// The first paint tick uploads image 1 once and places it.
		raw := s.advance(paintWait)
		if strings.Count(raw, "a=t,f=100,i=1") != 1 || strings.Count(raw, "a=p,i=1,p=1") != 1 {
			t.Fatalf("expected 1 upload + 1 placement on init, got %q", raw)
		}

		// Zooming with the mouse wheel emits only a=p (zero re-upload).
		raw = s.step(tea.MouseWheelMsg{Button: tea.MouseWheelUp, X: 60, Y: 15})
		requireContains(t, raw, "a=p,i=1,p=1")
		requireMissing(t, raw, "a=t")

		// Dragging pans without re-uploading.
		s.step(tea.MouseClickMsg{Button: tea.MouseLeft, X: 50, Y: 20})
		raw = s.step(tea.MouseMotionMsg{Button: tea.MouseLeft, X: 40, Y: 15})
		requireContains(t, raw, "a=p,i=1,p=1")
		requireMissing(t, raw, "a=t")
		s.step(tea.MouseReleaseMsg{Button: tea.MouseLeft, X: 40, Y: 15})

		zoomed := regexp.MustCompile(`x=\d+,y=\d+,w=\d+,h=\d+`).FindString(raw)

		// Space toggles to after.png (uploads image 2 once) and preserves the zoomed region.
		raw = s.press("space")
		requireContains(t, raw, "a=t,f=100,i=2", "a=p,i=2,p=1,"+zoomed, "a=d,d=i,i=1,p=1")

		// Toggling back to before.png reuses cached image 1 with ZERO re-upload.
		raw = s.press("space")
		requireContains(t, raw, "a=p,i=1,p=1,"+zoomed)
		requireMissing(t, raw, "a=t")

		requireContains(t, s.footer(), "CMP")
	})
}

func TestHelpOverlayHidesAndRestoresPlacement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newBubbleSession(t, galleryOptions(1))
		s.resize(80, 24)

		requireContains(t, s.press("?"), "a=d,d=i,i=1,p=1")

		requireContains(t, s.screen(), "unbound (off)", "Viewer", "Zoom & Fit", "Zoom in")

		for line := range strings.SplitSeq(s.screen(), "\n") {
			if width := len([]rune(line)); width != 80 {
				t.Fatalf("line is %d columns wide, want 80: %q", width, line)
			}
		}

		requireContains(t, s.press("esc"), "a=p,i=1,p=1")

		if s.quit {
			t.Fatal("esc quit the viewer instead of closing help")
		}
	})
}

func TestGalleryLRUEvictsOldestGPUImage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newBubbleSession(t, galleryOptions(8))
		s.resize(80, 30)

		for i := range 5 {
			requireMissing(t, s.press("]"), "a=d,d=I")

			if want := fmt.Sprintf("%d/8", i+2); !strings.Contains(s.footer(), want) {
				t.Fatalf("footer = %q, want %q", s.footer(), want)
			}
		}

		requireContains(t, s.press("]"), "a=d,d=I,i=1,")
	})
}

func TestCompareAnchorUploadIsNeverEvicted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newBubbleSession(t, galleryOptions(12))
		s.resize(80, 30)
		s.press("m")

		for range 10 {
			requireMissing(t, s.press("]"), "a=d,d=I,i=1,")
		}

		raw := s.press("space")
		requireContains(t, raw, "a=p,i=1,")
		requireMissing(t, raw, "a=t")
	})
}

func TestLoadingIsAsyncAndPrefetchesNeighbors(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		opts := galleryOptions(5)
		load := opts.Loader
		loads := make(chan string, 64)
		opts.Loader = func(ctx context.Context, path string) (*media.Image, error) {
			loads <- filepath.Base(path)

			time.Sleep(time.Second)

			return load(ctx, path)
		}
		s := newBubbleSession(t, opts)

		drain := func() []string {
			var got []string
			for len(loads) > 0 {
				got = append(got, <-loads)
			}

			slices.Sort(got)

			return got
		}

		requireMissing(t, s.resize(80, 30), "a=t", "a=p")
		requireMissing(t, s.screen(), "loading…")
		s.advance(loadingWait)
		requireContains(t, s.screen(), "loading…")

		if got := drain(); !slices.Equal(got, []string{"img01.png"}) {
			t.Fatalf("initial loads = %v", got)
		}

		requireContains(t, s.advance(time.Second+paintWait), "a=t,f=100,i=1", "a=p,i=1")
		requireMissing(t, s.screen(), "loading…")

		if got := drain(); !slices.Equal(got, []string{"img02.png", "img05.png"}) {
			t.Fatalf("prefetched = %v, want both neighbors", got)
		}

		// Navigating to an image that is being prefetched waits for that load
		// and takes the previous image off the canvas.
		requireContains(t, s.press("]"), "a=d,d=i,i=1,p=1")

		if got := drain(); len(got) != 0 {
			t.Fatalf("started duplicate loads %v", got)
		}

		requireContains(t, s.advance(time.Second+paintWait), "a=p,i=2")
	})
}

func TestHeldNavigationKeyBoundsConcurrentLoads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		opts := galleryOptions(40)
		load := opts.Loader
		slots := make(chan struct{}, 4)
		opts.Loader = func(ctx context.Context, path string) (*media.Image, error) {
			select {
			case slots <- struct{}{}:
			default:
				t.Errorf("more than %d concurrent loads", cap(slots))
			}

			time.Sleep(time.Second)
			<-slots

			return load(ctx, path)
		}
		s := newBubbleSession(t, opts)
		s.resize(80, 30)

		for range 30 {
			s.press("]")
		}

		raw := s.advance(3 * time.Second)
		if uploads := strings.Count(raw, "a=t,"); uploads != 1 {
			t.Fatalf("displayed %d images, want only the final one", uploads)
		}

		requireContains(t, s.footer(), "img31.png", "31/40", "200×200")
	})
}

func TestLoadErrorIsShownAndRecoverable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		opts := galleryOptions(2)
		load, broken := opts.Loader, true
		opts.Loader = func(ctx context.Context, path string) (*media.Image, error) {
			if broken && path == opts.Paths[1] {
				return nil, errLoad
			}

			return load(ctx, path)
		}
		s := newBubbleSession(t, opts)
		s.resize(80, 30)
		requireMissing(t, s.screen(), "broken file")

		requireContains(t, s.press("]"), "a=d,d=i,i=1")
		requireContains(t, s.screen(), "load failed: broken file")

		broken = false

		requireContains(t, s.press("ctrl+r"), "a=p,i=2")
		requireMissing(t, s.screen(), "load failed")
	})
}

func TestFitWidthAndHeight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newBubbleSession(t, tui.Options{
			Paths:  []string{"tall.png"},
			Loader: stubLoader(map[string][2]int{"tall.png": {1000, 4000}}),
		})
		s.resize(102, 43) // 100x40 cells, 1000x800 pixels

		requireContains(t, s.press("w"), "x=0,y=0,w=1000,h=800,c=100,r=40")
		requireContains(t, s.footer(), "fit-w", "100%")
		requireContains(t, s.press("j"), "x=0,y=120,w=1000,h=800")

		requireContains(t, s.press("e"), "w=1000,h=4000,c=20,r=40")
		requireContains(t, s.footer(), "fit-h", "20%")

		s.press("0")
		requireMissing(t, s.footer(), "fit-")
	})
}

func TestBackgroundCycleCompositesAndReuploads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		files := map[string][]byte{"clear.png": pngData(t, 32, 32, color.Transparent)}
		s := newBubbleSession(t, bytesOptions(files, "clear.png"))
		s.resize(80, 30)

		const lightCanvas = "48;2;242;242;242m"

		requireMissing(t, s.model.View().Content, lightCanvas)

		light := uploadedImage(t, s.press("t"))
		if got := color.NRGBAModel.Convert(
			light.At(0, 0),
		); got != (color.NRGBA{242, 242, 242, 255}) {
			t.Fatalf("light background pixel = %v", got)
		}

		requireContains(t, s.footer(), "bg: light")
		requireContains(t, s.model.View().Content, lightCanvas)

		checker := uploadedImage(t, s.press("t"))
		if checker.At(0, 0) == checker.At(8, 0) || checker.At(0, 0) != checker.At(8, 8) {
			t.Fatal("expected an 8x8 checkerboard behind transparent pixels")
		}

		requireContains(t, s.footer(), "bg: checker")
		requireMissing(t, s.model.View().Content, lightCanvas)

		raw := s.press("t")
		requireContains(t, s.footer(), "bg: dark")
		requireContains(t, raw, "a=p,i=1,")
		requireMissing(t, raw, "a=t")
	})
}

func TestRotateAndFlip(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		files := map[string][]byte{
			"wide.png":  pngData(t, 60, 30, color.White),
			"other.png": pngData(t, 60, 30, color.White),
		}
		s := newBubbleSession(t, bytesOptions(files, "wide.png", "other.png"))
		s.resize(80, 30)
		s.press("w")

		rotated := uploadedImage(t, s.press("r"))
		if size := rotated.Bounds().Size(); size != image.Pt(30, 60) {
			t.Fatalf("rotated upload is %v, want 30x60", size)
		}

		requireContains(t, s.footer(), "90°", "30×60", "fit-w")

		s.press("x")
		requireContains(t, s.footer(), "90° H")

		// Transforms belong to the image and survive navigation.
		s.press("]")
		requireMissing(t, s.footer(), "90°")
		s.press("[")
		requireContains(t, s.footer(), "90° H", "30×60")

		s.press("x", "R")
		requireMissing(t, s.footer(), "90°")
		requireContains(t, s.footer(), "60×30")

		s.press("X")
		requireContains(t, s.footer(), " V ")
	})
}

func TestAnimationPlaybackControls(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		files := map[string][]byte{"anim.gif": gifData(t, 3)}
		s := newBubbleSession(t, bytesOptions(files, "anim.gif"))
		ahead := s.resize(80, 30)
		requireContains(t, s.footer(), "▶ 1/3")

		// The next frame reaches the terminal while the first one is on screen.
		requireContains(t, ahead, "a=t,f=100,i=1", "a=p,i=1", "a=t,f=100,i=2")
		requireMissing(t, ahead, "a=p,i=2")

		raw := s.advance(gifDelay)
		requireContains(t, raw, "a=p,i=2", "a=d,d=i,i=1,p=1", "a=t,f=100,i=3")
		requireMissing(t, raw, "a=t,f=100,i=2", "a=p,i=3")
		requireContains(t, s.footer(), "▶ 2/3")

		s.advance(2 * gifDelay)
		requireContains(t, s.footer(), "▶ 1/3")

		s.press("a")
		requireContains(t, s.footer(), "⏸ 1/3", "paused")
		s.advance(5 * gifDelay)
		requireContains(t, s.footer(), "⏸ 1/3")

		s.press(",")
		requireContains(t, s.footer(), "⏸ 3/3")
		s.press(".", ".")
		requireContains(t, s.footer(), "⏸ 2/3")

		s.press("a")
		requireContains(t, s.footer(), "playing")

		// Overlays hold the current frame and playback resumes afterwards.
		s.press("?")
		requireMissing(t, s.advance(5*gifDelay), "a=p")
		s.press("esc")
		requireContains(t, s.footer(), "▶ 2/3")
		s.advance(gifDelay)
		requireContains(t, s.footer(), "▶ 3/3")
	})
}

func TestAnimationStopsAfterLoopLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		files := map[string][]byte{"anim.gif": gifData(t, 2)}
		opts := bytesOptions(files, "anim.gif")
		load := opts.Loader
		opts.Loader = func(ctx context.Context, path string) (*media.Image, error) {
			img, err := load(ctx, path)
			img.LoopCount = 2

			return img, err
		}
		s := newBubbleSession(t, opts)
		s.resize(80, 30)

		s.advance(2 * gifDelay)
		requireContains(t, s.footer(), "▶ 1/2")
		s.advance(10 * gifDelay)
		requireContains(t, s.footer(), "⏸ 2/2")

		s.press("a")
		requireContains(t, s.footer(), "▶ 1/2")
	})
}

func TestAnimationUploadsAreBoundedAndReleased(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		files := map[string][]byte{
			"anim.gif": gifData(t, 40),
			"next.png": pngData(t, 10, 10, color.White),
		}
		s := newBubbleSession(t, bytesOptions(files, "anim.gif", "next.png"))

		live := map[string]bool{}
		track := func(raw string) {
			for _, match := range uploadID.FindAllStringSubmatch(raw, -1) {
				live[match[1]] = true
			}

			for id := range live {
				if strings.Contains(raw, "a=d,d=I,i="+id+",") {
					delete(live, id)
				}
			}
		}

		track(s.resize(80, 30))

		for range 39 {
			track(s.press("."))
		}

		if len(live) != 24 {
			t.Fatalf("%d animation frames held by the terminal, want 24", len(live))
		}

		track(s.press("]"))

		if len(live) != 1 {
			t.Fatalf("%d uploads left after leaving the animation, want 1", len(live))
		}
	})
}

func TestReloadPreservesViewport(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		files := map[string][]byte{"shot.png": pngData(t, 400, 400, color.White)}
		s := newBubbleSession(t, bytesOptions(files, "shot.png"))
		s.resize(80, 30)
		s.press("+", "+", "+")

		crop := regexp.MustCompile(`x=\d+,y=\d+,w=\d+,h=\d+`)
		before := crop.FindString(s.press("l"))

		files["shot.png"] = pngData(t, 400, 400, color.Black)

		raw := s.press("ctrl+r")
		requireContains(t, raw, "a=d,d=I,i=1", "a=t,f=100,i=2", before)
		requireContains(t, s.footer(), "reloaded")

		if got := color.GrayModel.Convert(
			uploadedImage(t, raw).At(0, 0),
		); got != (color.Gray{Y: 0}) {
			t.Fatalf("reload uploaded stale pixels: %v", got)
		}
	})
}

func TestStdinImageCannotBeReloadedOrTrashed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		img, err := media.LoadBytes(t.Context(), tui.StdinPath, pngData(t, 20, 20, color.White))
		if err != nil {
			t.Fatalf("load: %v", err)
		}

		s := newBubbleSession(t, tui.Options{
			Paths:     []string{tui.StdinPath},
			Preloaded: map[string]*media.Image{tui.StdinPath: img},
			Loader: func(ctx context.Context, path string) (*media.Image, error) {
				t.Errorf("loader called for %q", path)

				return nil, errLoad
			},
			Trasher: func(_ context.Context, path string) error {
				t.Errorf("trasher called for %q", path)

				return nil
			},
		})
		requireContains(t, s.resize(80, 30), "a=t,f=100,i=1", "a=p,i=1")

		s.press("ctrl+r")
		requireContains(t, s.footer(), "cannot reload stdin")
		s.press("d")
		requireContains(t, s.footer(), "cannot trash stdin")
		s.press("y")
	})
}

// The watcher blocks in system calls, so this test runs on the real clock.
func TestWatchReloadsChangedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "live.png")
	if err := os.WriteFile(path, pngData(t, 20, 10, color.White), 0o600); err != nil {
		t.Fatalf("write image: %v", err)
	}

	watcher, err := sys.OpenWatcher(10 * time.Millisecond)
	if err != nil {
		t.Fatalf("create watcher: %v", err)
	}

	t.Cleanup(func() { _ = watcher.Close() })

	s := newSession(t, tui.Options{Paths: []string{path}, Watcher: watcher})
	deadline := time.After(10 * time.Second)

	waitFooter := func(wants ...string) {
		t.Helper()

		for {
			footer := s.footer()

			if !slices.ContainsFunc(wants, func(want string) bool {
				return !strings.Contains(footer, want)
			}) {
				return
			}

			select {
			case msg := <-s.inbox:
				s.handle(msg)
			case <-deadline:
				t.Fatalf("footer = %q, want %q", footer, wants)
			}
		}
	}

	s.handle(tea.WindowSizeMsg{Width: 160, Height: 30})
	waitFooter("20×10")
	s.handle(keyPress("W"))
	waitFooter("WATCH")

	if err := os.WriteFile(path, pngData(t, 44, 22, color.White), 0o600); err != nil {
		t.Fatalf("rewrite image: %v", err)
	}

	waitFooter("44×22", "reloaded")

	s.handle(keyPress("W"))
	requireMissing(t, s.footer(), "WATCH")
}

func TestFirstAndLastJumps(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newBubbleSession(t, galleryOptions(9))
		s.resize(80, 30)

		for _, jump := range []struct{ key, want string }{
			{"G", "9/9"}, {"g", "1/9"}, {"end", "9/9"}, {"home", "1/9"},
		} {
			s.press(jump.key)
			requireContains(t, s.footer(), jump.want)
		}
	})
}

func TestPickerJumpsAndFilters(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		opts := tui.Options{
			Paths: []string{
				"/pics/alpha.png", "/pics/beta.png", "/pics/trip/Gamma.png", "/pics/shot2.png",
			},
			Loader: func(ctx context.Context, path string) (*media.Image, error) {
				return stubLoader(map[string][2]int{path: {100, 100}})(ctx, path)
			},
		}
		s := newBubbleSession(t, opts)
		s.resize(80, 24)
		s.press("s")

		requireContains(t, s.press("/"), "a=d,d=i,i=1,p=1")
		requireContains(
			t,
			s.screen(),
			"/ █",
			"type index (1-4)",
			"•★ [1] alpha.png",
			"[3] trip/Gamma.png",
		)

		// A number selects that index ahead of names containing it.
		s.press("2")

		screen := s.screen()
		requireContains(t, screen, "[2] beta.png", "[4] shot2.png")
		requireMissing(t, screen, "[1]")

		if strings.Index(screen, "beta.png") > strings.Index(screen, "shot2.png") {
			t.Fatal("expected the index match first")
		}

		requireContains(t, s.press("enter"), "a=p,i=2")
		requireContains(t, s.footer(), "2/4")

		// Filtering ignores case and treats command keys as text.
		s.press("/", "q", "backspace", "g", "a", "m")
		requireMissing(t, s.screen(), "[2]")
		s.press("enter")
		requireContains(t, s.footer(), "3/4")

		// Cursor keys move the selection, and escape leaves the image alone.
		s.press("/", "up", "esc")
		requireContains(t, s.footer(), "3/4")
		s.press("/", "x", "y", "ctrl+u", "down", "down", "enter")
		requireContains(t, s.footer(), "3/4")
		s.press("/", "down", "enter")
		requireContains(t, s.footer(), "4/4")

		s.press("/", "z", "z")
		requireContains(t, s.screen(), "no matches")
		s.press("enter", "esc")
		requireContains(t, s.footer(), "4/4")
	})
}

func TestPickerErasesPrecedingWord(t *testing.T) {
	for _, test := range []struct{ query, want string }{
		{"one two three", "/ one two █"},
		{"one two  ", "/ one █"},
		{"word", "/ █"},
		{"  ", "/ █"},
		{"été\u00a0nuit", "/ été\u00a0█"},
	} {
		synctest.Test(t, func(t *testing.T) {
			s := newBubbleSession(t, galleryOptions(2))
			s.resize(80, 24)
			s.press("/", test.query, "ctrl+w")
			requireContains(t, s.screen(), test.want)
		})
	}

	synctest.Test(t, func(t *testing.T) {
		s := newBubbleSession(t, galleryOptions(3))
		s.resize(80, 24)

		// With nothing to erase, the selection stays where it is.
		s.press("/", "down", "ctrl+w", "enter")
		requireContains(t, s.footer(), "2/3")
	})
}

func TestPickerClosesOnEndOfInput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newBubbleSession(t, galleryOptions(2))
		s.resize(80, 24)

		s.press("/", "img", "ctrl+d")
		requireContains(t, s.screen(), "/ img█")

		requireContains(t, s.press("ctrl+u", "ctrl+d"), "a=p,i=1")
		requireMissing(t, s.screen(), "█")

		if s.quit {
			t.Fatal("ctrl+d quit the viewer instead of closing the picker")
		}
	})
}

func TestEndingSessionCancelsBackgroundWork(t *testing.T) {
	for _, work := range []struct {
		name  string
		keys  []string
		block func(opts *tui.Options, wait func(context.Context) error)
	}{
		{"load", nil, func(opts *tui.Options, wait func(context.Context) error) {
			opts.Loader = func(ctx context.Context, _ string) (*media.Image, error) {
				return nil, wait(ctx)
			}
		}},
		{"trash", []string{"d", "y"}, func(opts *tui.Options, wait func(context.Context) error) {
			opts.Trasher = func(ctx context.Context, _ string) error { return wait(ctx) }
		}},
		{"copy", []string{"Y"}, func(opts *tui.Options, wait func(context.Context) error) {
			opts.ClipboardCopy = func(ctx context.Context, _ []byte) error { return wait(ctx) }
		}},
		{"open", []string{"o"}, func(opts *tui.Options, wait func(context.Context) error) {
			opts.Opener = func(ctx context.Context, _ string) error { return wait(ctx) }
		}},
	} {
		for name, end := range map[string]func(*session){
			"quit":  func(s *session) { s.press("q") },
			"close": func(s *session) { s.close() },
		} {
			t.Run(work.name+" "+name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					var started, canceled bool

					opts := bytesOptions(
						map[string][]byte{"a.png": pngData(t, 10, 10, color.White)}, "a.png",
					)
					work.block(&opts, func(ctx context.Context) error {
						started = true

						<-ctx.Done()

						canceled = true

						return ctx.Err()
					})

					s := newBubbleSession(t, opts)
					s.resize(80, 24)
					s.press(work.keys...)

					if !started || canceled {
						t.Fatalf("before the end: started=%t canceled=%t", started, canceled)
					}

					end(s)
					s.settle()

					if !canceled {
						t.Fatal("work is still running")
					}

					requireMissing(t, s.screen(), "failed")
				})
			})
		}
	}
}

func TestSelectionMarksKeepGalleryOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		opts := galleryOptions(4)
		s := newBubbleSession(t, opts)
		s.resize(100, 30)

		s.press("G", "s", "g", "*")
		requireContains(t, s.footer(), "SEL", "★2")

		if got, want := s.marked(), []string{
			opts.Paths[0],
			opts.Paths[3],
		}; !slices.Equal(
			got,
			want,
		) {
			t.Fatalf("marked = %v, want %v", got, want)
		}

		s.press("s")
		requireContains(t, s.footer(), "★1")
		requireMissing(t, s.footer(), "SEL")
	})
}

func TestTrashRequiresConfirmation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		opts := galleryOptions(3)

		var trashed []string

		opts.Trasher = func(_ context.Context, path string) error {
			trashed = append(trashed, path)

			return nil
		}
		s := newBubbleSession(t, opts)
		s.resize(100, 30)
		s.press("G", "s")

		s.press("d")
		requireContains(t, s.footer(), "trash img03.png? [y/n]")

		// Keys that confirm does not bind are ignored; unbound q stays a no-op.
		s.press("q", "x", "enter")
		requireContains(t, s.footer(), "[y/n]")

		for _, decline := range []string{"n", "esc"} {
			s.press(decline)
			requireMissing(t, s.footer(), "[y/n]")

			if s.quit || len(trashed) != 0 {
				t.Fatalf(
					"declining with %q had side effects: quit=%v trashed=%v",
					decline,
					s.quit,
					trashed,
				)
			}

			s.press("d")
		}

		s.press("n")

		raw := s.press("delete", "y")
		requireContains(t, raw, "a=d,d=I,i=2,", "a=p,i=3")
		requireContains(t, s.footer(), "trashed img03.png", "2/2")

		if marked := s.marked(); len(marked) != 0 {
			t.Fatalf("trashed image is still marked: %v", marked)
		}

		s.advance(statusWait)
		requireContains(t, s.footer(), "img02.png")

		s.press("d", "Y", "d", "y")

		if !s.quit {
			t.Fatal("expected trashing the last image to quit")
		}

		want := []string{opts.Paths[2], opts.Paths[1], opts.Paths[0]}
		if !slices.Equal(trashed, want) {
			t.Fatalf("trashed = %v, want %v", trashed, want)
		}
	})
}

func TestTrashFollowsTheConfirmedImage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		opts := galleryOptions(4)
		failing := false
		opts.Trasher = func(context.Context, string) error {
			time.Sleep(time.Second)

			if failing {
				return errLoad
			}

			return nil
		}
		s := newBubbleSession(t, opts)
		s.resize(100, 30)
		s.press("m", "]", "d", "y", "]")
		requireContains(t, s.footer(), "3/4")

		// The image on screen stays put when an earlier one disappears.
		requireMissing(t, s.advance(time.Second), "a=p")
		requireContains(t, s.footer(), "trashed img02.png", "2/3", "CMP")

		// Removing the compare anchor disarms compare mode.
		s.press("g", "d", "y")
		s.advance(time.Second)
		requireContains(t, s.footer(), "1/2")
		requireMissing(t, s.footer(), "CMP")

		failing = true

		s.press("d", "y")
		s.advance(time.Second)
		requireContains(t, s.footer(), "trash failed: broken file", "1/2")
	})
}

func TestCopyImageUsesTransformedPixels(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		opts := bytesOptions(map[string][]byte{"a.png": pngData(t, 30, 10, color.White)}, "a.png")

		var (
			copied  []byte
			copyErr error
		)

		opts.ClipboardCopy = func(_ context.Context, data []byte) error {
			copied = data

			return copyErr
		}
		s := newBubbleSession(t, opts)
		s.resize(100, 30)
		s.press("r", "Y")
		requireContains(t, s.footer(), "copied image")

		cfg, err := png.DecodeConfig(bytes.NewReader(copied))
		if err != nil || cfg.Width != 10 || cfg.Height != 30 {
			t.Fatalf("copied %dx%d (err %v), want 10x30 png", cfg.Width, cfg.Height, err)
		}

		copyErr = errLoad

		s.press("Y")
		requireContains(t, s.footer(), "copy failed: broken file")
	})
}

func TestInfoOverlayShowsMetadata(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		img, err := media.LoadBytes(t.Context(), "photo.jpg", pngData(t, 400, 300, color.White))
		if err != nil {
			t.Fatalf("load: %v", err)
		}

		img.Format = "JPEG"
		img.FileSize = 2_516_582
		img.ModTime = time.Date(2024, 5, 6, 7, 8, 9, 0, time.UTC)
		img.EXIF = media.EXIF{
			Orientation: 6, Make: "Acme", Model: "Z1", Lens: "50mm Prime",
			DateTime: "2024:01:02 03:04:05", Exposure: "1/250s", FNumber: "f/2.8",
			ISO: 400, FocalLength: "50mm",
		}

		s := newBubbleSession(t, tui.Options{
			Paths:     []string{"photo.jpg"},
			Preloaded: map[string]*media.Image{"photo.jpg": img},
		})
		s.resize(80, 30)
		s.press("r")

		// Opening Image Info keeps the image placed around the card instead of hiding it.
		raw := s.press("i")
		requireContains(t, raw, "a=p,i=2,p=1,", "a=p,i=2,p=2,")
		requireContains(t, s.screen(),
			"photo.jpg", "JPEG · 400×300 (4:3 · 1.33)", "300×400", "2.4 MiB (2,516,582 B)",
			"2024-05-06 07:08:09", img.ColorModel+" · alpha: no", "90°", "bg: dark", "kitty",
			"Acme Z1", "50mm Prime", "2024:01:02 03:04:05", "1/250s", "f/2.8", "400",
		)
		requireMissing(t, s.screen(), "frames")

		// Help replaces the info card and removes every strip placement.
		helpRaw := s.press("?")
		requireContains(t, helpRaw, "a=d,d=i,i=2,p=1", "a=d,d=i,i=2,p=2")
		requireMissing(t, helpRaw, "a=p")
		requireMissing(t, s.screen(), "Acme Z1")
		requireContains(t, s.press("?"), "a=p,i=2,p=1")

		// Closing Image Info restores the single full placement and removes extra strips.
		s.press("i")
		closeRaw := s.press("i")
		requireContains(t, closeRaw, "a=p,i=2,p=1", "a=d,d=i,i=2,p=2")
	})
}

func TestInfoOverlayOmitsMissingEXIFAndDescribesAnimation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newBubbleSession(
			t,
			bytesOptions(map[string][]byte{"anim.gif": gifData(t, 3)}, "anim.gif"),
		)
		s.resize(80, 30)
		s.press("i")
		requireContains(t, s.screen(), "3 frames · loop: infinite")
		requireMissing(t, s.screen(), "EXIF", "Camera")
	})
}

func TestBorderlessUsesWholeTerminal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newBubbleSession(t, tui.Options{
			Paths:   []string{"full.png"},
			Loader:  stubLoader(map[string][2]int{"full.png": {800, 480}}),
			Trasher: func(context.Context, string) error { return nil },
		})
		s.resize(80, 24)

		requireContains(t, s.press("tab"), "\x1b[1;1H", "c=80,r=24")

		screen := s.screen()
		requireMissing(t, screen, "│", "full.png")

		if rows := strings.Count(screen, "\n") + 1; rows != 24 {
			t.Fatalf("borderless view has %d rows, want 24", rows)
		}

		// The image makes room for the prompt, which it would otherwise cover.
		requireContains(t, s.press("d"), "r=23")

		lines := strings.Split(s.screen(), "\n")
		requireContains(t, lines[len(lines)-1], "trash full.png? [y/n]")

		if len(lines) != 24 {
			t.Fatalf("prompt view has %d rows, want 24", len(lines))
		}

		requireContains(t, s.press("n"), "c=80,r=24")
		requireContains(t, s.press("tab"), "\x1b[2;")
		requireContains(t, s.screen(), "│", "full.png")
	})
}

func TestResizeRedetectsCellPixels(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cellW, cellH := 10, 20
		s := newBubbleSession(t, tui.Options{
			Paths:        []string{"a.png"},
			Loader:       stubLoader(map[string][2]int{"a.png": {1000, 1000}}),
			CellDetector: func() (int, int) { return cellW, cellH },
		})
		requireContains(t, s.resize(102, 43), "c=80,r=40")

		cellW, cellH = 10, 10

		requireContains(t, s.resize(102, 43), "c=40,r=40")

		cellW, cellH = 0, 0

		requireContains(t, s.resize(102, 43), "c=40,r=40")
	})
}

func TestHalfblockModeNeverEmitsKittySequences(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		files := map[string][]byte{
			"a.png":    pngData(t, 40, 20, color.NRGBA{R: 200, G: 10, B: 20, A: 255}),
			"anim.gif": gifData(t, 3),
		}
		opts := bytesOptions(files, "a.png", "anim.gif")
		opts.Protocol = kitty.ProtocolHalfblock
		opts.ProtocolFallback = true
		opts.Trasher = func(context.Context, string) error { return nil }
		s := newBubbleSession(t, opts)

		raw := s.resize(80, 24)
		requireContains(t, s.footer(), "half-block mode (no kitty graphics)")
		requireContains(t, s.model.View().Content, "▀", "38;2;200;10;20m")

		for line := range strings.SplitSeq(s.screen(), "\n") {
			if width := len([]rune(line)); width != 80 {
				t.Fatalf("line is %d columns wide, want 80: %q", width, line)
			}
		}

		raw += s.press("?")
		requireMissing(t, s.screen(), "▀")

		raw += s.press("esc", "+", "r", "t", "tab", "tab", "]")
		first := s.model.View().Content
		raw += s.advance(gifDelay)

		if s.model.View().Content == first {
			t.Fatal("animation did not advance")
		}

		raw += s.press("ctrl+r", "d", "y", "q")

		if !s.quit {
			t.Fatal("expected q to quit")
		}

		requireMissing(t, raw, "\x1b_G")
	})
}

func TestHostileFileNameCannotInjectSequences(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		path := "/pics/evil\x1b]0;owned\x07\n.png"
		s := newBubbleSession(t, tui.Options{
			Paths:  []string{path},
			Loader: stubLoader(map[string][2]int{path: {100, 100}}),
		})
		s.resize(80, 24)

		for _, key := range []string{"i", "/", "esc", "d"} {
			s.press(key)
			requireMissing(t, s.model.View().Content, "\x1b]0;", "\x07")

			if rows := strings.Count(s.screen(), "\n") + 1; rows != 24 {
				t.Fatalf("view has %d rows after %q, want 24", rows, key)
			}
		}
	})
}

func TestKnownSizeStartsBeforeFirstResize(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var written strings.Builder

		opts := galleryOptions(1)
		opts.Width, opts.Height = 80, 30
		opts.WriteRaw = func(seq string) { written.WriteString(seq) }
		s := newBubbleSession(t, opts)
		s.start(s.model.Init())
		s.advance(paintWait)
		requireContains(t, s.footer(), "200×200")

		// Images sent before the alternate screen would land on the main one.
		if written.Len() != 0 {
			t.Fatalf("wrote %q before the alternate screen", written.String())
		}

		s.handle(tui.AltScreenEnteredMsg{})
		requireContains(t, written.String(), "a=t,f=100,i=1", "a=p,i=1")

		written.Reset()
		s.resize(80, 30)

		if written.Len() != 0 {
			t.Fatalf("the unchanged size redrew %q", written.String())
		}

		s.resize(100, 30)
		requireContains(t, written.String(), "a=p,i=1")
	})
}

func TestQuitFastClearsImagesFirst(t *testing.T) {
	for _, test := range []struct {
		name    string
		painted bool
		want    []string
	}{
		{"painted", true, []string{kitty.DeleteAll(kitty.FramingDirect), "quit"}},
		{"before the alternate screen", false, []string{"quit"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var events []string

				opts := galleryOptions(1)
				opts.Width, opts.Height = 80, 30
				opts.WriteRaw = func(seq string) { events = append(events, seq) }
				opts.QuitFast = func() { events = append(events, "quit") }
				s := newBubbleSession(t, opts)
				s.start(s.model.Init())
				s.settle()

				if test.painted {
					s.handle(tui.AltScreenEnteredMsg{})
				}

				events = nil

				s.press("q")

				if !slices.Equal(events, test.want) || s.quit {
					t.Fatalf("events = %q, tea.Quit = %t, want %q", events, s.quit, test.want)
				}
			})
		})
	}
}

func TestInitialLoadIsNotRepeated(t *testing.T) {
	ready := &media.Image{Width: 300, Height: 100, Format: "PNG", PNGBytes: []byte("png")}

	for _, test := range []struct {
		name    string
		pending bool
		result  tui.LoadResult
		want    string
	}{
		{"finished", false, tui.LoadResult{Image: ready}, "300×100"},
		{"running", true, tui.LoadResult{Image: ready}, "300×100"},
		{"failed", false, tui.LoadResult{Err: errLoad}, "load failed: broken file"},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				opts := galleryOptions(2)
				load := opts.Loader
				loads := make(chan string, 8)
				opts.Loader = func(ctx context.Context, path string) (*media.Image, error) {
					loads <- filepath.Base(path)

					return load(ctx, path)
				}

				initial := make(chan tui.LoadResult, 1)
				opts.InitialLoad = initial
				opts.Width, opts.Height = 80, 30

				if !test.pending {
					initial <- test.result
				}

				s := newBubbleSession(t, opts)
				s.start(s.model.Init())

				if test.pending {
					s.settle()
					requireMissing(t, s.screen(), test.want)

					initial <- test.result
				}

				s.settle()
				requireContains(t, s.screen(), test.want)

				close(loads)

				for path := range loads {
					if path == "img01.png" {
						t.Fatal("loaded the initial image again")
					}
				}
			})
		})
	}
}

func TestSiblingsJoinSingleImage(t *testing.T) {
	gallery := galleryOptions(3).Paths

	for _, test := range []struct {
		name     string
		siblings []string
		closed   bool
		want     string
	}{
		{"gallery", gallery, false, "2/3"},
		{"discovery canceled", nil, true, ""},
		{"image missing from gallery", []string{gallery[0], gallery[2]}, false, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				opts := galleryOptions(3)
				opts.Paths = gallery[1:2]
				siblings := make(chan []string, 1)
				opts.SiblingsLoad = siblings
				s := newBubbleSession(t, opts)
				s.start(s.model.Init())
				s.resize(80, 30)

				if test.closed {
					close(siblings)
				} else {
					siblings <- test.siblings
				}

				s.settle()
				requireContains(t, s.footer(), "img02.png")

				if got := galleryPosition.FindString(s.footer()); got != test.want {
					t.Fatalf("gallery position = %q, want %q", got, test.want)
				}
			})
		})
	}

	t.Run("prefetches and arms compare", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			opts := galleryOptions(3)
			opts.Paths = gallery[1:2]
			opts.StartCompare = true
			siblings := make(chan []string, 1)
			opts.SiblingsLoad = siblings
			s := newBubbleSession(t, opts)
			s.start(s.model.Init())
			s.resize(80, 30)

			siblings <- gallery

			s.settle()

			// Both neighbors are decoded, so stepping shows them at once.
			s.raw.Reset()
			s.handle(keyPress("]"))
			s.settle()
			requireContains(t, s.raw.String(), "a=p,i=2")
			requireContains(t, s.footer(), "3/3")

			// The armed anchor is the image before the one the viewer started on.
			s.press("space")
			requireContains(t, s.footer(), "img01.png", "1/3")
		})
	})
}

func TestFastLoadNeedsNoLoadingText(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		opts := galleryOptions(1)
		load := opts.Loader
		opts.Loader = func(ctx context.Context, path string) (*media.Image, error) {
			time.Sleep(loadingWait / 2)

			return load(ctx, path)
		}
		s := newBubbleSession(t, opts)
		s.resize(80, 30)
		s.advance(time.Second)

		s.raw.Reset()
		s.handle(keyPress("ctrl+r"))
		s.settle()
		requireMissing(t, s.screen(), "loading…")

		// The canvas stayed blank, so the image goes up as soon as it is ready.
		requireContains(t, s.raw.String()+s.advance(loadingWait/2+time.Millisecond), "a=p,i=2")
	})
}

func TestTmuxPassthroughRendersPlaceholders(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		opts := galleryOptions(1)
		opts.Framing = kitty.FramingTmuxPassthrough
		s := newBubbleSession(t, opts)
		raw := s.resize(80, 30)

		requireContains(t, raw, "\x1bPtmux;", "a=p,U=1,i=16,")
		requireContains(t, s.model.View().Content, "\x1b[38;5;16m\U0010EEEE\u0305\u0305")

		// Opening Image Info keeps placeholders around the card while keeping every row aligned.
		s.press("i")
		requireContains(t, s.model.View().Content, "\U0010EEEE", "Image Info")

		for line := range strings.SplitSeq(s.screen(), "\n") {
			if width := lipgloss.Width(line); width != 80 {
				t.Fatalf("info line width = %d, want 80: %q", width, line)
			}
		}

		// Opening Help replaces the placeholder grid with overlay text.
		s.press("?")
		requireMissing(t, s.model.View().Content, "\U0010EEEE")

		// Closing Help restores the placeholder grid.
		s.press("esc")
		requireContains(t, s.model.View().Content, "\U0010EEEE\u0305\u0305")
	})
}

func TestHalfblockInfoOverlayKeepsImageVisible(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		opts := bytesOptions(
			map[string][]byte{
				"solid.png": pngData(t, 400, 300, color.RGBA{R: 200, G: 100, B: 50, A: 255}),
			},
			"solid.png",
		)
		opts.Protocol = kitty.ProtocolHalfblock
		s := newBubbleSession(t, opts)
		s.resize(80, 30)

		s.press("i")
		requireContains(t, s.screen(), "Image Info", "▀")

		for line := range strings.SplitSeq(s.screen(), "\n") {
			if width := len([]rune(line)); width != 80 {
				t.Fatalf("halfblock info line width = %d, want 80: %q", width, line)
			}
		}
	})
}

func TestMaxUploadBytesDownscalesUploadAndScalesCrop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		opts := bytesOptions(
			map[string][]byte{
				"huge.png": pngData(t, 800, 400, color.RGBA{R: 40, G: 120, B: 200, A: 255}),
			},
			"huge.png",
		)
		opts.MaxUploadBytes = 400 * 200 * 4
		s := newBubbleSession(t, opts)
		raw := s.resize(80, 30)

		// Footer keeps original dimensions while the uploaded PNG and source crop fit the budget.
		requireContains(t, s.footer(), "800×400")
		requireContains(t, raw, "w=400,h=200")

		matches := uploadPayload.FindStringSubmatch(raw)
		if len(matches) < 2 {
			t.Fatalf("missing uploaded PNG payload in %q", raw)
		}

		decoded, err := base64.StdEncoding.DecodeString(matches[1])
		if err != nil {
			t.Fatalf("decode upload base64: %v", err)
		}

		cfg, err := png.DecodeConfig(bytes.NewReader(decoded))
		if err != nil {
			t.Fatalf("decode uploaded PNG config: %v", err)
		}

		if int64(cfg.Width)*int64(cfg.Height)*4 > opts.MaxUploadBytes {
			t.Fatalf("uploaded %dx%d exceeds budget %d", cfg.Width, cfg.Height, opts.MaxUploadBytes)
		}
	})
}

func TestMaxUploadDimensionDownscalesTallImageAndScalesCrop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		opts := bytesOptions(
			map[string][]byte{
				"tall.png": pngData(
					t,
					10,
					kitty.MaxImageDimension+1,
					color.RGBA{R: 40, G: 120, B: 200, A: 255},
				),
			},
			"tall.png",
		)
		s := newBubbleSession(t, opts)
		raw := s.resize(80, 30)

		requireContains(t, s.footer(), fmt.Sprintf("10×%d", kitty.MaxImageDimension+1))
		requireContains(t, raw, fmt.Sprintf("w=10,h=%d", kitty.MaxImageDimension))
	})
}

func TestMaxUploadDimensionSkipsDirectFileUploadOnLocalTransport(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "wide.png")
		if err := os.WriteFile(
			path,
			pngData(t, 200, 40, color.RGBA{R: 20, G: 160, B: 80, A: 255}),
			0o600,
		); err != nil {
			t.Fatalf("write png: %v", err)
		}

		opts := tui.Options{
			Paths:              []string{path},
			LocalTransport:     true,
			MaxUploadDimension: 100,
			CellW:              10,
			CellH:              20,
		}
		s := newBubbleSession(t, opts)
		raw := s.resize(80, 30)

		if fileUpload.MatchString(raw) {
			t.Fatalf("expected oversized PNG to skip direct file upload, got %q", raw)
		}

		requireContains(t, s.footer(), "200×40")
		requireContains(t, raw, "w=100,h=20")
	})
}

func TestCustomKeybindingsAndHelpOverlay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		keys := config.DefaultKeys()
		keys.Viewer["rotate_cw"] = []string{"u"}
		keys.Viewer["open_help"] = []string{"f1"}
		keys.Viewer["quit"] = []string{"Q"}
		keys.Viewer["trash"] = nil

		opts := bytesOptions(
			map[string][]byte{
				"solid.png": pngData(t, 400, 300, color.RGBA{R: 200, G: 100, B: 50, A: 255}),
			},
			"solid.png",
		)
		opts.Keys = &keys

		s := newBubbleSession(t, opts)
		s.resize(100, 30)

		// Default rotate key no longer fires; rebound key does.
		s.press("r")
		requireMissing(t, s.footer(), "90°")
		s.press("u")
		requireContains(t, s.footer(), "90°")

		// Unbound trash key does nothing.
		s.press("d")
		requireMissing(t, s.footer(), "Trash")

		// Custom help key opens help showing the custom bindings.
		s.resize(100, 300)
		s.press("f1")
		requireRow(t, s.screen(), "u Rotate 90° clockwise", "f1 Open help overlay", "Q Exit viewer")
		requireMissing(t, s.screen(), "Move image to trash")
		s.press("esc")

		// Default quit key no longer quits; rebound quit key does.
		s.press("q")

		if s.quit {
			t.Fatal("default 'q' should not quit when rebound to 'Q'")
		}

		s.press("Q")

		if !s.quit {
			t.Fatal("rebound 'Q' should quit")
		}
	})
}

func TestNoAutoplayOpensAnimatedImagePaused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		files := map[string][]byte{"anim.gif": gifData(t, 2)}
		opts := bytesOptions(files, "anim.gif")
		opts.NoAutoplay = true
		s := newBubbleSession(t, opts)
		s.resize(80, 30)

		requireContains(t, s.footer(), "⏸ 1/2")
		s.advance(5 * gifDelay)
		requireContains(t, s.footer(), "⏸ 1/2")

		s.press("a")
		requireContains(t, s.footer(), "▶ 1/2", "playing")
		s.advance(gifDelay)
		requireContains(t, s.footer(), "▶ 2/2")

		s.press("a", ".")
		requireContains(t, s.footer(), "⏸ 1/2")
	})
}

func TestNoConfirmTrashDeletesImmediately(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		opts := galleryOptions(3)
		opts.NoConfirmTrash = true

		var trashed []string

		opts.Trasher = func(_ context.Context, path string) error {
			trashed = append(trashed, path)

			return nil
		}
		s := newBubbleSession(t, opts)
		s.resize(100, 30)

		s.press("d")
		requireMissing(t, s.footer(), "[y/n]")
		requireContains(t, s.footer(), "trashed img01.png", "1/2")

		if want := []string{opts.Paths[0]}; !slices.Equal(trashed, want) {
			t.Fatalf("trashed = %v, want %v", trashed, want)
		}
	})

	synctest.Test(t, func(t *testing.T) {
		opts := tui.Options{
			Paths:  []string{tui.StdinPath},
			Loader: stubLoader(map[string][2]int{tui.StdinPath: {10, 10}}),
			Trasher: func(context.Context, string) error {
				t.Error("stdin must not be trashed")

				return nil
			},
			NoConfirmTrash: true,
		}
		s := newBubbleSession(t, opts)
		s.resize(80, 30)

		s.press("d")
		requireContains(t, s.footer(), "cannot trash stdin")
	})
}

func TestCustomZoomAndPanSteps(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		newTall := func(opts tui.Options) *session {
			opts.Paths = []string{"tall.png"}
			opts.Loader = stubLoader(map[string][2]int{"tall.png": {1000, 4000}})
			s := newBubbleSession(t, opts)
			s.resize(102, 43) // 100x40 cells, 1000x800 pixels

			return s
		}

		s := newTall(tui.Options{ZoomStep: 2, PanStep: 12, FinePanStep: 3})
		s.press("w")
		requireContains(t, s.footer(), "100%")

		s.press("+")
		requireContains(t, s.footer(), "200%")
		s.press("-", "-")
		requireContains(t, s.footer(), "50%")

		s.step(tea.MouseWheelMsg{Button: tea.MouseWheelUp, X: 50, Y: 20})
		requireContains(t, s.footer(), "100%")
		s.step(tea.MouseWheelMsg{Button: tea.MouseWheelDown, X: 50, Y: 20})
		requireContains(t, s.footer(), "50%")

		s = newTall(tui.Options{ZoomStep: 2, PanStep: 12, FinePanStep: 3})
		s.press("w")
		requireContains(t, s.press("j"), "y=240,")
		requireContains(t, s.press("J"), "y=300,")
	})
}

func TestCustomThemeColorsAndTerminalBG(t *testing.T) {
	const (
		customBG     = "48;2;30;30;46m"
		customAccent = "48;2;137;180;250"
		customAccFG  = "38;2;17;17;27"
		blackBG      = "48;2;0;0;0m"
		lightCanvas  = "48;2;242;242;242m"
	)

	files := map[string][]byte{"clear.png": pngData(t, 32, 32, color.Transparent)}

	synctest.Test(t, func(t *testing.T) {
		theme := config.DefaultTheme()
		theme.BG = "#1e1e2e"
		theme.Accent = "#89b4fa"
		theme.AccentFG = "#11111b"
		opts := bytesOptions(files, "clear.png")
		opts.Theme = &theme
		s := newBubbleSession(t, opts)
		s.resize(80, 30)

		requireContains(t, s.model.View().Content, customBG)
		requireMissing(t, s.model.View().Content, blackBG)

		s.press("?")
		requireContains(t, s.model.View().Content, customAccent, customAccFG)
	})

	synctest.Test(t, func(t *testing.T) {
		s := newBubbleSession(t, bytesOptions(files, "clear.png"))
		s.resize(80, 30)

		requireContains(t, s.model.View().Content, blackBG)
	})

	synctest.Test(t, func(t *testing.T) {
		theme := config.DefaultTheme()
		theme.BG = "terminal"
		opts := bytesOptions(files, "clear.png")
		opts.Theme = &theme
		s := newBubbleSession(t, opts)
		s.resize(80, 30)

		requireMissing(t, s.model.View().Content, blackBG)

		s.press("t")
		requireContains(t, s.footer(), "bg: light")
		requireContains(t, s.model.View().Content, lightCanvas)
		requireMissing(t, s.model.View().Content, blackBG)

		s.press("?")
		requireContains(t, s.screen(), "HELP")
		requireMissing(t, s.model.View().Content, blackBG)
	})
}

func TestExternalOpenerArgs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("opener scripts need a POSIX shell")
	}

	binDir := t.TempDir()
	outDir := t.TempDir()

	script := func(name string) string {
		out := filepath.Join(outDir, name)
		body := fmt.Sprintf(
			"#!/bin/sh\nprintf '%%s\\n' \"$@\" > %[1]s.tmp && mv %[1]s.tmp %[1]s\n",
			out,
		)

		if err := os.WriteFile(filepath.Join(binDir, name), []byte(body), 0o700); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}

		return out
	}

	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	read := func(out string) []string {
		t.Helper()

		deadline := time.Now().Add(5 * time.Second)

		for time.Now().Before(deadline) {
			if data, err := os.ReadFile(out); err == nil {
				return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
			}

			time.Sleep(5 * time.Millisecond)
		}

		t.Fatalf("%s never ran", out)

		return nil
	}

	tests := []struct {
		name    string
		command []string
		want    []string
	}{
		{"appends path", []string{"gimp"}, []string{"/tmp/a.png"}},
		{"keeps leading args", []string{"gimp", "--new"}, []string{"--new", "/tmp/a.png"}},
		{
			"replaces placeholder",
			[]string{"gimp", "--file", "{}", "--flag"},
			[]string{"--file", "/tmp/a.png", "--flag"},
		},
		{
			"replaces every placeholder",
			[]string{"gimp", "{}", "{}"},
			[]string{"/tmp/a.png", "/tmp/a.png"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := script("gimp")
			if err := os.Remove(out); err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}

			if err := tui.NewExternalOpener(tt.command)(t.Context(), "/tmp/a.png"); err != nil {
				t.Fatalf("open: %v", err)
			}

			if got := read(out); !slices.Equal(got, tt.want) {
				t.Fatalf("args = %q, want %q", got, tt.want)
			}
		})
	}

	t.Run("empty command uses platform opener", func(t *testing.T) {
		name := "xdg-open"
		if runtime.GOOS == "darwin" {
			name = "open"
		}

		out := script(name)

		if err := tui.NewExternalOpener(nil)(t.Context(), "/tmp/a.png"); err != nil {
			t.Fatalf("open: %v", err)
		}

		if got := read(out); !slices.Equal(got, []string{"/tmp/a.png"}) {
			t.Fatalf("args = %q", got)
		}
	})

	t.Run("missing program fails", func(t *testing.T) {
		if err := tui.NewExternalOpener(
			[]string{"no-such-viewer"},
		)(
			t.Context(),
			"/tmp/a.png",
		); err == nil {
			t.Fatal("expected an error")
		}
	})

	t.Run("detaches into its own session", func(t *testing.T) {
		out := filepath.Join(outDir, "sid")
		body := fmt.Sprintf(
			"#!/bin/sh\n"+
				"printf '%%s %%s\\n' \"$$\" \"$(ps -o sid= -p $$ | tr -d ' ')\" > %[1]s.tmp && "+
				"mv %[1]s.tmp %[1]s\n",
			out,
		)

		if err := os.WriteFile(filepath.Join(binDir, "sidcheck"), []byte(body), 0o700); err != nil {
			t.Fatalf("write sidcheck: %v", err)
		}

		if err := tui.NewExternalOpener(
			[]string{"sidcheck"},
		)(
			t.Context(),
			"/tmp/a.png",
		); err != nil {
			t.Fatalf("open: %v", err)
		}

		lines := read(out)

		fields := strings.Fields(strings.Join(lines, " "))
		if len(fields) != 2 || fields[0] == "" || fields[0] != fields[1] {
			t.Fatalf("expected child to lead its own session (pid == sid), got %q", lines)
		}
	})
}

func TestOpenExternalAndQuit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var (
			opened  []string
			openErr error
		)

		opts := galleryOptions(2)
		opts.Opener = func(_ context.Context, path string) error {
			opened = append(opened, path)

			return openErr
		}

		s := newBubbleSession(t, opts)
		defer s.close()

		s.resize(100, 30)

		// Lowercase o opens externally and keeps kiv running.
		s.press("o")

		if s.quit {
			t.Fatal("expected 'o' to keep kiv open")
		}

		requireContains(t, s.footer(), "opened")

		// Failed O keeps kiv open and reports the error in the footer.
		openErr = errLoad

		s.press("O")

		if s.quit {
			t.Fatal("expected failed 'O' to keep kiv open")
		}

		requireContains(t, s.footer(), "open failed: broken file")

		// Successful O launches the current image and quits kiv.
		openErr = nil

		s.press("]", "O")

		if !s.quit {
			t.Fatal("expected 'O' to quit kiv once launch succeeds")
		}

		want := []string{opts.Paths[0], opts.Paths[0], opts.Paths[1]}
		if !slices.Equal(opened, want) {
			t.Fatalf("opened = %v, want %v", opened, want)
		}
	})

	synctest.Test(t, func(t *testing.T) {
		called := false
		opts := bytesOptions(
			map[string][]byte{tui.StdinPath: pngData(t, 16, 16, color.White)},
			tui.StdinPath,
		)
		opts.Opener = func(_ context.Context, _ string) error {
			called = true

			return nil
		}

		s := newBubbleSession(t, opts)
		defer s.close()

		s.resize(100, 30)
		s.press("O")

		if s.quit || called {
			t.Fatalf(
				"expected stdin bailout to stay open without calling opener (quit=%v called=%v)",
				s.quit,
				called,
			)
		}

		requireContains(t, s.footer(), "cannot open stdin")
	})

	synctest.Test(t, func(t *testing.T) {
		var opened string

		opts := tui.Options{
			Paths: []string{"/broken.avif"},
			Loader: func(_ context.Context, _ string) (*media.Image, error) {
				return nil, errLoad
			},
			Opener: func(_ context.Context, path string) error {
				opened = path

				return nil
			},
		}

		s := newBubbleSession(t, opts)
		defer s.close()

		s.resize(100, 30)
		s.press("O")

		if !s.quit || opened != "/broken.avif" {
			t.Fatalf(
				"expected bailout on load error to open /broken.avif and quit (quit=%v opened=%q)",
				s.quit,
				opened,
			)
		}
	})
}

func TestPopupResizeAdaptsOnNavigateRotateAndBorderless(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		type resizeCall struct {
			w, h       int
			borderless bool
		}

		var calls []resizeCall

		opts := bytesOptions(map[string][]byte{
			"/a.png": pngData(t, 16, 4, color.RGBA{R: 255, A: 255}),
			"/b.png": pngData(t, 4, 12, color.RGBA{G: 255, A: 255}),
		}, "/a.png", "/b.png")
		opts.ResizePopup = func(_ context.Context, w int, h int, borderless bool) {
			calls = append(calls, resizeCall{w: w, h: h, borderless: borderless})
		}

		s := newBubbleSession(t, opts)
		defer s.close()

		s.resize(80, 24)

		if len(calls) != 1 || calls[0] != (resizeCall{w: 16, h: 4, borderless: false}) {
			t.Fatalf("initial calls = %+v, want 16x4 framed", calls)
		}

		// Navigating to a portrait image resizes to its aspect ratio.
		s.press("]")

		if len(calls) != 2 || calls[1] != (resizeCall{w: 4, h: 12, borderless: false}) {
			t.Fatalf("after next calls = %+v, want 4x12 framed", calls)
		}

		// Rotating swaps dimensions and adapts the popup.
		s.press("r")

		if len(calls) != 3 || calls[2] != (resizeCall{w: 12, h: 4, borderless: false}) {
			t.Fatalf("after rotate calls = %+v, want 12x4 framed", calls)
		}

		// Toggling borderless passes the updated borderless state.
		s.press("tab")

		if len(calls) != 4 || calls[3] != (resizeCall{w: 12, h: 4, borderless: true}) {
			t.Fatalf("after borderless calls = %+v, want 12x4 borderless", calls)
		}

		// Synced compare flip keeps the popup size stable.
		s.press("space")

		if len(calls) != 4 {
			t.Fatalf("compare flip should not resize popup: calls = %+v", calls)
		}
	})
}

func TestPopupResizeCancelsSupersededRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		firstStarted := make(chan struct{})
		firstCanceled := make(chan struct{})

		opts := bytesOptions(map[string][]byte{
			"/a.png": pngData(t, 16, 4, color.RGBA{R: 255, A: 255}),
			"/b.png": pngData(t, 4, 12, color.RGBA{G: 255, A: 255}),
		}, "/a.png", "/b.png")
		opts.ResizePopup = func(ctx context.Context, w int, _ int, _ bool) {
			if w == 16 {
				close(firstStarted)
				<-ctx.Done()
				close(firstCanceled)
			}
		}

		s := newBubbleSession(t, opts)
		defer s.close()

		s.resize(80, 24)
		<-firstStarted

		// Navigating cancels the still-running first resize request.
		s.press("]")
		<-firstCanceled
	})
}

func customKeys(scope map[string]map[string][]string) *config.KeysConfig {
	keys := config.DefaultKeys()
	groups := map[string]map[string][]string{
		"global":  keys.Global,
		"viewer":  keys.Viewer,
		"overlay": keys.Overlay,
		"help":    keys.Help,
		"info":    keys.Info,
		"picker":  keys.Picker,
		"confirm": keys.Confirm,
	}

	for name, bindings := range scope {
		maps.Copy(groups[name], bindings)
	}

	return &keys
}

func viewerKeys(bindings map[string][]string) *config.KeysConfig {
	return customKeys(map[string]map[string][]string{"viewer": bindings})
}

func tallOptions(keys *config.KeysConfig) tui.Options {
	return tui.Options{
		Paths:  []string{"tall.png"},
		Loader: stubLoader(map[string][2]int{"tall.png": {1000, 4000}}),
		Keys:   keys,
	}
}

func TestEscAndCtrlCAreRebindable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		keys := customKeys(map[string]map[string][]string{
			"viewer": {"quit": {"q"}},
			"global": {"quit": {"ctrl+q"}},
		})

		opts := galleryOptions(2)
		opts.Keys = keys
		s := newBubbleSession(t, opts)
		s.resize(80, 24)

		s.press("esc", "ctrl+c")

		if s.quit {
			t.Fatal("esc and ctrl+c quit although both are unbound")
		}

		s.press("?", "q")

		if !s.quit {
			t.Fatal("overlay q did not quit")
		}
	})

	synctest.Test(t, func(t *testing.T) {
		s := newBubbleSession(t, galleryOptions(2))
		s.resize(80, 24)
		s.press("?", "esc")

		if s.quit {
			t.Fatal("esc quit the viewer instead of closing help")
		}

		s.press("ctrl+c")

		if !s.quit {
			t.Fatal("default ctrl+c did not quit")
		}
	})

	synctest.Test(t, func(t *testing.T) {
		opts := galleryOptions(2)
		opts.Keys = customKeys(map[string]map[string][]string{"global": {"quit": {"ctrl+q"}}})
		s := newBubbleSession(t, opts)
		s.resize(80, 24)

		s.press("ctrl+c")

		if s.quit {
			t.Fatal("rebound global quit still quits on ctrl+c")
		}

		s.press("ctrl+q")

		if !s.quit {
			t.Fatal("rebound global quit did not quit on ctrl+q")
		}
	})
}

func TestKeySequencesShowPendingChordAndCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		opts := galleryOptions(9)
		opts.Keys = viewerKeys(map[string][]string{"first_image": {"g g"}, "open_help": {"g ?"}})
		s := newBubbleSession(t, opts)
		s.resize(100, 30)

		s.press("G")
		requireContains(t, s.footer(), "9/9")

		s.press("g")
		requireContains(t, s.footer(), "g …", "9/9")

		s.press("g")
		requireContains(t, s.footer(), "1/9")
		requireMissing(t, s.footer(), "…")

		// A key that continues no chord cancels it without acting.
		s.press("G", "g", "x")
		requireContains(t, s.footer(), "9/9")
		requireMissing(t, s.footer(), "…")
		s.press("g", "g")
		requireContains(t, s.footer(), "1/9")

		// Completing a chord that opens an overlay leaves nothing pending in it.
		s.press("g", "?")
		requireContains(t, s.footer(), "HELP")
		requireMissing(t, s.footer(), "…")
	})

	synctest.Test(t, func(t *testing.T) {
		opts := galleryOptions(3)
		opts.Keys = customKeys(map[string]map[string][]string{"overlay": {"scroll_top": {"g g"}}})
		s := newBubbleSession(t, opts)
		s.resize(100, 30)

		s.press("?", "g")
		requireContains(t, s.footer(), "HELP", "g …")

		s.press("esc")
		requireMissing(t, s.footer(), "…")
		requireContains(t, s.footer(), "HELP")
	})
}

func TestPickerKeepsTypedTextApartFromCommands(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newBubbleSession(t, galleryOptions(4))
		s.resize(100, 30)

		s.press("/", "q", "?", "/", "i", "x")
		requireContains(t, s.screen(), "/ q?/ix█")

		if s.quit {
			t.Fatal("typing q in the picker quit the viewer")
		}

		requireContains(t, s.footer(), "JUMP")

		s.press("ctrl+u", "down", "down", "enter")
		requireContains(t, s.footer(), "3/4")

		s.press("/", "ctrl+c")

		if !s.quit {
			t.Fatal("ctrl+c did not quit from the picker")
		}
	})
}

func TestPickerHintsFollowBindings(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		opts := galleryOptions(3)
		opts.Keys = customKeys(map[string]map[string][]string{
			"picker": {"accept": {"tab"}, "cancel": {}, "move_up": {"ctrl+p"}},
		})
		s := newBubbleSession(t, opts)
		s.resize(100, 30)

		s.press("/")
		requireContains(t, s.screen(), "ctrl+p/↓ select", "tab jump")
		requireMissing(t, s.screen(), "close")
	})
}

func TestTrashPromptFollowsBindings(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		opts := galleryOptions(3)
		opts.Keys = customKeys(map[string]map[string][]string{
			"confirm": {"confirm": {"c"}, "cancel": {"v"}},
		})
		s := newBubbleSession(t, opts)
		s.resize(100, 30)

		s.press("d")
		requireContains(t, s.footer(), "trash img01.png? [c/v]")

		s.press("y", "n", "esc")
		requireContains(t, s.footer(), "[c/v]")

		s.press("ctrl+c")

		if !s.quit {
			t.Fatal("ctrl+c did not quit from the trash prompt")
		}
	})

	synctest.Test(t, func(t *testing.T) {
		opts := galleryOptions(3)
		opts.Keys = customKeys(map[string]map[string][]string{"confirm": {"cancel": {}}})
		s := newBubbleSession(t, opts)
		s.resize(100, 30)

		s.press("d")
		requireContains(t, s.footer(), "trash img01.png? [y]")
	})
}

func TestPanActionsOnlyStepWhenAskedTo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		opts := galleryOptions(3)
		opts.Keys = viewerKeys(map[string][]string{"pan_left": {"c"}, "pan_right": {"v"}})
		s := newBubbleSession(t, opts)
		s.resize(100, 30)

		s.press("c", "v")
		requireContains(t, s.footer(), "1/3")

		s.press("l")
		requireContains(t, s.footer(), "2/3")
		s.press("h", "h")
		requireContains(t, s.footer(), "3/3")
	})
}

func TestPanEdgeAndCenterActions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		keys := viewerKeys(map[string][]string{
			"pan_edge_bottom": {"B"}, "pan_edge_top": {"T"}, "pan_center": {"C"},
			"pan_page_down": {"P"}, "pan_half_page_down": {"D"},
		})
		s := newBubbleSession(t, tallOptions(keys))
		s.resize(102, 43)
		s.press("w")

		requireContains(t, s.press("B"), "y=3200,")
		requireContains(t, s.press("T"), "y=0,")
		requireContains(t, s.press("C"), "y=1600,")
		requireContains(t, s.press("T", "P"), "y=800,")
		requireContains(t, s.press("D"), "y=1200,")
	})
}

func TestZoomAndFitActions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		keys := viewerKeys(map[string][]string{
			"zoom_50": {"5"}, "zoom_200": {"2"}, "toggle_fit_native": {"N"},
			"cycle_fit_mode": {"M"}, "reset_view": {"U"}, "zoom_in_fine": {"F"},
			"zoom_in_coarse": {"C"},
		})
		opts := tallOptions(keys)
		opts.ZoomStep = 2
		s := newBubbleSession(t, opts)
		s.resize(102, 43)

		requireContains(t, s.footer(), "20%")

		s.press("5")
		requireContains(t, s.footer(), "50%")
		s.press("2")
		requireContains(t, s.footer(), "200%")

		s.press("U")
		requireContains(t, s.footer(), "20%")

		s.press("N")
		requireContains(t, s.footer(), "100%")
		requireMissing(t, s.footer(), "fit")
		s.press("N")
		requireContains(t, s.footer(), "20%")

		s.press("M")
		requireContains(t, s.footer(), "fit-w")
		s.press("M")
		requireContains(t, s.footer(), "fit-h")
		s.press("M")
		requireContains(t, s.footer(), "100%")
		requireMissing(t, s.footer(), "fit")
		s.press("M")
		requireContains(t, s.footer(), "20%")

		s.press("5", "C")
		requireContains(t, s.footer(), "200%")
		s.press("U", "5", "F")
		requireContains(t, s.footer(), "71%")
	})
}

func TestResetViewAndTransformActions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		keys := viewerKeys(map[string][]string{
			"rotate_180": {"8"}, "reset_transform": {"T"}, "reset_view": {"U"},
		})
		opts := bytesOptions(
			map[string][]byte{"tall.png": pngData(t, 100, 400, color.White)},
			"tall.png",
		)
		opts.Keys = keys
		s := newBubbleSession(t, opts)
		s.resize(102, 43)

		s.press("8")
		requireContains(t, s.footer(), "180°")
		s.press("T")
		requireMissing(t, s.footer(), "°")

		s.press("r", "x", "w", "+")
		requireContains(t, s.footer(), "90° H")

		s.press("U")
		requireMissing(t, s.footer(), "°")
		requireMissing(t, s.footer(), "fit-w")
	})
}

func TestAnchorAndJumpBackActions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		opts := galleryOptions(5)
		opts.Keys = viewerKeys(map[string][]string{"clear_anchor": {"A"}, "jump_back": {"B"}})
		s := newBubbleSession(t, opts)
		s.resize(100, 30)

		s.press("m")
		requireContains(t, s.footer(), "CMP")
		s.press("A")
		requireContains(t, s.footer(), "anchor cleared")
		requireMissing(t, s.footer(), "CMP")

		s.press("G")
		requireContains(t, s.footer(), "5/5")
		s.press("B")
		requireContains(t, s.footer(), "1/5")
		s.press("B")
		requireContains(t, s.footer(), "5/5")
	})
}

func TestMarkingActions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		opts := galleryOptions(5)
		opts.Keys = viewerKeys(map[string][]string{
			"mark_and_next": {"M"}, "mark_all": {"A"}, "unmark_all": {"U"}, "invert_marks": {"I"},
			"next_marked": {"N"}, "prev_marked": {"P"}, "unmark_and_next": {"V"},
		})
		s := newBubbleSession(t, opts)
		s.resize(100, 30)

		s.press("M", "M")
		requireContains(t, s.footer(), "★2", "3/5")

		s.press("V")
		requireContains(t, s.footer(), "★2", "4/5")

		s.press("U")
		requireMissing(t, s.footer(), "★")

		s.press("s", "I")
		requireContains(t, s.footer(), "★4")
		requireMissing(t, s.footer(), "SEL")

		// Images 1, 2, 3, and 5 are marked; jumping skips the current image and wraps.
		s.press("N")
		requireContains(t, s.footer(), "5/5")
		s.press("N")
		requireContains(t, s.footer(), "1/5")
		s.press("P")
		requireContains(t, s.footer(), "5/5")
		s.press("P")
		requireContains(t, s.footer(), "3/5")

		s.press("A")
		requireContains(t, s.footer(), "★5", "SEL")
	})
}

func TestTrashNowSkipsConfirmationButNotTheStdinGuard(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		opts := galleryOptions(3)
		opts.Keys = viewerKeys(map[string][]string{"trash_now": {"9"}})

		var trashed []string

		opts.Trasher = func(_ context.Context, path string) error {
			trashed = append(trashed, path)

			return nil
		}
		s := newBubbleSession(t, opts)
		s.resize(100, 30)

		s.press("9")
		requireMissing(t, s.footer(), "[y/n]")
		requireContains(t, s.footer(), "trashed img01.png")

		if want := []string{opts.Paths[0]}; !slices.Equal(trashed, want) {
			t.Fatalf("trashed = %v, want %v", trashed, want)
		}
	})

	synctest.Test(t, func(t *testing.T) {
		opts := tui.Options{
			Paths:  []string{tui.StdinPath},
			Loader: stubLoader(map[string][2]int{tui.StdinPath: {10, 10}}),
			Keys:   viewerKeys(map[string][]string{"trash_now": {"9"}}),
			Trasher: func(context.Context, string) error {
				t.Error("stdin must not be trashed")

				return nil
			},
		}
		s := newBubbleSession(t, opts)
		s.resize(80, 30)

		s.press("9")
		requireContains(t, s.footer(), "cannot trash stdin")
	})
}

func TestQuitNoOutputDropsMarkedPaths(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		opts := galleryOptions(3)
		opts.Keys = viewerKeys(map[string][]string{"quit_no_output": {"Q"}})
		s := newBubbleSession(t, opts)
		s.resize(100, 30)

		s.press("s", "]", "s")

		if len(s.marked()) != 2 {
			t.Fatalf("marked = %v, want two paths", s.marked())
		}

		s.press("Q")

		if !s.quit {
			t.Fatal("quit_no_output did not quit")
		}

		if marked := s.marked(); marked != nil {
			t.Fatalf("marked = %v after quit_no_output, want none", marked)
		}
	})
}

func TestPickerMarkAndMoveActions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		opts := galleryOptions(5)
		opts.Keys = customKeys(map[string]map[string][]string{
			"picker": {
				"toggle_mark": {"tab"}, "move_top": {"home"}, "move_bottom": {"end"},
				"accept_keep_open": {"ctrl+d"}, "cancel_if_empty": {},
			},
		})
		s := newBubbleSession(t, opts)
		s.resize(100, 30)

		s.press("/", "end", "enter")
		requireContains(t, s.footer(), "5/5")

		s.press("/", "home", "enter")
		requireContains(t, s.footer(), "1/5")

		// Marking leaves the picker open on the same match.
		s.press("/", "down", "tab")
		requireContains(t, s.footer(), "JUMP")
		requireContains(t, s.screen(), "★ [2] img02.png")
		s.press("esc")
		requireContains(t, s.footer(), "★1", "1/5")

		if got, want := s.marked(), []string{opts.Paths[1]}; !slices.Equal(got, want) {
			t.Fatalf("marked = %v, want %v", got, want)
		}

		s.press("/", "end", "ctrl+d")
		requireContains(t, s.footer(), "JUMP")
		s.press("esc")
		requireContains(t, s.footer(), "5/5")
	})
}

func TestRedrawReplacesTheImage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		opts := galleryOptions(2)
		opts.Keys = customKeys(map[string]map[string][]string{"global": {"redraw": {"ctrl+l"}}})
		s := newBubbleSession(t, opts)
		s.resize(80, 24)

		raw := s.step(tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
		requireContains(t, raw, "a=d,d=i,i=1,p=1", "a=p,i=1")
	})
}

var scrollIndicator = regexp.MustCompile(`(\d+)-(\d+)/(\d+)`)

type scrollRange struct {
	first int
	last  int
	total int
}

func footerScroll(t *testing.T, s *session) scrollRange {
	t.Helper()

	match := scrollIndicator.FindStringSubmatch(s.footer())
	if match == nil {
		t.Fatalf("no scroll indicator in footer %q", s.footer())
	}

	var r scrollRange

	if _, err := fmt.Sscanf(match[0], "%d-%d/%d", &r.first, &r.last, &r.total); err != nil {
		t.Fatalf("parse %q: %v", match[0], err)
	}

	return r
}

func normalizedRows(screen string) []string {
	var rows []string

	for line := range strings.SplitSeq(screen, "\n") {
		line = strings.NewReplacer("│", " ", "┌", " ", "┐", " ", "└", " ", "┘", " ").Replace(line)
		rows = append(rows, strings.Join(strings.Fields(line), " "))
	}

	return rows
}

func requireRow(t *testing.T, screen string, wants ...string) {
	t.Helper()

	rows := normalizedRows(screen)

	for _, want := range wants {
		if !slices.ContainsFunc(
			rows,
			func(row string) bool { return strings.Contains(row, want) },
		) {
			t.Fatalf("no row contains %q in:\n%s", want, screen)
		}
	}
}

func rowIndex(screen string, want string) int {
	return slices.IndexFunc(normalizedRows(screen), func(row string) bool {
		return strings.HasPrefix(row, want)
	})
}

func canvasTop(s *session) string {
	return normalizedRows(s.screen())[1]
}

func helpSession(t *testing.T, keys *config.KeysConfig, height int) *session {
	t.Helper()

	opts := galleryOptions(1)
	opts.Keys = keys
	s := newBubbleSession(t, opts)
	s.resize(100, height)
	s.press("?")

	return s
}

func TestHelpOverlayListsEveryScopeFromTheKeymap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		keys := customKeys(map[string]map[string][]string{
			"viewer":  {"first_image": {"g g"}, "zoom_in": {"Z"}},
			"overlay": {"close_overlay": {"esc", "x"}},
			"info":    {"copy_info": {"c"}},
			"picker":  {"accept": {"tab"}},
			"confirm": {"confirm": {"c"}},
		})
		s := helpSession(t, keys, 300)
		screen := s.screen()

		requireRow(t, screen,
			"Z Zoom in",
			"g g First image", //nolint:dupword // key sequence
			"esc / x Close active overlay",
			"tab Jump to selected match",
			"c Confirm pending action",
			"c Copy image info & EXIF summary",
			"ctrl+c Exit viewer",
			"mouse pointer: wheel zooms at cursor",
			"unbound (off)", "action names (off)", "scroll", "close",
		)
		requireContains(t, screen, "Zoom & Fit", "Panning", "Files & Clipboard", "Session")
		requireMissing(
			t,
			screen,
			"Pan to top edge",
			"Set zoom to 50%",
			"[keys.",
			"viewer.zoom_in",
			"—",
		)

		order := []string{"Viewer", "Overlay", "Help", "Info", "Picker", "Confirm", "Global"}
		previous := -1

		for _, scope := range order {
			index := rowIndex(screen, scope)
			if index <= previous {
				t.Fatalf("scope %q at row %d, want after row %d", scope, index, previous)
			}

			previous = index
		}
	})
}

func TestHelpOverlayTogglesUnboundActions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := helpSession(t, nil, 300)
		requireMissing(t, s.screen(), "Pan to top edge", "Set zoom to 50%")

		s.press("u")
		requireRow(t, s.screen(), "— Pan to top edge", "— Set zoom to 50%", "unbound (on)")

		s.press("u")
		requireMissing(t, s.screen(), "Pan to top edge", "Set zoom to 50%")
		requireContains(t, s.screen(), "unbound (off)")
	})

	synctest.Test(t, func(t *testing.T) {
		keys := customKeys(map[string]map[string][]string{
			"help": {"show_unbound": {"s"}, "hide_unbound": {"h"}},
		})
		s := helpSession(t, keys, 300)

		s.press("s", "s")
		requireRow(t, s.screen(), "— Pan to top edge")

		s.press("h", "h")
		requireMissing(t, s.screen(), "Pan to top edge")

		s.press("s")
		requireRow(t, s.screen(), "— Pan to top edge")
	})

	synctest.Test(t, func(t *testing.T) {
		keys := customKeys(map[string]map[string][]string{
			"help": {"toggle_unbound": {}},
		})
		s := helpSession(t, keys, 300)

		requireMissing(t, s.screen(), "unbound (", "Pan to top edge")
		requireContains(t, s.screen(), "action names (off)")
	})
}

func TestHelpOverlayTogglesActionNames(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := helpSession(t, nil, 300)
		requireMissing(t, s.screen(), "viewer.zoom_in", "picker.accept", "confirm.confirm")

		s.press("a")
		requireRow(t, s.screen(),
			"Viewer [keys.viewer]",
			"Global [keys.global]",
			"+ / = / z Zoom in viewer.zoom_in",
			"enter Jump to selected match picker.accept",
			"y / Y Confirm pending action confirm.confirm",
			"O Open in external viewer and quit viewer.open_external_quit",
			"action names (on)",
		)

		s.press("u")
		requireRow(t, s.screen(), "— Pan to top edge viewer.pan_edge_top")

		s.press("a")
		requireMissing(t, s.screen(), "viewer.zoom_in", "[keys.", "viewer.pan_edge_top")
		requireRow(t, s.screen(), "— Pan to top edge")
	})
}

func TestHelpOverlayJumpsBetweenScopes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		keys := customKeys(map[string]map[string][]string{
			"help": {"next_scope": {"n"}, "prev_scope": {"p"}},
		})
		s := helpSession(t, keys, 20)
		requireContains(t, canvasTop(s), "unbound (off)")

		s.press("n")
		requireContains(t, canvasTop(s), "Viewer")
		viewerScroll := footerScroll(t, s).first

		s.press("n")
		requireContains(t, canvasTop(s), "Overlay")
		overlayScroll := footerScroll(t, s).first

		s.press("n")
		requireContains(t, canvasTop(s), "Help")
		helpScroll := footerScroll(t, s).first

		if viewerScroll >= overlayScroll || overlayScroll >= helpScroll {
			t.Fatalf(
				"scroll offsets %d, %d, %d are not increasing",
				viewerScroll,
				overlayScroll,
				helpScroll,
			)
		}

		s.press("p")
		requireContains(t, canvasTop(s), "Overlay")

		s.press("p", "p", "p")
		requireContains(t, canvasTop(s), "Viewer")
		requireContains(t, s.footer(), fmt.Sprintf("%d-", viewerScroll))

		for range 12 {
			s.press("n")
		}

		if r := footerScroll(t, s); r.last != r.total {
			t.Fatalf("last scope jump ended at %+v, want the bottom", r)
		}

		s.press("p")
		requireMissing(t, canvasTop(s), "unbound")
	})
}

func TestHelpOverlayScrollsAndClamps(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := helpSession(t, nil, 10)
		page := footerScroll(t, s)

		if page.first != 1 || page.total <= page.last {
			t.Fatalf("initial range = %+v, want a scrollable help starting at 1", page)
		}

		rows := page.last

		requireContains(t, s.screen(), "unbound (off)")

		s.press("k")

		if got := footerScroll(t, s).first; got != 1 {
			t.Fatalf("k at top moved to %d", got)
		}

		s.press("j")

		if got := footerScroll(t, s).first; got != 2 {
			t.Fatalf("j scrolled to %d, want 2", got)
		}

		requireMissing(t, s.screen(), "unbound (off)")

		s.press("pgdown")

		if got := footerScroll(t, s).first; got != 2+rows {
			t.Fatalf("pgdown scrolled to %d, want %d", got, 2+rows)
		}

		s.press("pgup")

		if got := footerScroll(t, s).first; got != 2 {
			t.Fatalf("pgup scrolled to %d, want 2", got)
		}

		s.press("G")
		requireRow(t, s.screen(), "ctrl+c Exit viewer")
		bottom := footerScroll(t, s)

		if bottom.last != bottom.total {
			t.Fatalf("G ended at %+v, want the last line", bottom)
		}

		s.press("G", "pgdown", "j")

		if got := footerScroll(t, s); got != bottom {
			t.Fatalf("scrolling past the bottom moved to %+v, want %+v", got, bottom)
		}

		s.press("g")
		requireContains(t, s.screen(), "unbound (off)")

		s.press("pgup", "k")

		if got := footerScroll(t, s).first; got != 1 {
			t.Fatalf("scrolling past the top moved to %d", got)
		}
	})
}

func TestHelpOverlayClampsAfterContentOrSizeChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := helpSession(t, nil, 10)

		s.press("u", "G")
		full := footerScroll(t, s)

		s.press("u")
		requireMissing(t, s.screen(), "Pan to top edge")
		requireRow(t, s.screen(), "ctrl+c Exit viewer")

		if got := footerScroll(t, s); got.last != got.total || got.total >= full.total {
			t.Fatalf("hiding unbound actions left %+v, want the new bottom below %+v", got, full)
		}

		s.press("a", "G")
		withNames := footerScroll(t, s)
		s.resize(100, 40)

		if got := footerScroll(t, s); got.last != withNames.total {
			t.Fatalf("growing the window left %+v, want the last line visible", got)
		}

		requireRow(t, s.screen(), "ctrl+c Exit viewer global.quit")
	})
}

func exifOptions(keys *config.KeysConfig) tui.Options {
	meta := media.EXIF{
		Orientation: 1, Make: "Acme", Model: "Acme X1", Lens: "50mm f/1.8",
		DateTime: "2024-01-02 03:04:05", Exposure: "1/250s", FNumber: "f/1.8",
		ISO: 200, FocalLength: "50mm",
	}

	return tui.Options{
		Paths: []string{"/photos/a.png", "/photos/b.png"},
		Loader: func(_ context.Context, path string) (*media.Image, error) {
			return &media.Image{
				Path: path, Width: 200, Height: 200, Format: "PNG", EXIF: meta,
				PNGBytes: []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a},
			}, nil
		},
		Keys: keys,
	}
}

func cardWidth(t *testing.T, s *session) int {
	t.Helper()

	for _, line := range strings.Split(s.screen(), "\n")[1:] {
		start, end := strings.Index(line, "┌"), strings.Index(line, "┐")
		if start >= 0 && end > start {
			return len([]rune(line[start : end+len("┐")]))
		}
	}

	t.Fatalf("no card in:\n%s", s.screen())

	return 0
}

func TestInfoOverlayScrollsWithAStableCard(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newBubbleSession(t, exifOptions(nil))
		s.resize(80, 10)

		s.press("i")
		requireContains(t, s.screen(), "Image Info", "File")
		requireMissing(t, s.screen(), "Orientation")

		top := footerScroll(t, s)
		width := cardWidth(t, s)

		if top.first != 1 || top.total <= top.last {
			t.Fatalf("initial range = %+v, want a scrollable card starting at 1", top)
		}

		s.press("j")
		requireMissing(t, s.screen(), "Image Info")

		if got := footerScroll(t, s); got.first != 2 || got.last != top.last+1 {
			t.Fatalf("j range = %+v, want one line further than %+v", got, top)
		}

		s.press("k", "k")

		if got := footerScroll(t, s); got != top {
			t.Fatalf("k past the top moved to %+v, want %+v", got, top)
		}

		s.press("G")
		requireContains(t, s.screen(), "Orientation")

		bottom := footerScroll(t, s)
		if bottom.last != bottom.total {
			t.Fatalf("G ended at %+v, want the last line", bottom)
		}

		s.press("j", "pgdown")

		if got := footerScroll(t, s); got != bottom {
			t.Fatalf("scrolling past the bottom moved to %+v, want %+v", got, bottom)
		}

		if got := cardWidth(t, s); got != width {
			t.Fatalf("card width changed from %d to %d while scrolling", width, got)
		}

		s.press("pgup")

		if got := footerScroll(t, s).first; got != bottom.first-(top.last-top.first+1) {
			t.Fatalf("pgup moved to line %d", got)
		}

		s.press("g")
		requireContains(t, s.screen(), "Image Info")
	})

	synctest.Test(t, func(t *testing.T) {
		s := newBubbleSession(t, exifOptions(nil))
		s.resize(80, 40)

		s.press("i")
		requireContains(t, s.screen(), "Image Info", "Orientation")
		requireMissing(t, s.footer(), "1-")
	})
}

func TestInfoOverlayActionsKeepTheCardOpen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		keys := customKeys(map[string]map[string][]string{
			"info": {
				"copy_info": {"c"}, "copy_path": {"y"},
				"next_image": {"]"}, "prev_image": {"["},
			},
		})
		s := newBubbleSession(t, exifOptions(keys))
		s.resize(80, 10)

		s.press("i")
		requireContains(t, s.screen(), "/photos/a.png")

		s.press("c")
		requireContains(t, s.footer(), "copied info", "INFO")
		requireContains(t, s.screen(), "Image Info")

		s.press("y")
		requireContains(t, s.footer(), "copied path", "INFO")

		s.press("]")
		requireContains(t, s.footer(), "INFO")
		requireContains(t, s.screen(), "Image Info", "/photos/b.png")
		requireMissing(t, s.screen(), "/photos/a.png")

		s.press("[")
		requireContains(t, s.footer(), "INFO")
		requireContains(t, s.screen(), "/photos/a.png")
	})
}
