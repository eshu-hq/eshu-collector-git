# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [0.1.0] - 2026-12-26

### Added

- Extracted the Git repository satellite collector from Eshu core into a standalone Go module (`github.com/eshu-hq/eshu-collector-git`) pinned to `eshu-parser v0.1.0`, `eshu-sdk/collector v0.4.0`, `eshu-sdk/factschema v0.2.0`, `eshu-sdk/parsercontract v0.1.0`, and `eshu-sdk/runtimecontract v0.1.0`.
- Implemented the `eshu-collector-git-satellite` binary with `collect` (`--sdk-stdio` default alias) streaming `collector-sdk/v1alpha4` NDJSON frames, `version --json`, `content-policy`, `admission-table`, `record`, and `seed` subcommands.
- Added multi-arch (`linux/amd64`, `linux/arm64`) static CGO container build (`Dockerfile`) and signed/attested release workflow.
