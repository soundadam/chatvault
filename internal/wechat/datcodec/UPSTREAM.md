# Upstream references

`internal/wechat/datcodec` implements an isolated, read-only Go decoder for
WeChat 4.x `.dat` image caches (plain passthrough, legacy single-byte XOR,
V1/V2 AES-128-ECB + XOR containers, offline `kvcomm` `.statistic` key
derivation on macOS, and WXGF/HEVC Annex-B frame conversion via `ffmpeg`).

Format details and macOS offline `kvcomm` derivation were cross-referenced
against:

- `Sereneoned/wechat-readonly-mcp` (MIT License)
- `sjzar/chatlog` (`dat2img`)

This package is listed in `.claudeignore` to keep platform-specific media
container codecs isolated from the core vault, export, backup, and CLI layers.
