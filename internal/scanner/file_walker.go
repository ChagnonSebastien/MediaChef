package scanner

import (
	"io/fs"
	"iter"
	"path/filepath"
)

type FileWalker struct {
	Paths []string
}

type WalkItem struct {
	Path     string
	DirEntry fs.DirEntry
	Err      error
}

func (fileWalker FileWalker) Walk() iter.Seq[WalkItem] {
	return func(yield func(WalkItem) bool) {
		for _, path := range fileWalker.Paths {
			err := filepath.WalkDir(path, func(subPath string, d fs.DirEntry, err error) error {
				if !yield(WalkItem{Path: subPath, DirEntry: d, Err: err}) {
					return fs.SkipAll
				}
				return nil
			})
			if err != nil && err != fs.SkipAll {
				yield(WalkItem{Path: path, DirEntry: nil, Err: err})
			}
		}
	}
}
