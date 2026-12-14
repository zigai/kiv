# kiv

[![tests](https://img.shields.io/github/actions/workflow/status/zigai/kiv/test.yml?branch=master&label=tests&labelColor=30363d)](https://github.com/zigai/kiv/actions/workflows/test.yml)
[![release](https://img.shields.io/github/v/release/zigai/kiv?label=release&color=blue&logo=github&labelColor=30363d)](https://github.com/zigai/kiv/releases/latest)
[![go](https://img.shields.io/github/go-mod/go-version/zigai/kiv?label=&logo=go&logoColor=white&labelColor=30363d)](go.mod)
[![license](https://img.shields.io/github/license/zigai/kiv?label=license&labelColor=30363d)](LICENSE)

`kiv` is a terminal image viewer for the Kitty graphics protocol, with 24-bit half-block fallback.

- **Inspect and transform:** Zoom at the cursor, pan, rotate, flip, and view EXIF metadata over the image.
- **Compare revisions:** Lock the viewport to flip between two images at the same zoom and position.
- **Browse and watch:** Step through directories with fuzzy jump, play animations, and reload on file changes.
- **Pipe in and out:** Read images from stdin, or mark selections and print their paths on exit with `-o`.

![kiv terminal demo showing kiv --help, Kitty graphics viewing, zooming, panning, floating image info, rotation, gallery browsing, fuzzy jump, animated GIF playback, and marking](assets/demo.avif)

## Installation

```sh
go install github.com/zigai/kiv@latest
```

Requires Go 1.27 or newer.

## Usage

Open a single image or browse a directory:

```sh
kiv photo.png
kiv ./screenshots
```

View an image from standard input:

```sh
cat photo.png | kiv -
```

Mark images interactively with `s` and pass the selected paths to another command on exit:

```sh
kiv -o ./photos | xargs -r -d '\n' mv -t ./picks/
```

Reload an image automatically whenever the file changes on disk:

```sh
kiv -w render.png
```

### Controls

Press `?` inside the viewer for the scrollable keybinding overlay: `u` toggles unbound actions and `a` toggles config action names. Every key, including `Esc`, `Ctrl+C`, and the picker and confirmation keys, is rebindable.

| Key                            | Action                                                       |
| ------------------------------ | ------------------------------------------------------------ |
| Mouse wheel, `+` / `-`         | Zoom (wheel zooms at cursor)                                 |
| Drag, arrow keys, `h j k l`    | Pan (hold `Shift` or `H J K L` to fine pan)                  |
| `0` / `f`, `w` / `e`, `1`      | Fit window; fit width or height; 1:1 native                  |
| `[` / `]` or `p` / `n`         | Previous or next image                                       |
| `/`                            | Fuzzy jump picker                                            |
| `r` / `R`, `x` / `X`           | Rotate right or left; flip horizontal or vertical            |
| `t`, `Tab`                     | Cycle background; toggle borderless                          |
| `a`, `,` / `.`                 | Play or pause animation; step frame                          |
| `m`, `Space` / `b`             | Set compare anchor; toggle comparison                        |
| `s` / `*`                      | Mark or unmark image for `-o`                                |
| `i`, `y` / `Y`, `o` / `O`, `d` | Info and EXIF; copy path or image; open / open & quit; trash |
| `W`, `Ctrl+r`, `q` / `Esc`     | Watch file; reload; quit or close overlay                    |

### Formats

- **Built-in:** PNG, JPEG, GIF, WebP, BMP, TIFF, and ICO.
- **Via external tools:** SVG (`rsvg-convert` or `magick`), and AVIF, HEIC, HEIF, and animated WebP (`magick` or `ffmpeg`).

## Commands

```text
$ kiv --help
Interactive terminal image viewer for the Kitty graphics protocol.

Opens a full-screen viewer on the terminal for the given images and directories.
Terminals without Kitty graphics support get half-block rendering automatically.

Pass - or pipe image data to view an image from standard input. With -o, the
marked image paths are printed to standard output as plain text on exit, so they
can be piped while the viewer stays on the terminal.

Usage:
  kiv [flags] <image-or-dir>...

Viewer:
  -w, --watch                            Reload image when file changes
  -o, --output                           Print marked paths to stdout on exit
      --borderless                       Hide border and footer on startup
      --resize-popup                     Resize tmux popup to match each image (default: true)
      --native                           Start at 1:1 native pixel zoom
  -c, --compare                          Start with before/after compare armed
      --bg <dark|light|checker>          Set background (default: dark)
      --protocol <auto|kitty|halfblock>  Set graphics protocol (default: auto)

Gallery:
  -r, --recursive                        Discover images in subdirectories
  -s, --sort <name|mtime|size|none>      Sort discovered images (default: name)
      --reverse                          Reverse discovered sort order
  -i, --index <n>                        Start at image index (>= 0)
      --no-gallery                       Disable sibling image discovery

Config:
      --config <path>                    Load extra config file
      --no-config                        Ignore config files on disk
      --init-config                      Write default config file
      --list-keys                        List all keybinding actions and active keys

Actions:
      --fit-size <cols>x<rows>           Print popup dimensions for terminal
      --thumb <px>                       Print '<w> <h> <base64-png>' (>= 1)
      --completion <bash|zsh|fish>       Print shell completion script
  -V, --version                          Print version
      --help                             Show help
```

## Configuration

`kiv` reads `~/.config/kiv/config.toml`, `KIV_*` environment variables, and CLI flags in that order. Pass `--config <path>` to layer another file on top, or `--no-config` to ignore files on disk. Run `kiv --init-config` to write a starter file with every setting and keybinding.

Settings sit in the `[viewer]`, `[gallery]`, `[actions]`, `[theme]`, and scoped `[keys.<scope>]` tables: `[keys.global]`, `[keys.viewer]`, `[keys.overlay]`, `[keys.help]`, `[keys.info]`, `[keys.picker]`, and `[keys.confirm]`. Environment variables join the table and key with an underscore for non-keybinding settings, such as `KIV_VIEWER_BORDERLESS=true`.

```toml
[viewer]
bg = "dark"
borderless = false
zoom_step = 1.1

[gallery]
sort = "name"

[actions]
confirm_trash = true

[theme]
accent = "#e5e5e5"

[keys.global]
quit = ["ctrl+x"]

[keys.viewer]
quit = ["q"]
first_image = ["g g", "home"]
trash = []

[keys.overlay]
close_overlay = ["ctrl+g"]
```

Setting an action to `[]` unbinds it, and a space separates the keys of a sequence such as `g g`. Run `kiv --list-keys` to print every action with its active keys, or `kiv --init-config` to write them all to a file.

## License

[MIT](LICENSE)
