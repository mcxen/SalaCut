# Third-party notices

## FFmpeg / FFprobe (embedded, pinned 8.1.2)

SalaCut release builds embed static **FFmpeg 8.1.2** `ffmpeg` and
`ffprobe` binaries (gzip-compressed via `go:embed`, extracted to the user
cache directory on first use) so users do not need to install FFmpeg.
They run as separate child processes; no FFmpeg code is linked into
SalaCut.

These builds include **libx264** and are therefore licensed under the
**GNU General Public License, version 3 or later (GPLv3)**. The full
licence text is in `third_party/FFmpeg-GPLv3.txt` and is also extracted
next to the embedded binaries at runtime (`LICENSE.txt`).

Binaries are not committed to this repository. They are downloaded at
build time by `go run ./tools/fetch-ffmpeg -platform <platform>`, which
verifies each archive's SHA-256 against the pinned values below before
staging anything.

| Platform | Provider / build | Download URL | Archive SHA-256 | Binary size (ffmpeg / ffprobe) |
|---|---|---|---|---|
| Windows x64 | gyan.dev essentials build 8.1.2 (GitHub mirror) | https://github.com/GyanD/codexffmpeg/releases/download/8.1.2/ffmpeg-8.1.2-essentials_build.zip | `db580001caa24ac104c8cb856cd113a87b0a443f7bdf47d8c12b1d740584a2ec` | 97.2 MiB / 97.0 MiB |
| macOS arm64 | ffmpeg.martin-riedl.de release build 8.1.2 | https://ffmpeg.martin-riedl.de/download/macos/arm64/1783011502_8.1.2/ffmpeg.zip and `.../ffprobe.zip` | ffmpeg `ef1aa60006c7b77ce170c1608c08d8e4ba1c30c5746f2ac986ded932d0ac2c3c`, ffprobe `c39787f4af7a3932502d2d48db6f6feaaa836b48a73ef78c32cc3285df61dfaf` | 62.6 MiB / 62.4 MiB |
| Linux x64 | BtbN/FFmpeg-Builds `n8.1.2-21-gce3c09c101` (8.1 branch), month-end autobuild `autobuild-2026-06-30-13-34` | https://github.com/BtbN/FFmpeg-Builds/releases/download/autobuild-2026-06-30-13-34/ffmpeg-n8.1.2-21-gce3c09c101-linux64-gpl-8.1.tar.xz | `0ba73bbd93472c7622f6dec26d334c5e62e64d858d072490b2844320970456cd` | 137.2 MiB / 137.0 MiB |

All three are `--enable-gpl --enable-version3` builds with libx264 and
the native AAC encoder, and include the filters SalaCut uses
(trim/atrim, crop, transpose, hflip/vflip, setpts/asetpts, fps, settb,
fade/afade, atempo, concat). The Linux build requires glibc 2.28+; the
Windows build requires Windows 10 or later.

Note on provider choice: Martin Riedl's *Linux* builds are configured
with `--enable-nonfree` and are not redistributable, so Linux uses BtbN
instead; the macOS arm64 build from the same provider has no
`--enable-nonfree` flag.

### Corresponding source

- FFmpeg upstream source: https://ffmpeg.org/download.html and
  https://github.com/FFmpeg/FFmpeg/releases/tag/n8.1.2
  (Linux binary is 21 commits past that tag on the 8.1 branch:
  commit `ce3c09c101c83add623774d414a9f9498caf5c25`).
- Windows build scripts/configuration: https://www.gyan.dev/ffmpeg/builds/
  and https://github.com/GyanD/codexffmpeg
- macOS build script: https://git.martin-riedl.de/ffmpeg/build-script
- Linux build scripts with exact per-dependency pins:
  https://github.com/BtbN/FFmpeg-Builds (release tag
  `autobuild-2026-06-30-13-34`; BtbN keeps month-end autobuilds for two
  years, so repin before that expires).

To repin to a newer FFmpeg: pick new pinned URLs + SHA-256 from the same
providers, verify licence/encoders, update `tools/fetch-ffmpeg/main.go`,
`EmbeddedFFmpegVersion` in `ffmpeg_embed.go`, and this file together.
Never pin a moving "latest" URL.
