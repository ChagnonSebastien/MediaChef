package cmd

import (
	"MediaChef/internal/analyzer"
	"MediaChef/internal/database"
	"MediaChef/internal/gpu"
	"MediaChef/internal/worker"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
)

var (
	transcodePaths  []string
	transcodeDbPath string
	dryRun          bool
	skipProcessed   bool
	threshold1080   float64
	threshold720    float64
	threshold576    float64
	minDuration     float64
	includeHDR      bool
	minSavingsPct   float64
	minSavingsMiB   float64
	cq1080          int
	cq720           int
	verifySeconds   int
	useGPUDecode    bool
	workers         int
	stagingDir      string
)

var transcodeCmd = &cobra.Command{
	Use:   "transcode",
	Short: "Transcode video files based on bitrate thresholds",
	Long: `Transcode identifies video files that exceed bitrate thresholds and
optionally transcodes them using NVENC. Use --dry-run to see candidates without transcoding.`,
	Run: runTranscode,
}

func runTranscode(cmd *cobra.Command, args []string) {
	if len(transcodePaths) == 0 {
		slog.Error("no paths specified, use --path flag")
		os.Exit(1)
	}

	// Open database
	db, err := database.Open(transcodeDbPath)
	if err != nil {
		slog.Error("failed to open database", "error", err)
		os.Exit(1)
	}
	defer db.Close()

	thresholds := map[string]float64{
		"1080p": threshold1080,
		"720p":  threshold720,
		"576p":  threshold576,
	}

	slog.Info("Starting transcode analysis",
		"paths", transcodePaths,
		"database", transcodeDbPath,
		"dry_run", dryRun,
		"thresholds", thresholds,
	)

	// Detect and display GPU capabilities
	gpuCap := gpu.Detect()
	fmt.Println("\n" + strings.Repeat("=", 80))
	fmt.Println("GPU Detection")
	fmt.Println(strings.Repeat("=", 80))
	fmt.Println(gpuCap.String())
	fmt.Println(strings.Repeat("=", 80))

	// Get candidates from database
	candidates, skippedCount, err := getCandidates(db, transcodePaths, thresholds, minDuration, includeHDR, skipProcessed)
	if err != nil {
		slog.Error("failed to get candidates", "error", err)
		os.Exit(1)
	}

	if skipProcessed && skippedCount > 0 {
		fmt.Printf("\nSkipped %d already-processed files (--skip-processed enabled)\n", skippedCount)
	}

	if len(candidates) == 0 {
		fmt.Println("\n" + strings.Repeat("=", 80))
		fmt.Println("No candidates found matching the criteria.")
		fmt.Println(strings.Repeat("=", 80))
		return
	}

	// Display candidates
	displayCandidates(candidates, thresholds, dryRun)

	if !dryRun {
		fmt.Println("\nStarting transcode process...")
		processTranscodes(db, candidates)
	}
}

func processTranscodes(db *database.DB, candidates []Candidate) {
	// Expand staging directory path (handle ~)
	expandedStagingDir := stagingDir
	if strings.HasPrefix(stagingDir, "~/") {
		homeDir, err := os.UserHomeDir()
		if err != nil {
			slog.Error("failed to get home directory", "error", err)
			os.Exit(1)
		}
		expandedStagingDir = filepath.Join(homeDir, stagingDir[2:])
	}

	// Create worker pool
	pool := worker.NewPool(worker.PoolConfig{
		NumTranscoders: workers,
		StagingDir:     expandedStagingDir,
		CQ1080:         cq1080,
		CQ720:          cq720,
		VerifySeconds:  verifySeconds,
		UseGPUDecode:   useGPUDecode,
		MinSavingsPct:  minSavingsPct,
		MinSavingsMiB:  minSavingsMiB,
		DB:             db,
	})

	// Start the pool
	if err := pool.Start(); err != nil {
		slog.Error("failed to start worker pool", "error", err)
		os.Exit(1)
	}

	fmt.Printf("\nUsing %d transcoding workers with staging directory: %s\n", workers, expandedStagingDir)
	fmt.Println("Submitting jobs to worker pool...")

	// Submit all jobs
	for _, c := range candidates {
		pool.Submit(&worker.Job{
			Path:        c.Path,
			SizeBytes:   c.SizeBytes,
			DurationSec: c.DurationSec,
			Height:      c.Height,
			PixFmt:      c.PixFmt,
		})
	}

	// Close submission
	pool.Close()

	// Collect results
	var (
		replaced     int
		skipped      int
		failed       int
		totalSavings int64
		completed    int
	)

	for result := range pool.Wait() {
		completed++
		
		if result.Success {
			replaced++
			totalSavings += result.SavingsBytes
			fmt.Printf("[%d/%d] ✓ %s (saved %.1f%%, %.1f MiB)\n",
				completed, len(candidates), result.Job.OriginalPath,
				result.SavingsPct, float64(result.SavingsBytes)/(1024*1024))
		} else if result.Skipped {
			skipped++
			fmt.Printf("[%d/%d] ⊘ %s (skipped: %s)\n",
				completed, len(candidates), result.Job.OriginalPath, result.SkipReason)
		} else if result.Failed {
			failed++
			fmt.Printf("[%d/%d] ✗ %s (failed: %v)\n",
				completed, len(candidates), result.Job.OriginalPath, result.Error)
		}
	}

	// Final summary
	fmt.Println("\n" + strings.Repeat("=", 80))
	fmt.Printf("Transcode Complete!\n\n")
	fmt.Printf("  Replaced: %d | Skipped: %d | Failed: %d\n", replaced, skipped, failed)
	fmt.Printf("  Total Savings: %.2f GB\n", float64(totalSavings)/(1024*1024*1024))
	fmt.Println(strings.Repeat("=", 80))
}

func stringPtr(s string) *string {
	return &s
}

type Candidate struct {
	Path        string
	SizeBytes   int64
	DurationSec float64
	Width       int
	Height      int
	Codec       string
	PixFmt      string
	BitrateMbps float64
	IsHDR       bool
	Bucket      string
}

func getCandidates(db *database.DB, paths []string, thresholds map[string]float64, minDur float64, includeHDR bool, skipProcessed bool) ([]Candidate, int, error) {
	// Load processed paths if skip-processed is enabled
	var processedPaths map[string]bool
	if skipProcessed {
		var err error
		processedPaths, err = db.GetProcessedPaths()
		if err != nil {
			return nil, 0, fmt.Errorf("failed to load processed paths: %w", err)
		}
		slog.Info("Loaded processed paths", "count", len(processedPaths))
	}

	// Build query to find candidates
	query := `
		SELECT path, size_bytes, duration_sec, width, height, codec, pix_fmt, bitrate_mbps, is_hdr
		FROM files
		WHERE duration_sec >= ?
		ORDER BY bitrate_mbps DESC
	`

	rows, err := db.GetConn().Query(query, minDur)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to query files: %w", err)
	}
	defer rows.Close()

	var candidates []Candidate
	var skippedCount int

	for rows.Next() {
		var c Candidate
		if err := rows.Scan(&c.Path, &c.SizeBytes, &c.DurationSec, &c.Width, &c.Height, &c.Codec, &c.PixFmt, &c.BitrateMbps, &c.IsHDR); err != nil {
			return nil, 0, fmt.Errorf("failed to scan row: %w", err)
		}

		// Check if file is in one of the specified paths
		inPath := false
		for _, p := range paths {
			if strings.HasPrefix(c.Path, p) {
				inPath = true
				break
			}
		}
		if !inPath {
			continue
		}

		// Skip already-processed files if requested
		if skipProcessed && processedPaths[c.Path] {
			skippedCount++
			continue
		}

		// Skip HDR if not included
		if !includeHDR && c.IsHDR {
			continue
		}

		// Get bucket and check threshold
		c.Bucket = analyzer.GetResolutionBucket(c.Height)
		threshold, ok := thresholds[c.Bucket]
		if !ok {
			continue
		}

		// Check if bitrate exceeds threshold
		if c.BitrateMbps >= threshold {
			candidates = append(candidates, c)
		}
	}

	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("error iterating rows: %w", err)
	}

	return candidates, skippedCount, nil
}

func displayCandidates(candidates []Candidate, thresholds map[string]float64, dryRun bool) {
	var totalSizeGB float64
	bucketCounts := make(map[string]int)
	bucketSizes := make(map[string]float64)

	for _, c := range candidates {
		totalSizeGB += float64(c.SizeBytes) / (1024 * 1024 * 1024)
		bucketCounts[c.Bucket]++
		bucketSizes[c.Bucket] += float64(c.SizeBytes) / (1024 * 1024 * 1024)
	}

	fmt.Println("\n" + strings.Repeat("=", 80))
	if dryRun {
		fmt.Println("DRY RUN: Candidates for transcoding")
	} else {
		fmt.Println("Candidates for transcoding")
	}
	fmt.Println(strings.Repeat("=", 80))
	fmt.Printf("\nTotal Candidates: %d files (%.2f GB)\n\n", len(candidates), totalSizeGB)

	// Summary by resolution
	fmt.Println("By Resolution:")
	for _, bucket := range []string{"2160p", "1080p", "720p", "576p", "low"} {
		if count, ok := bucketCounts[bucket]; ok {
			threshold := thresholds[bucket]
			size := bucketSizes[bucket]
			fmt.Printf("  %-6s: %4d files | %7.2f GB | threshold: %.1f Mbps\n",
				bucket, count, size, threshold)
		}
	}

	// Show top candidates
	fmt.Printf("\nTop 10 Candidates (by bitrate):\n\n")
	limit := 10
	if len(candidates) < limit {
		limit = len(candidates)
	}

	for i := 0; i < limit; i++ {
		c := candidates[i]
		fmt.Printf("%d. %s\n", i+1, c.Path)
		fmt.Printf("   %-6s | %.1f Mbps | %.2f GB | %.1f min | %s | %s%s\n",
			c.Bucket,
			c.BitrateMbps,
			float64(c.SizeBytes)/(1024*1024*1024),
			c.DurationSec/60,
			c.Codec,
			c.PixFmt,
			func() string {
				if c.IsHDR {
					return " | HDR"
				}
				return ""
			}(),
		)
		fmt.Println()
	}

	if len(candidates) > limit {
		fmt.Printf("... and %d more candidates\n", len(candidates)-limit)
	}

	fmt.Println(strings.Repeat("=", 80))

	if dryRun {
		fmt.Println("\nℹ️  This is a dry run. Use without --dry-run to actually transcode these files.")
	}
}

func init() {
	rootCmd.AddCommand(transcodeCmd)

	transcodeCmd.Flags().StringArrayVarP(&transcodePaths, "path", "p", []string{}, "Path to transcode (can be specified multiple times)")
	transcodeCmd.Flags().StringVarP(&transcodeDbPath, "db", "d", "mediachef.db", "Path to SQLite database")
	transcodeCmd.Flags().BoolVar(&dryRun, "dry-run", false, "Show candidates without transcoding")
	transcodeCmd.Flags().BoolVar(&skipProcessed, "skip-processed", false, "Skip files already processed (replaced or skipped due to size)")

	// Threshold flags (matching Python script defaults)
	transcodeCmd.Flags().Float64Var(&threshold1080, "threshold-1080", 10.0, "Bitrate threshold for 1080p (Mbps)")
	transcodeCmd.Flags().Float64Var(&threshold720, "threshold-720", 5.0, "Bitrate threshold for 720p (Mbps)")
	transcodeCmd.Flags().Float64Var(&threshold576, "threshold-576", 3.0, "Bitrate threshold for 576p (Mbps)")

	// Other filters
	transcodeCmd.Flags().Float64Var(&minDuration, "min-duration", 180.0, "Minimum duration in seconds")
	transcodeCmd.Flags().BoolVar(&includeHDR, "include-hdr", false, "Include HDR files (default: skip HDR)")
	transcodeCmd.Flags().Float64Var(&minSavingsPct, "min-savings-pct", 10.0, "Minimum savings percentage")
	transcodeCmd.Flags().Float64Var(&minSavingsMiB, "min-savings-mib", 200.0, "Minimum savings in MiB")

	// Encoding parameters
	transcodeCmd.Flags().IntVar(&cq1080, "cq-1080", 19, "CQ value for 1080p+ (lower = better quality)")
	transcodeCmd.Flags().IntVar(&cq720, "cq-720", 20, "CQ value for 720p and below")
	transcodeCmd.Flags().IntVar(&verifySeconds, "verify-seconds", 10, "Seconds to decode for smoke test (0 to disable)")
	transcodeCmd.Flags().BoolVar(&useGPUDecode, "gpu-decode", true, "Attempt GPU decode (fallback to CPU)")
	
	// Worker pool parameters
	transcodeCmd.Flags().IntVarP(&workers, "workers", "w", 2, "Number of concurrent transcoding workers")
	transcodeCmd.Flags().StringVar(&stagingDir, "staging-dir", "~/.mediachef/tmp", "SSD staging directory for transcoding")
}
