package tui

import (
	"errors"
	"image"
	"path/filepath"
	"slices"

	tea "charm.land/bubbletea/v2"

	"github.com/zigai/kiv/internal/keymap"
	"github.com/zigai/kiv/internal/media"
)

func (v *viewer) openImageMenu(anchorX int) tea.Cmd {
	if len(v.paths) == 0 {
		return nil
	}

	v.menu.openImages(v.paths, v.index, anchorX, v.homeDir)

	return v.showMenu()
}

func (v *viewer) toggleImageMenu(anchorX int) tea.Cmd {
	if v.overlay == overlayMenu && v.menu.mode == menuModeImages {
		return v.closeOverlay()
	}

	return v.openImageMenu(anchorX)
}

func (v *viewer) toggleDirMenu(dir string, anchorX int) tea.Cmd {
	if v.overlay == overlayMenu && v.menu.mode == menuModeDirectory && v.menu.dir == dir {
		return v.closeOverlay()
	}

	return v.openDirMenu(dir, anchorX)
}

func (v *viewer) openDirMenu(dir string, anchorX int) tea.Cmd {
	listing, err := v.listDir(v.ctx, dir, v.discover)
	if err != nil {
		return v.setStatus("cannot open folder: " + err.Error())
	}

	subdirs := make([]menuDirItem, len(listing.Subdirs))
	for i, subdir := range listing.Subdirs {
		subdirs[i] = menuDirItem{name: subdir.Name, path: subdir.Path, hidden: subdir.Hidden}
	}

	v.menu.openDirectory(
		listing.Dir,
		listing.Parent,
		subdirs,
		listing.Images,
		anchorX,
		v.homeDir,
	)

	return v.showMenu()
}

func (v *viewer) showMenu() tea.Cmd {
	if v.overlay == overlayMenu {
		return v.schedulePaint()
	}

	return v.openOverlay(overlayMenu)
}

func (v *viewer) menuChanged(before image.Rectangle) tea.Cmd {
	v.ensureMenuLayout()

	if v.menu.lastRect == before {
		return nil
	}

	return v.schedulePaint()
}

func (v *viewer) insertMenuText(text string) tea.Cmd {
	v.ensureMenuLayout()
	before := v.menu.lastRect
	v.menu.insertText(text)

	return v.menuChanged(before)
}

func (v *viewer) scrollMenu(delta int) tea.Cmd {
	v.ensureMenuLayout()
	before := v.menu.lastRect
	v.menu.scrollBy(delta)

	return v.menuChanged(before)
}

func (v *viewer) acceptMenuEntry(entry menuEntry) tea.Cmd {
	switch entry.kind {
	case menuEntryImage:
		if v.menu.mode == menuModeImages {
			closed := v.closeOverlay()

			return tea.Batch(closed, v.jumpTo(entry.galleryIndex))
		}

		return v.switchDirectory(v.menu.dir, entry.path)
	case menuEntryOpenDir:
		return v.switchDirectory(entry.path, "")
	case menuEntryParent, menuEntryDir:
		return v.openDirMenu(entry.path, v.menu.anchorX)
	}

	return nil
}

func (v *viewer) switchDirectory(dir string, targetPath string) tea.Cmd {
	images, err := v.directoryImages(dir)

	switch {
	case errors.Is(err, media.ErrNoImages) || (err == nil && len(images) == 0):
		return v.setStatus("no images in " + filepath.Base(dir))
	case err != nil:
		return v.setStatus("cannot open folder: " + err.Error())
	}

	index := max(slices.Index(images, targetPath), 0)

	v.paths = images
	v.index = index
	v.prevIndex = -1
	v.anchorIndex = defaultAnchorIndex(index, len(images))
	v.anchorSet = false

	closed := v.closeOverlay()

	return tea.Batch(closed, v.showCurrent(nil))
}

func (v *viewer) directoryImages(dir string) ([]string, error) {
	if v.discover.Recursive {
		images, _, err := media.Discover(v.ctx, []string{dir}, v.discover)
		if err != nil {
			return nil, err //nolint:wrapcheck // Shown to the user as is.
		}

		return images, nil
	}

	listing, err := v.listDir(v.ctx, dir, v.discover)
	if err != nil {
		return nil, err
	}

	return listing.Images, nil
}

//nolint:exhaustive // dispatchPicker routes only picker actions here.
func (v *viewer) dispatchMenu(action keymap.Action) tea.Cmd {
	v.ensureMenuLayout()
	before := v.menu.lastRect

	switch action {
	case keymap.ActionPickerAccept:
		if entry, ok := v.menu.selected(); ok {
			return v.acceptMenuEntry(entry)
		}

		return nil
	case keymap.ActionPickerAcceptKeepOpen:
		return v.acceptMenuEntryKeepOpen()
	case keymap.ActionPickerCancel:
		return v.closeOverlay()
	case keymap.ActionPickerCancelIfEmpty:
		if v.menu.query == "" {
			return v.closeOverlay()
		}

		return nil
	case keymap.ActionPickerToggleMark:
		if entry, ok := v.menu.selected(); ok && entry.kind == menuEntryImage {
			return v.toggleMarkOf(entry.path)
		}

		return nil
	case keymap.ActionPickerEraseChar:
		if v.menu.query == "" {
			return v.menuParent()
		}

		v.menu.eraseRune()
	case keymap.ActionPickerEraseWord:
		v.menu.eraseWord()
	case keymap.ActionPickerClearQuery:
		v.menu.setQuery("")
	default:
		v.moveMenu(action)
	}

	return v.menuChanged(before)
}

func (v *viewer) acceptMenuEntryKeepOpen() tea.Cmd {
	entry, ok := v.menu.selected()
	if !ok {
		return nil
	}

	if entry.kind == menuEntryImage && v.menu.mode == menuModeImages {
		return v.jumpTo(entry.galleryIndex)
	}

	return v.acceptMenuEntry(entry)
}

func (v *viewer) menuParent() tea.Cmd {
	if v.menu.mode != menuModeDirectory || v.menu.parent == "" {
		return nil
	}

	return v.openDirMenu(v.menu.parent, v.menu.anchorX)
}

//nolint:exhaustive // dispatchMenu routes only picker movement actions here.
func (v *viewer) moveMenu(action keymap.Action) {
	page := v.menu.visibleRows()

	switch action {
	case keymap.ActionPickerMoveUp:
		v.menu.move(-1)
	case keymap.ActionPickerMoveDown:
		v.menu.move(1)
	case keymap.ActionPickerPageUp:
		v.menu.move(-page)
	case keymap.ActionPickerPageDown:
		v.menu.move(page)
	case keymap.ActionPickerHalfPageUp:
		v.menu.move(-max(page/2, 1))
	case keymap.ActionPickerHalfPageDown:
		v.menu.move(max(page/2, 1))
	case keymap.ActionPickerMoveTop:
		v.menu.move(-len(v.menu.filtered))
	case keymap.ActionPickerMoveBottom:
		v.menu.move(len(v.menu.filtered))
	case keymap.ActionPickerMoveUpWrap:
		v.menu.wrap(-1)
	case keymap.ActionPickerMoveDownWrap:
		v.menu.wrap(1)
	}
}
