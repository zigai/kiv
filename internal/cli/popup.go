package cli

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

const (
	tmuxPopupTimeout = 500 * time.Millisecond
	popupQueryFields = 3
	tmuxPopupFormat  = "#{pane_modal_flag} " +
		"#{window_width}x#{window_height}:#{window_cell_width}x#{window_cell_height} " +
		"#{pane_width}x#{pane_height}"
)

type tmuxCommandFunc func(ctx context.Context, args ...string) ([]byte, error)

type tmuxPopupState struct {
	windowSpec string
	width      int
	height     int
}

type tmuxPopupResizer struct {
	paneID     string
	zoomHeight int
	run        tmuxCommandFunc
}

func runTmuxCommand(ctx context.Context, args ...string) ([]byte, error) {
	out, err := exec.CommandContext(ctx, "tmux", args...).Output()
	if err != nil {
		return nil, fmt.Errorf("run tmux: %w", err)
	}

	return out, nil
}

func newTmuxPopupResizer(
	paneID string,
	zoomHeight int,
	run tmuxCommandFunc,
) func(ctx context.Context, imgW int, imgH int, zoom float64, borderless bool) {
	if paneID == "" {
		return nil
	}

	if run == nil {
		run = runTmuxCommand
	}

	r := tmuxPopupResizer{paneID: paneID, zoomHeight: zoomHeight, run: run}

	return r.resize
}

func (r tmuxPopupResizer) resize(
	ctx context.Context,
	imgW int,
	imgH int,
	zoom float64,
	borderless bool,
) {
	if imgW <= 0 || imgH <= 0 || ctx.Err() != nil {
		return
	}

	state, ok := r.query(ctx)
	if !ok || ctx.Err() != nil {
		return
	}

	chromeCols, chromeRows := popupChromeCols, popupChromeRows
	if borderless {
		chromeCols, chromeRows = 0, 0
	}

	wantW, wantH, err := fitPopupSize(
		state.windowSpec,
		imgW,
		imgH,
		zoom,
		r.zoomHeight,
		chromeCols,
		chromeRows,
	)
	if err != nil || (wantW == state.width && wantH == state.height) || ctx.Err() != nil {
		return
	}

	r.apply(ctx, wantW, wantH)
}

func (r tmuxPopupResizer) query(ctx context.Context) (tmuxPopupState, bool) {
	queryCtx, cancel := context.WithTimeout(ctx, tmuxPopupTimeout)
	defer cancel()

	out, err := r.run(queryCtx, "display-message", "-p", "-t", r.paneID, tmuxPopupFormat)
	if err != nil {
		return tmuxPopupState{}, false
	}

	fields := strings.Fields(string(out))
	if len(fields) < popupQueryFields || fields[0] != "1" {
		return tmuxPopupState{}, false
	}

	curW, curH, err := parsePair(fields[2])
	if err != nil {
		return tmuxPopupState{}, false
	}

	return tmuxPopupState{
		windowSpec: fields[1],
		width:      curW,
		height:     curH,
	}, true
}

func (r tmuxPopupResizer) apply(ctx context.Context, width int, height int) {
	resizeCtx, cancel := context.WithTimeout(ctx, tmuxPopupTimeout)
	defer cancel()

	_, _ = r.run(
		resizeCtx,
		"resize-pane", "-t", r.paneID,
		"-x", strconv.Itoa(width),
		"-y", strconv.Itoa(height),
		";",
		"move-pane", "-t", r.paneID, "-P", "center",
	)
}
