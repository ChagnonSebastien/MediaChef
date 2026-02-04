package scanner

import (
	"os"
	"path/filepath"
	"strings"
)

type Decision struct {
	Result bool
	Reason string
}

func VideoFilesOnly(path string) (*Decision, error) {
	fileInfo, err := os.Stat(path)
	if err != nil {
		return nil, err
	}

	// Don't exclude directories
	if fileInfo.IsDir() {
		return &Decision{
			Result: false,
			Reason: "Directory",
		}, nil
	}

	// Common video file extensions
	videoExtensions := []string{
		".mp4", ".mkv", ".avi", ".mov", ".wmv", ".flv", ".webm",
		".m4v", ".mpg", ".mpeg", ".3gp", ".ogv", ".ts", ".m2ts",
	}

	ext := strings.ToLower(filepath.Ext(path))
	for _, videoExt := range videoExtensions {
		if ext == videoExt {
			return &Decision{
				Result: false,
				Reason: "Video file",
			}, nil
		}
	}

	return &Decision{
		Result: true,
		Reason: "Not a video file",
	}, nil
}
