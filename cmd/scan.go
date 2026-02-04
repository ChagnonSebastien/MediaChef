package cmd

import (
	"MediaChef/internal/analyzer"
	"MediaChef/internal/database"
	"MediaChef/internal/scanner"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

var (
	scanPaths []string
	dbPath    string
)

var scanCmd = &cobra.Command{
	Use:   "scan",
	Short: "Scan video files and cache metadata",
	Long: `Scan walks specified paths, probes video files with ffprobe, 
and caches the results in a SQLite database for later analysis.`,
	Run: runScan,
}

func runScan(cmd *cobra.Command, args []string) {
	if len(scanPaths) == 0 {
		slog.Error("no paths specified, use --path flag")
		os.Exit(1)
	}

	// Open database
	db, err := database.Open(dbPath)
	if err != nil {
		slog.Error("failed to open database", "error", err)
		os.Exit(1)
	}
	defer db.Close()

	slog.Info("Starting scan", "paths", scanPaths, "database", dbPath)

	var (
		probed  int
		cached  int
		errors  int
		skipped int
	)

	walker := scanner.FileWalker{Paths: scanPaths}

	for item := range walker.Walk() {
		// Handle walk errors
		if item.Err != nil {
			slog.Warn("walk error", "path", item.Path, "error", item.Err)
			errors++
			continue
		}

		// Skip directories
		if item.DirEntry.IsDir() {
			continue
		}

		// Check if it's a video file
		decision, err := scanner.VideoFilesOnly(item.Path)
		if err != nil {
			slog.Debug("error checking file", "path", item.Path, "error", err)
			continue
		}
		if decision.Result {
			// Result=true means exclude (not a video file)
			skipped++
			continue
		}

		// Check if we need to re-probe (file changed or not in DB)
		fileInfo, err := os.Stat(item.Path)
		if err != nil {
			slog.Debug("failed to stat file", "path", item.Path, "error", err)
			errors++
			continue
		}

		needsProbe := true
		if existing, err := db.GetFile(item.Path); err == nil && existing != nil {
			// File is in DB, check if it changed
			if existing.FileModifiedAt.Equal(fileInfo.ModTime()) && existing.SizeBytes == fileInfo.Size() {
				needsProbe = false
			}
		}

		if !needsProbe {
			cached++
			continue
		}

		// Probe the file
		slog.Info("probing", "path", item.Path)
		result, err := analyzer.Probe(item.Path)
		if err != nil {
			slog.Warn("probe failed", "path", item.Path, "error", err)
			errors++
			continue
		}

		// Store in database
		meta := &database.FileMetadata{
			Path:           result.Path,
			SizeBytes:      result.SizeBytes,
			DurationSec:    result.DurationSec,
			Width:          result.Width,
			Height:         result.Height,
			Codec:          result.Codec,
			PixFmt:         result.PixFmt,
			BitrateMbps:    result.BitrateMbps,
			IsHDR:          result.IsHDR,
			LastProbedAt:   time.Now(),
			FileModifiedAt: result.FileModifiedAt,
		}

		if err := db.UpsertFile(meta); err != nil {
			slog.Error("failed to store metadata", "path", item.Path, "error", err)
			errors++
			continue
		}

		// Log the probe
		if err := db.AddLogEntry(&database.LogEntry{
			Path:   item.Path,
			Action: "PROBED",
		}); err != nil {
			slog.Warn("failed to log probe", "path", item.Path, "error", err)
		}

		probed++

		// Progress indicator
		if (probed+cached)%100 == 0 {
			slog.Info("progress", "probed", probed, "cached", cached, "errors", errors)
		}
	}

	// Get final statistics
	stats, err := db.GetStats()
	if err != nil {
		slog.Error("failed to get statistics", "error", err)
		os.Exit(1)
	}

	// Print summary
	fmt.Println("\n" + strings.Repeat("=", 80))
	fmt.Printf("Scan complete!\n\n")
	fmt.Printf("  Probed: %d | Cached: %d | Errors: %d | Skipped: %d\n\n", probed, cached, errors, skipped)
	fmt.Printf("Database Summary:\n")
	fmt.Printf("  Total Files: %d\n", stats.TotalFiles)
	fmt.Printf("  Total Size:  %.2f GB\n", stats.TotalSizeGB)
	fmt.Printf("  Avg Bitrate: %.1f Mbps\n\n", stats.AvgBitrateMbps)

	if len(stats.ByResolution) > 0 {
		fmt.Printf("By Resolution:\n")
		// Print in order: 2160p, 1080p, 720p, 576p, low
		for _, bucket := range []string{"2160p", "1080p", "720p", "576p", "low"} {
			if s, ok := stats.ByResolution[bucket]; ok {
				fmt.Printf("  %-6s: %4d files | %7.2f GB | avg %.1f Mbps\n",
					bucket, s.Count, s.TotalSizeGB, s.AvgBitrateMbps)
			}
		}
	}

	fmt.Println(strings.Repeat("=", 80))
	fmt.Printf("\nDatabase: %s\n", dbPath)
}

func init() {
	rootCmd.AddCommand(scanCmd)
	scanCmd.Flags().StringArrayVarP(&scanPaths, "path", "p", []string{}, "Path to scan (can be specified multiple times)")
	scanCmd.Flags().StringVarP(&dbPath, "db", "d", "mediachef.db", "Path to SQLite database")
}
