package analyzer

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// ProbeResult contains parsed ffprobe metadata
type ProbeResult struct {
	Path           string
	SizeBytes      int64
	DurationSec    float64
	Width          int
	Height         int
	Codec          string
	PixFmt         string
	BitrateMbps    float64
	IsHDR          bool
	FileModifiedAt time.Time
}

// ffprobeOutput represents the JSON structure from ffprobe
type ffprobeOutput struct {
	Streams []struct {
		CodecType      string `json:"codec_type"`
		CodecName      string `json:"codec_name"`
		Width          int    `json:"width"`
		Height         int    `json:"height"`
		PixFmt         string `json:"pix_fmt"`
		Duration       string `json:"duration"`
		ColorTransfer  string `json:"color_transfer"`
		ColorPrimaries string `json:"color_primaries"`
	} `json:"streams"`
	Format struct {
		Duration string `json:"duration"`
	} `json:"format"`
}

var hdrNameTokens = []string{
	"hdr", "hdr10", "hdr10+", "dovi", "dv", "dolby", "dolbyvision", "dolby.vision", "hlg",
}

// Probe extracts metadata from a video file using ffprobe
func Probe(path string) (*ProbeResult, error) {
	// Check if file exists and get file info
	fileInfo, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("failed to stat file: %w", err)
	}

	// Run ffprobe
	cmd := exec.Command(
		"ffprobe",
		"-v", "error",
		"-show_streams",
		"-show_format",
		"-print_format", "json",
		path,
	)

	output, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("ffprobe failed: %w", err)
	}

	var probe ffprobeOutput
	if err := json.Unmarshal(output, &probe); err != nil {
		return nil, fmt.Errorf("failed to parse ffprobe output: %w", err)
	}

	// Extract video stream
	var videoStream *struct {
		CodecType      string `json:"codec_type"`
		CodecName      string `json:"codec_name"`
		Width          int    `json:"width"`
		Height         int    `json:"height"`
		PixFmt         string `json:"pix_fmt"`
		Duration       string `json:"duration"`
		ColorTransfer  string `json:"color_transfer"`
		ColorPrimaries string `json:"color_primaries"`
	}

	for i := range probe.Streams {
		if probe.Streams[i].CodecType == "video" {
			videoStream = &probe.Streams[i]
			break
		}
	}

	if videoStream == nil {
		return nil, fmt.Errorf("no video stream found")
	}

	result := &ProbeResult{
		Path:           path,
		SizeBytes:      fileInfo.Size(),
		Width:          videoStream.Width,
		Height:         videoStream.Height,
		Codec:          videoStream.CodecName,
		PixFmt:         videoStream.PixFmt,
		FileModifiedAt: fileInfo.ModTime(),
	}

	// Parse duration (try stream first, then format)
	if videoStream.Duration != "" {
		if dur, err := parseDuration(videoStream.Duration); err == nil {
			result.DurationSec = dur
		}
	}
	if result.DurationSec == 0 && probe.Format.Duration != "" {
		if dur, err := parseDuration(probe.Format.Duration); err == nil {
			result.DurationSec = dur
		}
	}

	// Calculate bitrate (Mbps)
	if result.DurationSec > 0 {
		bitsPerSec := float64(result.SizeBytes*8) / result.DurationSec
		result.BitrateMbps = bitsPerSec / 1_000_000
	}

	// Detect HDR
	result.IsHDR = isHDR(videoStream, path)

	return result, nil
}

func parseDuration(s string) (float64, error) {
	var dur float64
	_, err := fmt.Sscanf(s, "%f", &dur)
	return dur, err
}

func isHDR(stream *struct {
	CodecType      string `json:"codec_type"`
	CodecName      string `json:"codec_name"`
	Width          int    `json:"width"`
	Height         int    `json:"height"`
	PixFmt         string `json:"pix_fmt"`
	Duration       string `json:"duration"`
	ColorTransfer  string `json:"color_transfer"`
	ColorPrimaries string `json:"color_primaries"`
}, path string) bool {
	// Check stream metadata
	tr := strings.ToLower(stream.ColorTransfer)
	prim := strings.ToLower(stream.ColorPrimaries)

	// PQ (smpte2084) or HLG (arib-std-b67) transfer characteristics
	if strings.Contains(tr, "smpte2084") || strings.Contains(tr, "arib-std-b67") {
		return true
	}

	// BT.2020 color primaries
	if strings.Contains(prim, "bt2020") {
		return true
	}

	// Check filename for HDR tokens
	filename := strings.ToLower(filepath.Base(path))
	for _, token := range hdrNameTokens {
		if strings.Contains(filename, token) {
			return true
		}
	}

	return false
}

// GetResolutionBucket returns a resolution bucket (e.g., "1080p", "720p")
func GetResolutionBucket(height int) string {
	switch {
	case height >= 2160:
		return "2160p"
	case height >= 1080:
		return "1080p"
	case height >= 720:
		return "720p"
	case height >= 576:
		return "576p"
	default:
		return "low"
	}
}
