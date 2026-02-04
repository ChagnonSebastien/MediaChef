package replacer

import (
	"fmt"
	"os"
	"path/filepath"
)

// TransactionalReplace atomically replaces a file using rename operations
// Process: original -> backup, temp -> original
// Rolls back if the second rename fails
func TransactionalReplace(originalPath, tempPath, backupPath string) error {
	// Check that temp file exists
	if _, err := os.Stat(tempPath); err != nil {
		return fmt.Errorf("temp file not found: %w", err)
	}

	// Check that backup path doesn't exist
	if _, err := os.Stat(backupPath); err == nil {
		return fmt.Errorf("backup file already exists: %s", backupPath)
	}

	// Step 1: Rename original to backup
	if err := os.Rename(originalPath, backupPath); err != nil {
		return fmt.Errorf("failed to create backup: %w", err)
	}

	// Step 2: Rename temp to original
	if err := os.Rename(tempPath, originalPath); err != nil {
		// Rollback: restore original from backup
		if rollbackErr := os.Rename(backupPath, originalPath); rollbackErr != nil {
			return fmt.Errorf("failed to rename temp AND rollback failed: %w (rollback error: %v)", err, rollbackErr)
		}
		return fmt.Errorf("failed to rename temp to original: %w (rolled back)", err)
	}

	return nil
}

// CleanupTemp removes a temporary file if it exists
func CleanupTemp(path string) error {
	if _, err := os.Stat(path); err == nil {
		return os.Remove(path)
	}
	return nil
}

// RemoveBackup removes a backup file after successful replacement
func RemoveBackup(path string) error {
	return os.Remove(path)
}

// EnsureDir ensures a directory exists for a file path
func EnsureDir(filePath string) error {
	dir := filepath.Dir(filePath)
	return os.MkdirAll(dir, 0755)
}
