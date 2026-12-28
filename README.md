# shrinkr

A CLI that batch-compresses a mixed directory of photos and videos into a mirrored output tree. Point it at a folder full of `.jpg` / `.heic` / `.mp4` / etc., pick a preset, and it produces smaller copies with EXIF and container metadata preserved.

Ships as a single Go binary plus a couple of external CLIs (`ffmpeg`, `exiftool`, ...).

## Install

```bash
go install github.com/terakoya76/shrinkr@latest
```

### External dependencies

Required:

- `ffmpeg` (`ffprobe` ships with it)
- `exiftool`

Optional (shrinkr still runs without them, but per-format features degrade):

- `cjpeg` (mozjpeg or libjpeg-turbo) — smaller JPEGs than the pure-Go fallback (mozjpeg: 15-30%, libjpeg-turbo: 5-15%)
- `cwebp` — without it, WebP inputs are skipped
- `heif-convert` (libheif) — without it, HEIC inputs are skipped
- `oxipng` — without it, PNGs are copied through unchanged

Ubuntu:

```bash
# libjpeg-turbo-progs provides a compatible `cjpeg` that shrinkr uses in place
# of mozjpeg (JPEGs end up a few percent larger than with true mozjpeg).
sudo apt install ffmpeg libimage-exiftool-perl libjpeg-turbo-progs webp libheif-examples

# oxipng is not packaged for default apt repository, install it via cargo instead.
cargo install oxipng

# Actual mozjpeg (~15-30% smaller JPEGs than libjpeg-turbo's cjpeg) is not
# packaged for Ubuntu. Build from source if you want it:
#   https://github.com/mozilla/mozjpeg  (needs cmake and nasm)
```

macOS:

```bash
brew install ffmpeg exiftool mozjpeg webp libheif oxipng
```

## Usage

```bash
shrinkr doctor            # Report which dependencies are available.
shrinkr presets           # List embedded presets.
shrinkr run <src> <dst>   # Compress.
```

### Main `run` flags

| flag                                | default    | description                                                                                    |
| ----------------------------------- | ---------- | ---------------------------------------------------------------------------------------------- |
| `--preset`                          | `balanced` | Choose from `aggressive` / `balanced` / `conservative`.                                        |
| `--config <yaml>`                   | -          | Overlay a YAML file on top of the preset.                                                      |
| `--workers`                         | `NumCPU`   | Concurrent jobs.                                                                               |
| `--dry-run`                         | off        | Plan only; write nothing.                                                                      |
| `--min-savings 0.10`                | preset     | If the compressed output is not at least this much smaller, copy the original instead.         |
| `--image-max-edge`                  | preset     | Long-edge cap for JPEG, HEIC, and WebP. PNGs keep their size.                                  |
| `--video-max-height`                | preset     | Height cap for videos.                                                                         |
| `--jpeg-quality`                    | preset     | Around 82.                                                                                     |
| `--webp-quality`                    | preset     | Around 80.                                                                                     |
| `--video-crf`                       | preset     | H.264 CRF (lower = higher quality). HEVC sources add +5 internally to keep visual quality parity. |
| `--report <path>`                   | -          | Write a JSON summary to this path.                                                             |
| `--overwrite`                       | off        | Overwrite outputs even if they look current (default: skip via mtime check).                   |
| `--include-glob` / `--exclude-glob` | -          | Filename filters.                                                                              |

### Presets (embedded)

| preset       | img_edge | jpeg_q | webp_q | vid_h | vid_crf | min_save |
| ------------ | -------- | ------ | ------ | ----- | ------- | -------- |
| aggressive   | 2560     | 75     | 72     | 720   | 30      | 0.05     |
| balanced     | 4096     | 82     | 80     | 1080  | 26      | 0.10     |
| conservative | 6000     | 88     | 85     | 1440  | 22      | 0.15     |

## Example: reclaim Google Photos storage

The workflow shrinkr was originally built for. Archive the originals to
object storage, then replace the Google Photos copies with smaller
transcodes so the quota goes back down without losing the ability to
retrieve full-quality versions.

Downloads are manual — the Google Photos Library API scope change
(2025-03) removed third-party read access to the user's own library.

```bash
# 1. Export the album via Google Takeout, then unpack it.
tar xzf ~/Downloads/takeout-YYYYMMDD.tgz -C ~/photos-raw

# 2. Archive the originals to S3 (any rclone remote works —
#    Backblaze B2, R2, ... — just change the remote name).
rclone copy ~/photos-raw s3:my-photos-archive --transfers 8

# 3. Compress.
shrinkr run ~/photos-raw ~/photos-slim --preset balanced --report ~/photos-slim/report.json

# 4. Delete the original album from Google Photos in the web UI.

# 5. Re-upload the compressed copies.
gphotos-uploader-cli push ~/photos-slim
```

## Behavior details

- **Input formats**: `.jpg` / `.png` / `.heic` / `.heif` / `.webp` / `.mp4` / `.mov` / `.mkv` / `.avi` / `.3gp` / `.m4v` / `.webm`. Everything else is ignored, along with any `.json` files (photo-export tools frequently ship sidecar JSON metadata).
- **Content over extension**: files are classified by magic bytes, not by their extension, so a `.HEIC` file that actually holds JPEG bytes (a common export/rename quirk) is routed to the JPEG path instead of blowing up `heif-convert`.
- **Output formats**: HEIC becomes JPEG. Video containers are always MP4 (AAC audio). The exception is an original kept by `min-savings`. Video codec matches the source — HEVC (H.265) input is re-encoded with libx265 (kept HEVC, hvc1-tagged), and everything else with libx264. Transcoding an already-HEVC source to H.264 at the same CRF often makes the file larger, which auto-preservation avoids.
- **Metadata preservation**: EXIF (`DateTimeOriginal`, GPS, orientation, ...) is copied to the destination with `exiftool -TagsFromFile`. Video container metadata (`creation_time`, ...) is preserved via `ffmpeg -map_metadata 0`. File mtime is aligned to the source.
- **Idempotent**: If the destination already exists and is not older than the source, the job is skipped. Use `--overwrite` to force. If a forced job fails, its old output is removed, so that the next run tries again. A source file that is its own output is never overwritten.
- **min-savings**: If the compressed output is larger than `(1 - min-savings) * source_size`, shrinkr writes the original bytes instead. A HEIC or video then keeps its original file name, such as `a.heic` or `a.mov`, so that the extension matches the content. Each later run compares that copy with the source in full before it skips the file. If another file already has that name in the destination, shrinkr does not change it, and the job fails. Move that file away and run again. An older version of the same source also counts as another file, and `--overwrite` does not replace it. If shrinkr is killed during the copy, a partial `a.heic.shrinkr-tmp` stays in the destination, and the next run removes it. If the source and destination are the same folder, the original is already there, so shrinkr keeps the converted `a.jpg` or `a.mp4` next to it, even if it is larger, and the next run does not encode the file again (see **Same output name**). Avoids re-encoding when the result would not actually save space.
- **Same output name**: `a.heic` and `a.jpg` in one folder would both become `a.jpg`. The file that keeps its name is processed, and the other one fails. This also holds when a glob leaves out the file that keeps its name, or when that file cannot be read. Rename the file that failed and run again. Until then, the other file is processed on every run even if its output exists, because that output may come from the file that failed. It is skipped only when its output is the source file itself, or when the destination has an up-to-date copy of it that `min-savings` kept under its original name.
- **Error handling**: Not fail-fast. A failing job is skipped and the run continues; the per-file error message only lives in the `--report` JSON, so pass `--report path.json` whenever you might want to debug failures. Exit code is 1 only if every job failed.

## Development

```bash
go test ./...
go vet ./...
go build ./...
./shrinkr doctor
```

External dependencies come from system packages. CI installs them via `apt-get install -y ffmpeg libimage-exiftool-perl` before running `go test` (see `.github/workflows/ci.yml`).
