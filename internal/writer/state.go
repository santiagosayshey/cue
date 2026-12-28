package writer

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/santiagosayshey/cue/internal/database/sqlcgen"
	"github.com/santiagosayshey/cue/internal/scanner"
)

// FileStateReader reads existing media_files states from cue.db for incremental scan diffing.
type FileStateReader struct {
	queries *sqlcgen.Queries
}

// NewFileStateReader constructs a read-only FileStateReader backed by cue.db's Read pool.
func NewFileStateReader(readDB *sql.DB) *FileStateReader {
	return &FileStateReader{queries: sqlcgen.New(readDB)}
}

// ListLibraryFiles returns the stored {size, mtime} map keyed by rel_path for libraryID.
func (r *FileStateReader) ListLibraryFiles(ctx context.Context, libraryID string) (map[string]scanner.FileState, error) {
	rows, err := r.queries.ListLibraryFileStates(ctx, libraryID)
	if err != nil {
		return nil, fmt.Errorf("list media_files for library %q: %w", libraryID, err)
	}

	out := make(map[string]scanner.FileState, len(rows))
	for _, row := range rows {
		out[row.RelPath] = scanner.FileState{
			SizeBytes: row.SizeBytes,
			MtimeNs:   row.MtimeNs,
		}
	}
	return out, nil
}
