package gpu

import (
	"fmt"
	"os/exec"
	"regexp"
	"strings"
)

// Capability represents GPU encoding capabilities
type Capability struct {
	HasNVENC           bool
	HasHEVCSupport     bool
	SupportsBFrames    bool   // HEVC B-frames (Turing+)
	Supports10Bit      bool   // 10-bit HEVC encoding
	MaxConcurrentSessions int
	Architecture       string // Pascal, Turing, Ampere, Ada, etc.
	GPUName            string
}

// DetectNVIDIA detects NVIDIA GPU capabilities
func DetectNVIDIA() *Capability {
	cap := &Capability{
		HasNVENC:       false,
		HasHEVCSupport: false,
		SupportsBFrames: false,
		Supports10Bit:  false,
		MaxConcurrentSessions: 0,
		Architecture:   "unknown",
		GPUName:        "none",
	}

	// Check if nvidia-smi is available
	cmd := exec.Command("nvidia-smi", "--query-gpu=name", "--format=csv,noheader")
	output, err := cmd.Output()
	if err != nil {
		return cap // No NVIDIA GPU or driver
	}

	gpuName := strings.TrimSpace(string(output))
	if gpuName == "" {
		return cap
	}

	cap.GPUName = gpuName
	cap.HasNVENC = true
	cap.HasHEVCSupport = true // Assume HEVC support for modern GPUs

	// Detect architecture and capabilities based on GPU name
	gpuLower := strings.ToLower(gpuName)

	// RTX 40-series (Ada Lovelace) - 2022+
	if strings.Contains(gpuLower, "rtx 40") || strings.Contains(gpuLower, "ada") {
		cap.Architecture = "Ada"
		cap.SupportsBFrames = true
		cap.Supports10Bit = true
		cap.MaxConcurrentSessions = 3 // Ada supports 3+ sessions
	} else if strings.Contains(gpuLower, "rtx 30") || strings.Contains(gpuLower, "a40") || 
	          strings.Contains(gpuLower, "a10") || strings.Contains(gpuLower, "a16") ||
	          strings.Contains(gpuLower, "a2 ") {
		// RTX 30-series / A-series (Ampere) - 2020-2022
		cap.Architecture = "Ampere"
		cap.SupportsBFrames = true
		cap.Supports10Bit = true
		cap.MaxConcurrentSessions = 3
	} else if strings.Contains(gpuLower, "rtx 20") || strings.Contains(gpuLower, "gtx 16") ||
	          strings.Contains(gpuLower, "t4") || strings.Contains(gpuLower, "quadro rtx") {
		// RTX 20-series / GTX 16-series (Turing) - 2018-2019
		cap.Architecture = "Turing"
		cap.SupportsBFrames = true
		cap.Supports10Bit = true
		cap.MaxConcurrentSessions = 3
	} else if strings.Contains(gpuLower, "gtx 10") || strings.Contains(gpuLower, "gtx 9") ||
	          strings.Contains(gpuLower, "p40") || strings.Contains(gpuLower, "p4") ||
	          strings.Contains(gpuLower, "p6") || strings.Contains(gpuLower, "tesla p") ||
	          strings.Contains(gpuLower, "quadro p") {
		// GTX 10-series / Quadro Pascal (Pascal) - 2016-2017
		cap.Architecture = "Pascal"
		cap.SupportsBFrames = false  // Pascal does NOT support B-frames in HEVC
		cap.Supports10Bit = true     // But does support 10-bit
		cap.MaxConcurrentSessions = 2 // Limited to 2 sessions (artificial limit)
	} else if strings.Contains(gpuLower, "gtx 9") || strings.Contains(gpuLower, "gtx 8") ||
	          strings.Contains(gpuLower, "quadro m") || strings.Contains(gpuLower, "tesla m") {
		// Maxwell generation - 2014-2016
		cap.Architecture = "Maxwell"
		cap.SupportsBFrames = false
		cap.Supports10Bit = false
		cap.MaxConcurrentSessions = 2
	}

	return cap
}

// GetOptimalPreset returns the best NVENC preset for the detected GPU
func (c *Capability) GetOptimalPreset() string {
	if !c.HasNVENC {
		return ""
	}

	// Newer architectures benefit from p7 (slowest, best quality)
	// Older architectures may not support p7
	switch c.Architecture {
	case "Ada", "Ampere", "Turing":
		return "p7" // Highest quality preset
	case "Pascal":
		return "slow" // Pascal uses old preset names
	case "Maxwell":
		return "hq" // Maxwell uses even older preset names
	default:
		return "p7" // Default to modern preset
	}
}

// SupportsHardwareDecode checks if GPU decode acceleration should be attempted
func (c *Capability) SupportsHardwareDecode() bool {
	// All modern NVIDIA GPUs support hardware decode
	return c.HasNVENC
}

// String returns a human-readable description of capabilities
func (c *Capability) String() string {
	if !c.HasNVENC {
		return "No NVIDIA GPU detected - will use CPU encoding"
	}

	return fmt.Sprintf(`GPU: %s (%s architecture)
  HEVC NVENC: %v
  B-frames: %v
  10-bit: %v
  Max concurrent: %d
  Optimal preset: %s`,
		c.GPUName,
		c.Architecture,
		c.HasHEVCSupport,
		c.SupportsBFrames,
		c.Supports10Bit,
		c.MaxConcurrentSessions,
		c.GetOptimalPreset(),
	)
}

// ValidateFFmpegNVENC checks if FFmpeg has NVENC support compiled in
func ValidateFFmpegNVENC() bool {
	cmd := exec.Command("ffmpeg", "-hide_banner", "-encoders")
	output, err := cmd.Output()
	if err != nil {
		return false
	}

	// Check for hevc_nvenc encoder
	return regexp.MustCompile(`hevc_nvenc`).Match(output)
}

// Detect performs full GPU detection and validation
func Detect() *Capability {
	cap := DetectNVIDIA()
	
	if cap.HasNVENC {
		// Verify FFmpeg actually has NVENC support
		if !ValidateFFmpegNVENC() {
			cap.HasNVENC = false
			cap.HasHEVCSupport = false
			cap.GPUName = cap.GPUName + " (FFmpeg missing NVENC support)"
		}
	}
	
	return cap
}
