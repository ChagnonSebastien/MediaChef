package database

import (
	"database/sql"
	"fmt"
	"time"

	_ "modernc.org/sqlite"
)

type DB struct {
	conn *sql.DB
}

// Open opens or creates a SQLite database at the given path
func Open(path string) (*DB, error) {
	conn, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %w", err)
	}

	// Enable WAL mode for better concurrency
	if _, err := conn.Exec("PRAGMA journal_mode=WAL"); err != nil {
		conn.Close()
		return nil, fmt.Errorf("failed to enable WAL mode: %w", err)
	}

	// Enable foreign keys
	if _, err := conn.Exec("PRAGMA foreign_keys=ON"); err != nil {
		conn.Close()
		return nil, fmt.Errorf("failed to enable foreign keys: %w", err)
	}

	db := &DB{conn: conn}

	// Initialize schema
	if err := db.initSchema(); err != nil {
		conn.Close()
		return nil, fmt.Errorf("failed to initialize schema: %w", err)
	}

	return db, nil
}

func (db *DB) initSchema() error {
	_, err := db.conn.Exec(schemaSQL)
	if err != nil {
		return fmt.Errorf("failed to create schema: %w", err)
	}
	return nil
}

func (db *DB) Close() error {
	return db.conn.Close()
}

// GetConn returns the underlying database connection for custom queries
func (db *DB) GetConn() *sql.DB {
	return db.conn
}

// FileMetadata represents cached video file metadata
type FileMetadata struct {
	Path           string
	SizeBytes      int64
	DurationSec    float64
	Width          int
	Height         int
	Codec          string
	PixFmt         string
	BitrateMbps    float64
	IsHDR          bool
	LastProbedAt   time.Time
	FileModifiedAt time.Time
}

// UpsertFile inserts or updates file metadata
func (db *DB) UpsertFile(f *FileMetadata) error {
	query := `
		INSERT INTO files (
			path, size_bytes, duration_sec, width, height, codec, pix_fmt,
			bitrate_mbps, is_hdr, last_probed_at, file_modified_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(path) DO UPDATE SET
			size_bytes = excluded.size_bytes,
			duration_sec = excluded.duration_sec,
			width = excluded.width,
			height = excluded.height,
			codec = excluded.codec,
			pix_fmt = excluded.pix_fmt,
			bitrate_mbps = excluded.bitrate_mbps,
			is_hdr = excluded.is_hdr,
			last_probed_at = excluded.last_probed_at,
			file_modified_at = excluded.file_modified_at
	`

	_, err := db.conn.Exec(query,
		f.Path, f.SizeBytes, f.DurationSec, f.Width, f.Height, f.Codec, f.PixFmt,
		f.BitrateMbps, f.IsHDR, f.LastProbedAt, f.FileModifiedAt,
	)
	if err != nil {
		return fmt.Errorf("failed to upsert file: %w", err)
	}
	return nil
}

// GetFile retrieves file metadata by path
func (db *DB) GetFile(path string) (*FileMetadata, error) {
	query := `
		SELECT path, size_bytes, duration_sec, width, height, codec, pix_fmt,
		       bitrate_mbps, is_hdr, last_probed_at, file_modified_at
		FROM files
		WHERE path = ?
	`

	var f FileMetadata
	err := db.conn.QueryRow(query, path).Scan(
		&f.Path, &f.SizeBytes, &f.DurationSec, &f.Width, &f.Height, &f.Codec, &f.PixFmt,
		&f.BitrateMbps, &f.IsHDR, &f.LastProbedAt, &f.FileModifiedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get file: %w", err)
	}
	return &f, nil
}

// LogEntry represents a processing log entry
type LogEntry struct {
	Path          string
	Action        string
	OldSizeBytes  *int64
	NewSizeBytes  *int64
	SavingsBytes  *int64
	SavingsPct    *float64
	GPUDecodeUsed *bool
	Reason        *string
	Error         *string
}

// AddLogEntry adds a processing log entry
func (db *DB) AddLogEntry(e *LogEntry) error {
	query := `
		INSERT INTO processing_log (
			path, action, old_size_bytes, new_size_bytes, savings_bytes,
			savings_pct, gpu_decode_used, reason, error
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`

	_, err := db.conn.Exec(query,
		e.Path, e.Action, e.OldSizeBytes, e.NewSizeBytes, e.SavingsBytes,
		e.SavingsPct, e.GPUDecodeUsed, e.Reason, e.Error,
	)
	if err != nil {
		return fmt.Errorf("failed to add log entry: %w", err)
	}
	return nil
}

// Stats represents aggregate statistics
type Stats struct {
	TotalFiles    int
	TotalSizeGB   float64
	AvgBitrateMbps float64
	ByResolution  map[string]ResolutionStats
}

type ResolutionStats struct {
	Count        int
	TotalSizeGB  float64
	AvgBitrateMbps float64
}

// GetStats returns aggregate statistics from the database
func (db *DB) GetStats() (*Stats, error) {
	stats := &Stats{
		ByResolution: make(map[string]ResolutionStats),
	}

	// Overall stats
	query := `
		SELECT COUNT(*), COALESCE(SUM(size_bytes), 0), COALESCE(AVG(bitrate_mbps), 0)
		FROM files
	`
	var totalSize int64
	err := db.conn.QueryRow(query).Scan(&stats.TotalFiles, &totalSize, &stats.AvgBitrateMbps)
	if err != nil {
		return nil, fmt.Errorf("failed to get overall stats: %w", err)
	}
	stats.TotalSizeGB = float64(totalSize) / (1024 * 1024 * 1024)

	// Stats by resolution bucket
	bucketQuery := `
		SELECT 
			CASE 
				WHEN height >= 2160 THEN '2160p'
				WHEN height >= 1080 THEN '1080p'
				WHEN height >= 720 THEN '720p'
				WHEN height >= 576 THEN '576p'
				ELSE 'low'
			END as bucket,
			COUNT(*),
			COALESCE(SUM(size_bytes), 0),
			COALESCE(AVG(bitrate_mbps), 0)
		FROM files
		WHERE height IS NOT NULL
		GROUP BY bucket
	`

	rows, err := db.conn.Query(bucketQuery)
	if err != nil {
		return nil, fmt.Errorf("failed to get resolution stats: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var bucket string
		var count int
		var totalSize int64
		var avgBitrate float64

		if err := rows.Scan(&bucket, &count, &totalSize, &avgBitrate); err != nil {
			return nil, fmt.Errorf("failed to scan resolution stats: %w", err)
		}

		stats.ByResolution[bucket] = ResolutionStats{
			Count:        count,
			TotalSizeGB:  float64(totalSize) / (1024 * 1024 * 1024),
			AvgBitrateMbps: avgBitrate,
		}
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating resolution stats: %w", err)
	}

	return stats, nil
}

// GetProcessedPaths returns a set of paths that have been processed (REPLACED or SKIPPED due to size)
// This allows skipping files that don't need reprocessing
func (db *DB) GetProcessedPaths() (map[string]bool, error) {
	query := `
		SELECT DISTINCT path
		FROM processing_log
		WHERE action = 'REPLACED'
		   OR (action = 'SKIPPED' AND (
		       reason LIKE '%not_smaller%' 
		       OR reason LIKE '%below%threshold%'
		   ))
		ORDER BY timestamp DESC
	`

	rows, err := db.conn.Query(query)
	if err != nil {
		return nil, fmt.Errorf("failed to query processed paths: %w", err)
	}
	defer rows.Close()

	processed := make(map[string]bool)
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return nil, fmt.Errorf("failed to scan path: %w", err)
		}
		processed[path] = true
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating processed paths: %w", err)
	}

	return processed, nil
}
