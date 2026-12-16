# golem-plugin-manager

Interactive TUI for managing Golem plugins.

## Features

- View installed plugins and their status
- Install, update, and remove plugins
- Enable/disable plugins
- Filter and search plugins

## Usage

```bash
# Launch the plugin manager TUI
gol plugin-manager
```

## Key Bindings

| Key | Action |
|-----|--------|
| `i` | Install selected plugin |
| `u` | Update selected plugin |
| `x` | Remove selected plugin |
| `e` | Toggle enable/disable |
| `Enter` | Show plugin details |
| `r` | Refresh plugin list |
| `/` | Filter plugins |
| `Esc` | Back to plugin list from details view |
| `q` | Quit |

## Building

```bash
task build
```
