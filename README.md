# MedsiaChef

A Go-based video file management and recompression tool, designed as a modern, maintainable replacement for the Python script.

## Current Status: Phase 2 Complete ✅

### What's Implemented

#### Database Layer (`internal/database/`)
- SQLite database with schema for caching video metadata
- Tables: `files`, `processing_log`, `runs`, `stats`
- CRUD operations for file metadata
- Aggregate statistics by resolution bucket
- Uses `modernc.org/sqlite` (pure Go, no CGO)

#### Analyzer (`internal/analyzer/`)
- FFprobe wrapper to extract video metadata
- Parses duration, resolution, bitrate, codec, pixel format
- HDR detection (conservative approach)
- Resolution bucketing (2160p, 1080p, 720p, 576p, low)
`````` ``````
#### File Walker (`infrastructure/`)
- Iterator-based file walking (Go 1.23+ range-over-function)
- Video file filtering by extension
- Integration with existing exclude patterns

#### Scan Command
- Walks directories and probes video files with ffprobe
- Caches results in SQLite database
- Skips re-probing unchanged files (checks mtime + size)
- Displays summary statistics by resolution

#### Transcode Command
- Queries database for files exceeding bitrate thresholds
- Filters by resolution bucket (2160p, 1080p, 720p, 576p)
- Configurable thresholds per resolution
- HDR filtering (skip by default)
- Minimum duration filter
- **NVENC HEVC encoding with GPU/CPU decode fallback**
- **Validation (duration match, video stream check)**
- **Savings verification (min % and MiB thresholds)**
- **Transactional file replacement (atomic, with rollback)**
- **Comprehensive logging to database**
- Dry-run mode to preview without transcoding

#### Encoder (`internal/encoder/`)
- NVENC HEVC encoding with quality-based mode (CQ)
- GPU decode with automatic CPU fallback
- Preserves 10-bit input as 10-bit output
- Copies all audio/subtitle/attachment/data streams
- Conservative quality settings (CQ 19 for 1080p, CQ 20 for 720p)

#### Validator (`internal/validator/`)
- Duration validation (within 2 second tolerance)
- Video stream verification
- Smoke test support (decode first N seconds)
- Savings calculation and threshold checks

#### Replacer (`internal/replacer/`)
- Transactional file replacement using atomic renames
- Rollback on failure
- Backup file management

### Usage

```bash
# Build
go build -o mediachef .

# Scan a directory (or multiple directories)
./mediachef scan --path /media/videos --db ./cache.db

# Scan multiple paths
./mediachef scan --path /media/movies --path /media/tv --db ./media.db

# Find transcode candidates (dry-run)
./mediachef transcode --path /media/videos --db ./cache.db --dry-run

# Actually transcode files (removes --dry-run)
./mediachef transcode --path /media/videos --db ./cache.db

# Customize encoding parameters
./mediachef transcode --path /media/videos \
  --threshold-1080 12.0 \
  --threshold-720 6.0 \
  --cq-1080 19 \
  --cq-720 20 \
  --min-savings-pct 15.0 \
  --min-savings-mib 500 \
  --verify-seconds 10

# Include HDR content
./mediachef transcode --path /media/videos --include-hdr
```

### Example Output

```
Scanning /media/library...

================================================================================
Scan complete!

  Probed: 1,234 | Cached: 0 | Errors: 0 | Skipped: 45

Database Summary:
  Total Files: 1,234
  Total Size:  14.50 GB
  Avg Bitrate: 12.3 Mbps

By Resolution:
  2160p:   45 files |    4.50 GB | avg 25.3 Mbps
  1080p:  890 files |    8.20 GB | avg 12.1 Mbps
  720p:   299 files |    1.80 GB | avg 6.8 Mbps

================================================================================

Database: ./mediachef.db
```

## Architecture

```
MediaChef/
├── cmd/                    # Cobra commands
│   ├── root.go
│   └── scan.go            # Scan & cache metadata
├── internal/
│   ├── database/          # SQLite layer
│   │   ├── schema.go      # Database schema
│   │   └── db.go          # CRUD operations
│   └── analyzer/          # FFprobe integration
│       └── ffprobe.go     # Video metadata extraction
└── infrastructure/         # File walking & filtering
    ├── file_walker.go     # Iterator-based walker
    ├── video_files_only.go
    └── exclude_directory.go
```

## Features

✅ **Phase 2 Complete:**
- SQLite database for metadata caching
- FFprobe integration
- Efficient file walking with iterators
- Resolution-based statistics
- Smart cache invalidation (checks file mtime/size)
- Candidate filtering (bitrate thresholds)
- Transcode dry-run mode
- **NVENC HEVC encoder integration**
- **Actual transcoding execution**
- **GPU/CPU decode fallback**
- **Validation & smoke tests**
- **Transactional file replacement**
- **Comprehensive database logging**

🔮 **Future Enhancements:**
- Concurrent worker pools (multi-threaded encoding)
- Rate tracking & progress reporting
- Resume capability (skip already processed files)
- Web UI for database queries
- Better progress bars and ETA
- Email/webhook notifications

## Design Decisions

- **Pure Go SQLite**: No CGO dependencies, easier deployment
- **Iterator Pattern**: Leverages Go 1.23+ range-over-function for efficient streaming
- **Smart Caching**: Avoids expensive ffprobe calls on unchanged files
- **Conservative HDR Detection**: Skips HDR content by default (as per Python script)
- **Structured Logging**: Uses `log/slog` for consistent, machine-readable logs

## Requirements

- Go 1.23 or later (for iterator support)
- `ffprobe` and `ffmpeg` (with NVENC support) in PATH
- NVIDIA GPU with NVENC support (for GPU encoding)
- CUDA drivers installed

## Safety Features

- **Atomic File Replacement**: Uses rename operations to ensure originals are never lost
- **Automatic Rollback**: If replacement fails, original is restored from backup
- **Validation**: Checks duration, video streams, and can decode-test output
- **Savings Verification**: Only replaces if savings meet thresholds
- **Comprehensive Logging**: All operations logged to database for audit trail
- **Temporary Files**: Uses `.tmp` prefix to avoid conflicts
- **Backup Management**: Creates `.bak` files that are removed only after successful replacement
