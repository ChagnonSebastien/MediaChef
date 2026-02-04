package worker

import (
	"MediaChef/internal/database"
	"MediaChef/internal/encoder"
	"MediaChef/internal/replacer"
	"MediaChef/internal/validator"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
)

// Job represents a file transcoding job
type Job struct {
	Path          string
	SizeBytes     int64
	DurationSec   float64
	Height        int
	PixFmt        string
	OriginalPath  string  // Original location
	StagedPath    string  // Path on SSD (~/.mediachef/tmp)
	TempPath      string  // Encoded output on SSD
	BackupPath    string  // Backup location (same as original)
}

// JobResult represents the outcome of a job
type JobResult struct {
	Job           *Job
	Success       bool
	Skipped       bool
	Failed        bool
	SavingsBytes  int64
	SavingsPct    float64
	OutputSize    int64
	UsedGPUDecode bool
	Error         error
	SkipReason    string
}

// PoolConfig contains configuration for the worker pool
type PoolConfig struct {
	NumTranscoders  int
	StagingDir      string
	CQ1080          int
	CQ720           int
	VerifySeconds   int
	UseGPUDecode    bool
	MinSavingsPct   float64
	MinSavingsMiB   float64
	DB              *database.DB
}

// Pool manages the worker pool
type Pool struct {
	config            PoolConfig
	pendingJobs       chan *Job
	stagingSlots      chan struct{}      // Semaphore for max files on SSD
	readyToTranscode  chan *Job
	transcodeComplete chan *JobResult
	results           chan *JobResult
	wg                sync.WaitGroup
	transcodersWg     sync.WaitGroup     // Track transcoding workers
	stopOnce          sync.Once
}

// NewPool creates a new worker pool
func NewPool(config PoolConfig) *Pool {
	return &Pool{
		config:           config,
		pendingJobs:      make(chan *Job, 100),
		stagingSlots:     make(chan struct{}, config.NumTranscoders), // N slots
		readyToTranscode: make(chan *Job, config.NumTranscoders),
		transcodeComplete: make(chan *JobResult, config.NumTranscoders),
		results:          make(chan *JobResult, 100),
	}
}

// Start starts all workers
func (p *Pool) Start() error {
	// Ensure staging directory exists
	if err := os.MkdirAll(p.config.StagingDir, 0755); err != nil {
		return fmt.Errorf("failed to create staging directory: %w", err)
	}

	// Start mover worker (single worker to prevent HDD seeking)
	p.wg.Add(1)
	go p.moverWorker()

	// Start transcoding workers (N workers)
	for i := 0; i < p.config.NumTranscoders; i++ {
		p.wg.Add(1)
		p.transcodersWg.Add(1)
		go p.transcodingWorker(i)
	}

	// Close transcodeComplete channel when all transcoding workers are done
	go func() {
		p.transcodersWg.Wait()
		close(p.transcodeComplete)
	}()

	return nil
}

// Submit adds a job to the pool
func (p *Pool) Submit(job *Job) {
	// Set up paths
	filename := filepath.Base(job.Path)
	job.OriginalPath = job.Path
	job.StagedPath = filepath.Join(p.config.StagingDir, filename)
	job.TempPath = filepath.Join(p.config.StagingDir, ".tmp"+filename)
	job.BackupPath = job.Path + ".bak"

	p.pendingJobs <- job
}

// Close signals no more jobs will be submitted
func (p *Pool) Close() {
	p.stopOnce.Do(func() {
		close(p.pendingJobs)
	})
}

// Wait waits for all jobs to complete and returns the results channel
func (p *Pool) Wait() <-chan *JobResult {
	go func() {
		p.wg.Wait()
		close(p.results)
	}()
	return p.results
}

// moverWorker handles moving files to/from the SSD staging area
// This is a single worker to prevent HDD needle thrashing
func (p *Pool) moverWorker() {
	defer p.wg.Done()
	
	var movingWg sync.WaitGroup
	
	// Handle copying files TO staging area (copy, not move - keep original)
	movingWg.Add(1)
	go func() {
		defer movingWg.Done()
		defer close(p.readyToTranscode)
		for job := range p.pendingJobs {
			// Acquire a staging slot (blocks if N files already on SSD)
			p.stagingSlots <- struct{}{}
			
			slog.Info("Copying file to SSD staging area",
				"from", job.OriginalPath,
				"to", job.StagedPath,
			)
			
			// Copy file to staging area (keep original in place)
			if err := p.copyFile(job.OriginalPath, job.StagedPath); err != nil {
				slog.Error("failed to copy file to staging", "path", job.OriginalPath, "error", err)
				<-p.stagingSlots // Release slot
				p.results <- &JobResult{
					Job:     job,
					Failed:  true,
					Error:   fmt.Errorf("failed to stage file: %w", err),
				}
				continue
			}
			
			// Signal file is ready for transcoding
			p.readyToTranscode <- job
		}
	}()
	
	// Handle moving files FROM staging area (back to original location)
	movingWg.Add(1)
	go func() {
		defer movingWg.Done()
		for result := range p.transcodeComplete {
			if result.Failed || result.Skipped {
				// Just remove the staged file and release slot
				slog.Info("Cleaning up staged file", "path", result.Job.StagedPath)
				os.Remove(result.Job.StagedPath)
				os.Remove(result.Job.TempPath)
				<-p.stagingSlots // Release slot
				p.results <- result
				continue
			}
			
			// Move encoded file back to original location and do atomic swap
			slog.Info("Moving encoded file back to original location",
				"from", result.Job.TempPath,
				"to", result.Job.OriginalPath,
			)
			
			// Check for existing backup file
			if _, err := os.Stat(result.Job.BackupPath); err == nil {
				slog.Warn("backup file exists, skipping", "path", result.Job.BackupPath)
				os.Remove(result.Job.StagedPath)
				os.Remove(result.Job.TempPath)
				<-p.stagingSlots // Release slot
				result.Failed = true
				result.Error = fmt.Errorf("backup file already exists")
				p.results <- result
				continue
			}
			
			// Atomic replacement:
			// 1. Move encoded temp to final location on original disk
			tempOnOriginalDisk := result.Job.OriginalPath + ".newtmp"
			if err := p.moveFile(result.Job.TempPath, tempOnOriginalDisk); err != nil {
				slog.Error("failed to move encoded file back", "error", err)
				os.Remove(result.Job.StagedPath)
				os.Remove(result.Job.TempPath)
				<-p.stagingSlots // Release slot
				result.Failed = true
				result.Error = fmt.Errorf("failed to move encoded file: %w", err)
				p.results <- result
				continue
			}
			
			// 2. Do atomic swap using rename
			if err := replacer.TransactionalReplace(result.Job.OriginalPath, tempOnOriginalDisk, result.Job.BackupPath); err != nil {
				slog.Error("failed to replace file", "path", result.Job.OriginalPath, "error", err)
				os.Remove(tempOnOriginalDisk)
				os.Remove(result.Job.StagedPath)
				<-p.stagingSlots // Release slot
				result.Failed = true
				result.Error = fmt.Errorf("failed to replace file: %w", err)
				p.results <- result
				continue
			}
			
			// 3. Remove backup after successful replacement
			if err := replacer.RemoveBackup(result.Job.BackupPath); err != nil {
				slog.Warn("failed to remove backup", "path", result.Job.BackupPath, "error", err)
			}
			
			// 4. Clean up staged original
			os.Remove(result.Job.StagedPath)
			
			// 5. Release staging slot
			<-p.stagingSlots
			
			slog.Info("Successfully replaced file", "path", result.Job.OriginalPath)
			p.results <- result
		}
	}()
	
	movingWg.Wait()
}

// transcodingWorker handles the actual transcoding
func (p *Pool) transcodingWorker(id int) {
	defer p.wg.Done()
	defer p.transcodersWg.Done()
	
	for job := range p.readyToTranscode {
		slog.Info("Starting transcode", "worker", id, "path", job.StagedPath)
		
		result := &JobResult{
			Job: job,
		}
		
		// Encode
		encodeResult := encoder.Encode(encoder.EncodeOptions{
			InputPath:    job.StagedPath,
			OutputPath:   job.TempPath,
			Height:       job.Height,
			PixFmt:       job.PixFmt,
			UseGPUDecode: p.config.UseGPUDecode,
			CQ1080:       p.config.CQ1080,
			CQ720:        p.config.CQ720,
		})
		
		if !encodeResult.Success {
			slog.Error("encoding failed", "worker", id, "path", job.StagedPath, "error", encodeResult.Error)
			result.Failed = true
			result.Error = encodeResult.Error
			
			// Log failure
			_ = p.config.DB.AddLogEntry(&database.LogEntry{
				Path:   job.OriginalPath,
				Action: "FAILED",
				Error:  stringPtr(encodeResult.Error.Error()),
			})
			
			p.transcodeComplete <- result
			continue
		}
		
		result.OutputSize = encodeResult.OutputSize
		result.UsedGPUDecode = encodeResult.UsedGPUDecode
		
		slog.Info("Encoding complete", "worker", id, "path", job.StagedPath,
			"original_size", job.SizeBytes, "new_size", encodeResult.OutputSize)
		
		// Validate
		valResult := validator.Validate(job.StagedPath, job.TempPath, job.DurationSec, p.config.VerifySeconds)
		if !valResult.Valid {
			slog.Error("validation failed", "worker", id, "path", job.StagedPath,
				"duration_match", valResult.DurationMatch,
				"has_video", valResult.HasVideoStream,
				"smoke_test", valResult.SmokeTestPassed)
			
			result.Failed = true
			result.Error = fmt.Errorf("validation failed")
			
			// Log failure
			_ = p.config.DB.AddLogEntry(&database.LogEntry{
				Path:   job.OriginalPath,
				Action: "FAILED",
				Reason: stringPtr("validation failed"),
			})
			
			p.transcodeComplete <- result
			continue
		}
		
		// Check savings
		meetsThreshold, savingsPct, savingsMiB := validator.CheckSavings(
			job.SizeBytes, encodeResult.OutputSize, p.config.MinSavingsPct, p.config.MinSavingsMiB)
		
		if !meetsThreshold {
			slog.Info("Skipping file - below savings threshold", "worker", id,
				"path", job.StagedPath, "savings_pct", savingsPct, "savings_mib", savingsMiB)
			
			result.Skipped = true
			result.SkipReason = fmt.Sprintf("below savings threshold (%.1f%%, %.1f MiB)", savingsPct, savingsMiB)
			
			// Log skip
			_ = p.config.DB.AddLogEntry(&database.LogEntry{
				Path:         job.OriginalPath,
				Action:       "SKIPPED",
				OldSizeBytes: &job.SizeBytes,
				NewSizeBytes: &encodeResult.OutputSize,
				Reason:       stringPtr("below savings threshold"),
			})
			
			p.transcodeComplete <- result
			continue
		}
		
		// Success
		result.Success = true
		result.SavingsBytes = job.SizeBytes - encodeResult.OutputSize
		result.SavingsPct = savingsPct
		
		slog.Info("Transcode successful", "worker", id, "path", job.StagedPath,
			"savings_pct", savingsPct, "savings_mib", savingsMiB)
		
		// Log success (will be finalized after move)
		gpuDecode := encodeResult.UsedGPUDecode
		_ = p.config.DB.AddLogEntry(&database.LogEntry{
			Path:          job.OriginalPath,
			Action:        "REPLACED",
			OldSizeBytes:  &job.SizeBytes,
			NewSizeBytes:  &encodeResult.OutputSize,
			SavingsBytes:  &result.SavingsBytes,
			SavingsPct:    &savingsPct,
			GPUDecodeUsed: &gpuDecode,
		})
		
		p.transcodeComplete <- result
	}
}

// copyFile copies a file from src to dst (keeps source intact)
func (p *Pool) copyFile(src, dst string) error {
	srcFile, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("failed to open source file: %w", err)
	}
	defer srcFile.Close()
	
	dstFile, err := os.Create(dst)
	if err != nil {
		return fmt.Errorf("failed to create destination file: %w", err)
	}
	defer dstFile.Close()
	
	// Copy file
	if _, err := io.Copy(dstFile, srcFile); err != nil {
		os.Remove(dst)
		return fmt.Errorf("failed to copy file: %w", err)
	}
	
	// Sync to disk
	if err := dstFile.Sync(); err != nil {
		os.Remove(dst)
		return fmt.Errorf("failed to sync file: %w", err)
	}
	
	return nil
}

// moveFile moves a file from src to dst using copy+delete (works across filesystems)
func (p *Pool) moveFile(src, dst string) error {
	// Try rename first (fast if same filesystem)
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	
	// Rename failed (probably different filesystems), do copy+delete
	if err := p.copyFile(src, dst); err != nil {
		return err
	}
	
	// Remove source after successful copy
	if err := os.Remove(src); err != nil {
		// File copied but source removal failed - this is not critical
		slog.Warn("copied file but failed to remove source", "src", src, "error", err)
	}
	
	return nil
}

func stringPtr(s string) *string {
	return &s
}
