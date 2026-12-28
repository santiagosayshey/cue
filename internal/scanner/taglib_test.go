package scanner_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/santiagosayshey/cue/internal/scanner"
)

func TestTaglibReaderReadsFLACMultiValueTagsAndPropertiesReadOnly(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	fixturePath := filepath.Join("..", "..", "tests", "fixtures", "silent.flac")

	beforeStat, err := os.Stat(fixturePath)
	if err != nil {
		t.Fatalf("stat fixture: %v", err)
	}
	beforeBytes, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatalf("read fixture bytes: %v", err)
	}

	reader := scanner.NewTaglibReader()
	meta, err := reader.Read(ctx, fixturePath)
	if err != nil {
		t.Fatalf("Read(%q) unexpected error: %v", fixturePath, err)
	}

	if got := meta.Tags["TITLE"]; !reflect.DeepEqual(got, []string{"Silent Track"}) {
		t.Errorf("Tags[TITLE] = %v, want [Silent Track]", got)
	}
	if got := meta.Tags["ALBUM"]; !reflect.DeepEqual(got, []string{"Test Album"}) {
		t.Errorf("Tags[ALBUM] = %v, want [Test Album]", got)
	}
	if got := meta.Tags["ARTIST"]; !reflect.DeepEqual(got, []string{"Artist One", "Artist Two"}) {
		t.Errorf("Tags[ARTIST] = %v, want [Artist One Artist Two]", got)
	}
	if got := meta.Tags["GENRE"]; !reflect.DeepEqual(got, []string{"Ambient", "Drone"}) {
		t.Errorf("Tags[GENRE] = %v, want [Ambient Drone]", got)
	}

	if meta.Duration <= 0 {
		t.Errorf("Duration = %v, want > 0", meta.Duration)
	}
	if meta.SampleRate != 44100 {
		t.Errorf("SampleRate = %d, want 44100", meta.SampleRate)
	}
	if meta.Channels != 2 {
		t.Errorf("Channels = %d, want 2", meta.Channels)
	}
	if meta.Format == "" {
		t.Error("Format is empty, want non-empty format")
	}

	afterStat, err := os.Stat(fixturePath)
	if err != nil {
		t.Fatalf("stat fixture after read: %v", err)
	}
	if !beforeStat.ModTime().Equal(afterStat.ModTime()) {
		t.Errorf("fixture mtime changed: before=%v after=%v", beforeStat.ModTime(), afterStat.ModTime())
	}
	afterBytes, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatalf("read fixture bytes after read: %v", err)
	}
	if !bytes.Equal(beforeBytes, afterBytes) {
		t.Error("fixture bytes were modified during read")
	}
}

func TestTaglibReaderReadsMP3TagsAndProperties(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	fixturePath := filepath.Join("..", "..", "tests", "fixtures", "silent.mp3")

	reader := scanner.NewTaglibReader()
	meta, err := reader.Read(ctx, fixturePath)
	if err != nil {
		t.Fatalf("Read(%q) unexpected error: %v", fixturePath, err)
	}

	if got := meta.Tags["TITLE"]; !reflect.DeepEqual(got, []string{"Silent MP3"}) {
		t.Errorf("Tags[TITLE] = %v, want [Silent MP3]", got)
	}
	if got := meta.Tags["ARTIST"]; !reflect.DeepEqual(got, []string{"Artist One"}) {
		t.Errorf("Tags[ARTIST] = %v, want [Artist One]", got)
	}
	if meta.Duration <= 0 {
		t.Errorf("Duration = %v, want > 0", meta.Duration)
	}
	if meta.SampleRate != 44100 {
		t.Errorf("SampleRate = %d, want 44100", meta.SampleRate)
	}
	if meta.Channels != 2 {
		t.Errorf("Channels = %d, want 2", meta.Channels)
	}
	if meta.BitRate == 0 {
		t.Error("BitRate = 0, want > 0")
	}
}
