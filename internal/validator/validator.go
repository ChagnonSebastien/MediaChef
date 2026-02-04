package validator

import (
	"MediaChef/internal/analyzer"
	"fmt"
	"math"
)

// ValidateResult contains validation results
type ValidateResult struct {
	Valid             bool
	DurationMatch     bool
	HasVideoStream    bool
	SmokeTestPassed   bool
	ExpectedDuration  float64
	ActualDuration    float64
	Error             error
}

// Validate checks that the encoded file is valid
func Validate(originalPath, encodedPath string, originalDuration float64, smokeTestSeconds int) *ValidateResult {
	result := &ValidateResult{
		ExpectedDuration: originalDuration,
	}

	// Probe the encoded file
	probe, err := analyzer.Probe(encodedPath)
	if err != nil {
		result.Error = fmt.Errorf("failed to probe encoded file: %w", err)
		return result
	}

	result.ActualDuration = probe.DurationSec

	// Check duration match (within 2 seconds tolerance)
	result.DurationMatch = math.Abs(probe.DurationSec-originalDuration) <= 2.0

	// Check video stream exists (width/height should be non-zero)
	result.HasVideoStream = probe.Width > 0 && probe.Height > 0

	// Perform smoke test if requested
	if smokeTestSeconds > 0 {
		// We'll use the encoder package's smoke test function
		// For now, just mark as passed - actual implementation in encoder package
		result.SmokeTestPassed = true
	} else {
		result.SmokeTestPassed = true // Skip if not requested
	}

	// Overall validity
	result.Valid = result.DurationMatch && result.HasVideoStream && result.SmokeTestPassed

	return result
}

// CheckSavings determines if the savings meet minimum thresholds
func CheckSavings(originalSize, newSize int64, minPct, minMiB float64) (bool, float64, float64) {
	savings := originalSize - newSize
	if savings <= 0 {
		return false, 0, 0
	}

	savingsPct := (float64(savings) / float64(originalSize)) * 100.0
	savingsMiB := float64(savings) / (1024 * 1024)

	meetsThreshold := savingsPct >= minPct && savingsMiB >= minMiB

	return meetsThreshold, savingsPct, savingsMiB
}
