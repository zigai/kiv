package tui

import (
	"path/filepath"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/zigai/kiv/internal/sys"
)

const watchDebounce = 100 * time.Millisecond

type fileChangedMsg struct{ path string }

func (v *viewer) toggleWatch() tea.Cmd {
	if v.watching {
		return v.watchOff()
	}

	return v.watchOn()
}

func (v *viewer) watchOn() tea.Cmd {
	if v.watching {
		return nil
	}

	return tea.Batch(v.setStatus("watch on"), v.startWatching())
}

func (v *viewer) watchOff() tea.Cmd {
	if !v.watching {
		return nil
	}

	v.watching = false

	if err := v.watcher.SetTarget(""); err != nil {
		return v.setStatus("watch failed: " + err.Error())
	}

	return v.setStatus("watch off")
}

func (v *viewer) startWatching() tea.Cmd {
	if v.watcher == nil {
		watcher, err := sys.OpenWatcher(watchDebounce)
		if err != nil {
			return v.setStatus("watch failed: " + err.Error())
		}

		v.watcher = watcher
		v.ownsWatcher = true
	}

	v.watching = true

	return tea.Batch(v.retargetWatcher(), v.listenForChanges())
}

func (v *viewer) retargetWatcher() tea.Cmd {
	if !v.watching {
		return nil
	}

	target := v.currentPath()
	if target == StdinPath {
		target = ""
	}

	if err := v.watcher.SetTarget(target); err != nil {
		return v.setStatus("watch failed: " + err.Error())
	}

	return nil
}

func (v *viewer) listenForChanges() tea.Cmd {
	if v.listening {
		return nil
	}

	v.listening = true
	events := v.watcher.Events()

	return func() tea.Msg {
		path, ok := <-events
		if !ok {
			return nil
		}

		return fileChangedMsg{path: path}
	}
}

func (v *viewer) handleFileChanged(msg fileChangedMsg) tea.Cmd {
	v.listening = false
	listen := v.listenForChanges()

	// The watcher reports absolute paths, and the user may have navigated away
	// while the event was in transit.
	current, err := filepath.Abs(v.currentPath())
	if err != nil || !v.watching || msg.path != current {
		return listen
	}

	return tea.Batch(listen, v.reload())
}

func (v *viewer) closeWatcher() {
	if v.ownsWatcher {
		_ = v.watcher.Close() // nothing useful can be done about it on the way out
	}
}
