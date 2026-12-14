package tui

import (
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/zigai/kiv/internal/kitty"
)

type animTickMsg struct{ seq uint64 }

func (v *viewer) restartAnimation(play bool) tea.Cmd {
	v.animFrame = 0
	v.animLoops = 0
	v.animPlaying = v.animated() && play

	return tea.Batch(v.showFrame(), v.scheduleFrame())
}

func (v *viewer) animated() bool {
	return v.active != nil && v.active.IsAnimated()
}

// scheduleFrame replaces any pending tick, so calling it also pauses the timer
// when playback is off or an overlay covers the image. The timer of a frame that
// is still being rendered starts once handleFrameUploaded receives it.
func (v *viewer) scheduleFrame() tea.Cmd {
	v.animSeq++

	if !v.animPlaying || !v.animated() || v.overlay != overlayNone || !v.frameReady() {
		return nil
	}

	seq := v.animSeq
	tick := tea.Tick(v.active.Frames[v.animFrame].Delay, func(time.Time) tea.Msg {
		return animTickMsg{seq: seq}
	})

	return tea.Batch(tick, v.prepareNextFrame())
}

func (v *viewer) prepareNextFrame() tea.Cmd {
	key, ok := v.nextFrameKey()
	lastPlay := v.active.LoopCount > 0 && v.animLoops+1 >= v.active.LoopCount

	if !ok || v.protocol == kitty.ProtocolHalfblock || (key.frame == 0 && lastPlay) {
		return nil
	}

	if _, uploaded := v.uploads[key]; uploaded {
		return nil
	}

	return v.startFrameUpload(key)
}

func (v *viewer) nextFrameKey() (uploadKey, bool) {
	key := v.currentUploadKey()
	if !v.animated() {
		return key, false
	}

	key.frame = (key.frame + 1) % len(v.active.Frames)

	return key, true
}

func (v *viewer) handleAnimTick(msg animTickMsg) tea.Cmd {
	if msg.seq != v.animSeq || !v.animated() {
		return nil
	}

	next := v.animFrame + 1

	if next >= len(v.active.Frames) {
		v.animLoops++

		if v.active.LoopCount > 0 && v.animLoops >= v.active.LoopCount {
			v.animPlaying = false

			return nil
		}

		next = 0
	}

	v.animFrame = next

	return tea.Batch(v.showFrame(), v.scheduleFrame())
}

func (v *viewer) togglePlayback() tea.Cmd {
	if v.animPlaying {
		return v.pause()
	}

	return v.play()
}

func (v *viewer) play() tea.Cmd {
	if !v.animated() || v.animPlaying {
		return nil
	}

	status := v.setStatus("playing")

	if v.active.LoopCount > 0 && v.animLoops >= v.active.LoopCount {
		return tea.Batch(v.restartAnimation(true), status)
	}

	v.animPlaying = true

	return tea.Batch(v.scheduleFrame(), status)
}

func (v *viewer) pause() tea.Cmd {
	if !v.animated() || !v.animPlaying {
		return nil
	}

	v.animPlaying = false

	return tea.Batch(v.scheduleFrame(), v.setStatus("paused"))
}

func (v *viewer) restartPlayback() tea.Cmd {
	if !v.animated() {
		return nil
	}

	return tea.Batch(v.restartAnimation(true), v.setStatus("playing"))
}

func (v *viewer) stepFrame(delta int) tea.Cmd {
	if !v.animated() {
		return nil
	}

	count := len(v.active.Frames)

	return v.seekFrame((v.animFrame + delta + count) % count)
}

func (v *viewer) seekLastFrame() tea.Cmd {
	if !v.animated() {
		return nil
	}

	return v.seekFrame(len(v.active.Frames) - 1)
}

func (v *viewer) seekFrame(index int) tea.Cmd {
	if !v.animated() {
		return nil
	}

	v.animPlaying = false
	v.animFrame = index

	return tea.Batch(v.scheduleFrame(), v.showFrame())
}

func (v *viewer) frameLabel() string {
	if !v.animated() {
		return ""
	}

	icon := "⏸"
	if v.animPlaying {
		icon = "▶"
	}

	return fmt.Sprintf("%s %d/%d", icon, v.animFrame+1, len(v.active.Frames))
}
