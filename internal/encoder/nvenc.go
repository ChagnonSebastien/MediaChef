package encoder

import (
	"MediaChef/internal/gpu"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// EncodeOptions contains parameters for NVENC encoding
type EncodeOptions struct {
	InputPath      string
	OutputPath     string
	Height         int
	PixFmt         string
	UseGPUDecode   bool
	CQ1080         int
	CQ720          int
	GPUCapability  *gpu.Capability // Optional: if nil, will auto-detect
}

// EncodeResult contains the result of an encoding operation
type EncodeResult struct {
	Success       bool
	OutputPath    string
	OutputSize    int64
	UsedGPUDecode bool
	Error         error
}

// Encode transcodes a video file using NVENC (HEVC), falls back to CPU encoding if NVENC unavailable
func Encode(opts EncodeOptions) *EncodeResult {
	result := &EncodeResult{
		OutputPath: opts.OutputPath,
	}

	// Try NVENC with GPU decode first if requested
	if opts.UseGPUDecode {
		cmd := buildFFmpegCmd(opts, true, true)
		fmt.Println("  [1/3] Trying NVENC with GPU decode...")
		if err := runFFmpegWithLogging(cmd, "  [GPU+NVENC]"); err == nil {
			result.Success = true
			result.UsedGPUDecode = true
			
			// Get output file size
			if stat, err := os.Stat(opts.OutputPath); err == nil {
				result.OutputSize = stat.Size()
			}
			return result
		}
		fmt.Println("  [1/3] GPU decode failed, trying CPU decode with NVENC...")
	}

	// Try NVENC with CPU decode
	cmd := buildFFmpegCmd(opts, false, true)
	fmt.Println("  [2/3] Trying NVENC with CPU decode...")
	if err := runFFmpegWithLogging(cmd, "  [CPU+NVENC]"); err == nil {
		result.Success = true
		result.UsedGPUDecode = false
		
		// Get output file size
		if stat, err := os.Stat(opts.OutputPath); err == nil {
			result.OutputSize = stat.Size()
		}
		return result
	}

	// NVENC failed (likely no GPU), fall back to CPU encoding (libx265)
	fmt.Println("  [3/3] NVENC failed, falling back to CPU encoding (libx265)...")
	cmdCPU := buildFFmpegCmd(opts, false, false)
	if err := runFFmpegWithLogging(cmdCPU, "  [CPU+libx265]"); err != nil {
		result.Error = fmt.Errorf("encoding failed (tried NVENC and libx265): %w", err)
		return result
	}

	result.Success = true
	result.UsedGPUDecode = false
	
	// Get output file size
	if stat, err := os.Stat(opts.OutputPath); err == nil {
		result.OutputSize = stat.Size()
	}

	return result
}

func buildFFmpegCmd(opts EncodeOptions, useGPUDecode bool, useNVENC bool) []string {
	// Auto-detect GPU capabilities if not provided
	if opts.GPUCapability == nil {
		opts.GPUCapability = gpu.Detect()
	}

	// Determine CQ/CRF based on resolution
	var cq string
	if opts.Height >= 1080 {
		cq = fmt.Sprintf("%d", opts.CQ1080)
	} else {
		cq = fmt.Sprintf("%d", opts.CQ720)
	}

	// Determine if input is 10-bit
	pixFmt := strings.ToLower(opts.PixFmt)
	tenBitIn := strings.Contains(pixFmt, "10") || strings.Contains(pixFmt, "p010")

	cmd := []string{"ffmpeg", "-hide_banner", "-y"}

	// GPU decode acceleration (only if using NVENC)
	if useGPUDecode && useNVENC {
		cmd = append(cmd, "-hwaccel", "cuda", "-hwaccel_output_format", "cuda")
	}

	cmd = append(cmd, "-i", opts.InputPath)

	// Map all streams
	cmd = append(cmd,
		"-map", "0",
		"-c:a", "copy",
		"-c:s", "copy",
		"-c:t", "copy", // attachments (fonts)
		"-c:d", "copy", // data streams
	)

	if useNVENC {
		// Video encoding with NVENC
		maxrate, bufsize := "12M", "24M"
		if opts.Height < 1080 {
			maxrate, bufsize = "6M", "12M"
		}

		// Get optimal preset for detected GPU
		preset := opts.GPUCapability.GetOptimalPreset()
		if preset == "" {
			preset = "p7" // Default fallback
		}

		cmd = append(cmd,
			"-c:v", "hevc_nvenc",
			"-preset", preset,
			"-rc", "vbr_hq",
			"-cq", cq,
			"-maxrate", maxrate,
			"-bufsize", bufsize,
			"-spatial_aq", "1",
		)

		// Temporal AQ is only supported on Turing and newer for HEVC
		if opts.GPUCapability.SupportsBFrames { // Turing+ supports both temporal AQ and B-frames
			cmd = append(cmd, "-temporal_aq", "1")
		}

		cmd = append(cmd, "-aq-strength", "8", "-g", "240")

		// Add B-frames only if GPU supports them (Turing and newer)
		if opts.GPUCapability.SupportsBFrames {
			cmd = append(cmd, "-bf", "3")
		}

		// Profile and pixel format for NVENC
		if tenBitIn {
			cmd = append(cmd, "-profile:v", "main10", "-pix_fmt", "p010le")
		} else {
			cmd = append(cmd, "-profile:v", "main", "-pix_fmt", "yuv420p")
		}
	} else {
		// CPU encoding with libx265
		cmd = append(cmd,
			"-c:v", "libx265",
			"-preset", "medium",
			"-crf", cq,
			"-x265-params", "aq-mode=3",
		)

		// Pixel format for libx265
		if tenBitIn {
			cmd = append(cmd, "-pix_fmt", "yuv420p10le")
		} else {
			cmd = append(cmd, "-pix_fmt", "yuv420p")
		}
	}

	cmd = append(cmd, opts.OutputPath)

	return cmd
}

func runFFmpeg(cmd []string) error {
	ffmpeg := exec.Command(cmd[0], cmd[1:]...)
	
	// Capture stderr for error messages
	output, err := ffmpeg.CombinedOutput()
	if err != nil {
		return fmt.Errorf("ffmpeg error: %w\nOutput: %s", err, string(output))
	}
	
	return nil
}

// runFFmpegWithLogging runs ffmpeg and logs the command and output for debugging
func runFFmpegWithLogging(cmd []string, logPrefix string) error {
	// Log the command being executed
	fmt.Printf("%s Command: %s\n", logPrefix, strings.Join(cmd, " "))
	
	ffmpeg := exec.Command(cmd[0], cmd[1:]...)
	
	// Capture stderr for error messages
	output, err := ffmpeg.CombinedOutput()
	if err != nil {
		fmt.Printf("%s FAILED:\n%s\n", logPrefix, string(output))
		return fmt.Errorf("ffmpeg error: %w", err)
	}
	
	fmt.Printf("%s SUCCESS\n", logPrefix)
	return nil
}

// DecodeSmokeTest attempts to decode the first N seconds to detect corruption
func DecodeSmokeTest(path string, seconds int) error {
	cmd := exec.Command(
		"ffmpeg",
		"-hide_banner",
		"-v", "error",
		"-i", path,
		"-t", fmt.Sprintf("%d", seconds),
		"-map", "0:v:0",
		"-f", "null",
		"-",
	)

	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("decode smoke test failed: %w\nOutput: %s", err, string(output))
	}

	return nil
}

// GenerateTempPath creates a temp file path in the same directory as the original
func GenerateTempPath(originalPath string) string {
	dir := filepath.Dir(originalPath)
	base := filepath.Base(originalPath)
	return filepath.Join(dir, ".tmp"+base)
}

// GenerateBackupPath creates a backup file path
func GenerateBackupPath(originalPath string) string {
	return originalPath + ".bak"
}
