<div align="center">
  <img src="docs/assets/brand/takt-ai-banner.png" alt="Takt AI" width="100%" />

  [![Quality gate status](https://sonarcloud.io/api/project_badges/measure?project=rou-cru_takt-ai&metric=alert_status)](https://sonarcloud.io/summary/new_code?id=rou-cru_takt-ai)
  [![Ask DeepWiki](https://img.shields.io/badge/Ask-DeepWiki-blue.svg)](https://deepwiki.com/rou-cru/takt-ai)
  [![CodeRabbit Pull Request Reviews](https://img.shields.io/coderabbit/prs/github/rou-cru/takt-ai?utm_source=oss&utm_medium=github&utm_campaign=rou-cru%2Ftakt-ai&labelColor=171717&color=FF570A&link=https%3A%2F%2Fcoderabbit.ai&label=CodeRabbit+Reviews)](https://coderabbit.ai)
  [![Go](https://img.shields.io/github/go-mod/go-version/rou-cru/takt-ai?logo=go&logoColor=white&color=00ADD8)](go.mod)
  [![License: AGPL-3.0-or-later](https://img.shields.io/badge/License-AGPL--3.0--or--later-blue.svg)](https://www.gnu.org/licenses/agpl-3.0)
  [![GitHub Release](https://img.shields.io/github/v/release/rou-cru/takt-ai)](https://github.com/rou-cru/takt-ai/releases)
</div>

# Takt AI

**Website: [takt-ai.roura.xyz](https://takt-ai.roura.xyz)**

Takt AI is a meta-harness for AI coding assistants.

It's not a standalone agent, an LLM, or a simple collection of prompt plugins. It operates a level deeper as an integration layer that sits between your local workspace and your AI tooling. It orchestrates the context, boundaries, and persistent state that raw coding assistants usually lack.

## Runtime

Takt AI runs on OpenCode v2, its only runtime.

## Status

Pre-v1. Releases are stable, but features planned for v1 are still being added and refined.

## Platforms

| Platform | Support |
| --- | --- |
| macOS ARM64 | Supported |
| Linux ARM64 (Ubuntu Server is the reference) | Supported |
| AMD64, including macOS Intel | Expected to work, not validated |
| Other Linux distributions | Expected to work, not validated |
| WSL | Expected to work through Linux compatibility, not validated |
| Windows | Not supported |

On Linux, including inside containers and Kubernetes nodes, shell confinement requires kernel 6.2 or newer with the Landlock LSM enabled (ABI 3 or newer).

## Install

### Linux/macOS

```sh
curl -fsSL https://raw.githubusercontent.com/rou-cru/takt-ai/main/install.sh | bash
```

### Homebrew

```sh
brew tap rou-cru/homebrew-takt-ai
# Homebrew 7+ loads an unofficial cask only after you trust it
brew trust --tap rou-cru/homebrew-takt-ai
brew trust --cask rou-cru/takt-ai/takt-ai
brew install --cask rou-cru/takt-ai/takt-ai
```

### Go

> Note: The binary is named "cli"; install.sh --method go renames it.

```sh
go install github.com/rou-cru/takt-ai/takt/cli@latest   
```

### Manual

Linux `.deb`, `.rpm`, `.apk` and Arch packages are attached to every [release](https://github.com/rou-cru/takt-ai/releases), together with SBOMs and signatures.

### Docker & Kubernetes

> Plug & play without changing your current tools. Great for isolated testing, trials, or working on the go.

```sh
docker run --rm -p 4096:4096 -e OPENCODE_PASSWORD=change-me -v "$PWD:/workspace" roucru/takt-ai:latest
```

The container runs as UID 10001. On Linux the mounted directory must be writable by that UID, for example `setfacl -R -m u:10001:rwX "$PWD"`; The image keeps its state under the `takt` user's home, so `--user` is not supported.

Image options, environment variables and tags: [workspace image](deploy/workspace/README.md).

> Enterprise-grade. Provides Takt AI as a standard environment for organizations and engineering teams.

Namespace, install commands, values and prerequisites: [Helm chart](charts/takt-ai/README.md#get-the-chart).

## Usage

Run `takt-ai` and choose **Install**. The TUI guides the rest.

## Documentation

- [Architecture](docs/design/architecture/README.md)
- [CLI reference](docs/cli.md)
- [Environment variables](docs/environment.md)
- [Maintenance](docs/maintenance.md)
- [Logo generation](docs/logo-generation.md)
- [API reference](docs/api)
- [Contributing](CONTRIBUTING.md)

## License

[AGPL-3.0-or-later](LICENSE)
