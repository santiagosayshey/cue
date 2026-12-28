package scanner

import (
	"context"
	"fmt"
	"time"

	"go.senan.xyz/taglib"
)

// AudioMetadata holds normalized read-only tags and stream properties from an audio file.
type AudioMetadata struct {
	Tags       map[string][]string
	Format     string
	Duration   time.Duration
	BitRate    uint
	SampleRate uint
	BitDepth   uint
	Channels   uint
}

// TagReader extracts metadata and audio properties without mutating the underlying file.
type TagReader interface {
	Read(ctx context.Context, path string) (AudioMetadata, error)
}

// TaglibReader implements TagReader via pure-Go WASM TagLib (go.senan.xyz/taglib).
type TaglibReader struct{}

// NewTaglibReader constructs a read-only TaglibReader.
func NewTaglibReader() *TaglibReader {
	return &TaglibReader{}
}

// Read extracts tags and audio stream properties from path using read-only WASI mounts.
func (r *TaglibReader) Read(ctx context.Context, path string) (AudioMetadata, error) {
	if err := ctx.Err(); err != nil {
		return AudioMetadata{}, fmt.Errorf("tag read canceled: %w", err)
	}

	tags, err := taglib.ReadTags(path)
	if err != nil {
		return AudioMetadata{}, fmt.Errorf("read tags %q: %w", path, err)
	}

	props, err := taglib.ReadProperties(path)
	if err != nil {
		return AudioMetadata{}, fmt.Errorf("read properties %q: %w", path, err)
	}

	return AudioMetadata{
		Tags:       tags,
		Format:     props.Format,
		Duration:   props.Length,
		BitRate:    props.BitRate,
		SampleRate: props.SampleRate,
		BitDepth:   props.BitDepth,
		Channels:   props.Channels,
	}, nil
}
