<div align="center">
  <img src="assets/readme-banner.png" alt="Elka" width="100%">
  <h1>Elka</h1>
  <p><strong>An encrypted SSH client that keeps everything on your machine.</strong></p>

  <p>
    <a href="README.md">English</a> ·
    <a href="README.ru.md">Русский</a>
  </p>

  <p>
    <a href="../../releases"><img alt="Releases" src="https://img.shields.io/badge/releases-GitHub-00648e?style=flat-square"></a>
    <img alt="macOS" src="https://img.shields.io/badge/macOS-Apple%20Silicon-08192F?style=flat-square&logo=apple&logoColor=white">
    <img alt="Windows" src="https://img.shields.io/badge/Windows-installer-08192F?style=flat-square&logo=windows&logoColor=4FC3F7">
    <img alt="Linux" src="https://img.shields.io/badge/Linux-AppImage-08192F?style=flat-square&logo=linux&logoColor=F4F7FA">
    <img alt="Go 1.25" src="https://img.shields.io/badge/Go-1.25-08192F?style=flat-square&logo=go&logoColor=00ADD8">
    <img alt="React 19" src="https://img.shields.io/badge/React-19-08192F?style=flat-square&logo=react&logoColor=61DAFB">
    <img alt="Wails v3" src="https://img.shields.io/badge/Wails-v3-1fb366?style=flat-square">
    <img alt="AGPL-3.0" src="https://img.shields.io/badge/license-AGPL--3.0-92A0A7?style=flat-square">
  </p>
</div>

> **Local vault. Native UI. No Electron.**
>
> Hosts, keys, credentials and groups live in an encrypted SQLite vault on your disk. Elka opens terminals, chains jump hosts, forwards ports and browses SFTP — all in one native window.

<p align="center">
  <img src="images/SplitScreen-ing.png" alt="Split screen" width="48%" align="middle"/>
  &nbsp;
  <img src="images/NewSession-ing.png" alt="New session" width="48%" align="middle"/>
</p>

## Highlights

| Monitoring and metrics | Encrypted vault | Terminals that fit |
| --- | --- | --- |
| A dedicated native monitoring window with deep server metrics, live and historical charts, per-disk latency, synchronized cursor, drag-to-zoom ranges, pause/resume and snapshots. | Hosts, keys and credentials in SQLite, sealed with AES-256-GCM and an Argon2id-derived key. | Up to eight resizable panes, tab groups and drag-and-drop layout. |

| Backup and sync | Files and forwarding | Make it yours |
| --- | --- | --- |
| Back up hosts, groups, keys and credentials over SSH/SFTP to `~/.elka-backups`, optionally encrypted. Restore on any PC with hash comparison, safety backups and 10-copy rotation. | Built-in SFTP browser plus local and remote port forwarding from the terminal tab. | Dark and light palettes, blue and green accents, custom accent colour, 25 UI fonts, terminal font and cursor. |

## Monitoring and metrics

Every SSH session can open a dedicated native monitoring window. It collects metrics directly from `/proc` and standard system utilities over a separate SSH connection, so monitoring stays independent from the terminal. The window covers **Overview, Details, Services and logs, Tools, Thresholds, Containers and System** — all in one place.

**What is measured**

- CPU usage: total and per core, IOWait, system, softirq and steal time.
- Load average (1/5/15 min), running/total processes, uptime.
- RAM and swap, cached/buffers/slab/page tables, dirty and writeback memory.
- Filesystem usage and inode usage per mount point.
- Disk I/O per device: `await`, `r_await`, `w_await`, `%util`, queue depth, read/write IOPS and throughput.
- Network interfaces: receive/transmit rates, errors and drops; TCP connections, established sessions, retransmits, listen overflows and drops.
- PSI pressure (CPU, memory, I/O), entropy, zombie and D-state processes.
- Active users, listening ports, systemd timers, cron jobs and system processes.
- Docker/Podman containers, Compose projects, Swarm services, nodes and stacks.
- Service logs and built-in diagnostics: `tcpdump`, `tail` and `grep`.

**Charts and navigation**

- Overview dashboard with historical charts for CPU, memory/swap, load average, IOWait, network, disk await, disk throughput, disk IOPS, disk queue, PSI, CPU system/softirq/steal, TCP retransmits/overflows and memory dirty/writeback.
- A separate history chart for every disk device with `await`, `r_await` and `w_await`, plus a table with all disks and their latency, utilization, queue, IOPS and throughput.
- Range presets 1/5/10/15/30 minutes and 1/2/4 hours, plus custom range up to 1440 minutes. Sampling interval 1/2/5/10/30/60 seconds, plus custom interval up to 3600 seconds.
- Synchronized cursor: hover over any chart to see the same moment on every other chart.
- Drag-to-zoom: select a time range directly on a chart to open it, with a reset back to the live window.
- Configurable warning and critical thresholds per metric, with threshold lines on charts.
- Pause and resume metrics collection while keeping the SSH connection open. During pause the chart window is frozen and history remains visible; after resuming, charts show a gap instead of connecting unrelated periods.
- Snapshots in JSON, text and HTML: save the full buffer or the selected chart range, optionally include general processes, per-core processes and active server users. HTML snapshots contain all overview charts, including per-disk charts.

## What it does

- **Encrypted storage.** Hosts, groups, keys and credentials are stored in SQLite and encrypted with AES-256-GCM; the key is derived from your password with Argon2id.
- **Connections.** Plain SSH, jump-host chains, and local or remote port forwarding.
- **Quick connect.** Open a terminal to any address without saving a host, optionally through a saved jump host.
- **Terminal.** xterm.js, up to eight panes with adjustable sizes, tab groups, and layouts restored when you switch sections.
- **Files.** An SFTP browser built into the terminal tab.
- **Host backups and sync.** Create timestamped backups on any SSH server in `~/.elka-backups`, with or without passwords and private keys. Backups can be encrypted with a separate password even without secrets. Restore on another PC with SHA-256 comparison, mandatory pre-restore safety backups, retention of the 10 latest copies and deletion from the app.
- **Server monitoring.** Native monitoring window with deep `/proc` metrics, live and historical charts, per-disk latency, synchronized cursor, drag-to-zoom, configurable thresholds, process/system/container views and snapshots — see [Monitoring and metrics](#monitoring-and-metrics).
- **Snapshots.** Save the full buffer or the selected chart range as JSON, text and HTML reports, optionally including processes, per-core processes and active server users.
- **Import and export.** Tabby format, including profile metadata.
- **Appearance.** Dark and light palettes, blue and green accents, a custom accent colour, separate interface and terminal fonts, and a terminal cursor style.
- **Two languages.** English and Russian.
- **Updates.** Startup notification when a new GitHub release is available, with download/install and a setting to disable notifications.
- **Portable vault.** The folder that holds the database can be moved or switched from Settings and the app restarts cleanly on the selected vault.

<p align="center">
  <img src="images/Demo-Elka.gif" alt="Elka demo" width="100%"/>
</p>

## Where it comes from

Elka grew out of [Terminator](https://github.com/terminator-ssh/terminator-desktop), an open-source SSH client that was itself inspired by Termius. Its architecture is the starting point: Wails v3, a Go backend, encrypted SQLite and Velopack for installers.

What Elka adds:

- splitting the terminal into panes and draggable tab groups;
- Tabby host import and export;
- appearance settings: palettes, accent colour, twenty-five fonts, terminal font and cursor;
- its own SFTP browser and port forwarding;
- its own name, icon and update system.

## Install

1. Open the [Releases](../../releases) page.
2. Download the installer for your platform:
   - **macOS** — `.pkg` (Apple Silicon);
   - **Windows** — `.exe` setup or portable `.zip`;
   - **Linux** — `.AppImage`, `.deb` (Debian/Ubuntu) or `.pkg.tar.zst` (Arch).
3. Install and launch the app.

The macOS build is ad-hoc signed. If macOS blocks the first launch, right-click the app and choose **Open**.

## Build

Requirements: Go 1.25+, Node.js 24+, pnpm, and the [Wails v3 CLI](https://v3.wails.io/getting-started/installation/).

```sh
wails3 dev              # development
wails3 task package     # production build for the current platform
```

macOS can be built in Docker without installing dependencies locally:

```sh
./build-macos-in-docker.sh --arch arm64 --format dmg
```

Use `amd64` for Intel. Without the `--format` flag only the `.app` is produced.

Debug with delve:

```sh
dlv debug --headless --listen=:2345 ./backend/cmd/elka-desktop -- dev
```

## Architecture

- **Wails v3** shell with a native webview window
- **Go** backend for SSH, SFTP, storage, settings and updates
- **React 19 + TypeScript + Vite** front end
- **xterm.js** terminals
- **SQLite** with AES-256-GCM encryption and Argon2id key derivation
- **Velopack (`vpk`)** installers; GitHub Actions builds and publishes releases from a tag

## Where the data lives

Settings and the database live in `~/Library/Application Support/Elka` on macOS, `%AppData%\Elka` on Windows, and `~/.config/Elka` on Linux.

## Project map

A module-by-module guide to where the interface, connections and storage are implemented: [PROJECT_MAP_RU.md](PROJECT_MAP_RU.md).

## Development checks

```sh
go test ./backend/internal/services/... ./backend/cmd/elka-desktop/...
go vet ./backend/internal/services/...
cd frontend && pnpm run build
```

## License

AGPL-3.0. See [LICENSE](LICENSE).

## Thanks

The authors of [Terminator](https://github.com/terminator-ssh/terminator-desktop).

<p align="center">
  <img src="build/appicon.png" width="180" alt="Elka"/>
</p>
