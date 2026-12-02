# kiv


Interactive terminal image viewer for the Kitty graphics protocol

## Installation

```sh
go install github.com/zigai/kiv@latest
```

### From source

```sh
git clone https://github.com/zigai/kiv.git
cd kiv
just install
```

## Usage

```sh
kiv --help
```

```sh
kiv --version
```

## Development

### Requirements

- Go 1.27.0
- [just](https://github.com/casey/just)
- [golangci-lint](https://golangci-lint.run/)

### Commands

```sh
just check
just test
just coverage
just lint
just build
```

```sh
just lockcheck
just lock
just format
just fix
just clean
```

## Project layout

```text
.
├── main.go
├── internal/
│   └── cli/
│       ├── root.go
│       └── root_test.go
├── go.mod
├── go.sum
├── Justfile
├── .golangci.yaml
├── .gitignore
└── README.md
```
