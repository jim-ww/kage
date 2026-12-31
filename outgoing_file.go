package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/jim-ww/kage/ipc"
	"github.com/jim-ww/kage/photometa"
	"github.com/jim-ww/kage/ui"
)

// stripPhotoMetadata mirrors !cfg.StripPhotoMetadataDisabled - same
// reasoning as notifyEnabled.
var stripPhotoMetadata atomic.Bool

func init() { stripPhotoMetadata.Store(true) }

// maxStrippedPhoto is the largest photo read into memory to strip.
const maxStrippedPhoto = 256 << 20

// outgoingFile is a file as it's sent: a photo without its metadata.
type outgoingFile struct {
	io.ReadSeeker
	file *os.File
	name string
	size int64
	// modTime is the file's, zero for a stripped photo: it's when it was
	// taken.
	modTime time.Time
	// metadataKept is that it's a photo or video sent with its metadata,
	// though it should have been without.
	metadataKept bool
}

func (f *outgoingFile) Close() error { return f.file.Close() }

// openOutgoing opens the file at path to be sent.
func openOutgoing(path string) (*outgoingFile, error) {
	name := filepath.Base(path)
	// Before opening it: opening a pipe waits for its other end.
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", name)
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	f := &outgoingFile{ReadSeeker: file, file: file, name: name, size: info.Size(), modTime: info.ModTime()}
	if stripPhotoMetadata.Load() {
		if err := f.strip(); err != nil {
			file.Close()
			return nil, err
		}
	}
	return f, nil
}

// strip has f read without its metadata if it's a photo.
func (f *outgoingFile) strip() error {
	head := make([]byte, photometa.SniffLen)
	n, err := io.ReadFull(f.file, head)
	if err != nil && err != io.EOF && !errors.Is(err, io.ErrUnexpectedEOF) {
		return err
	}
	if _, err := f.file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	switch photometa.Sniff(head[:n]) {
	case photometa.Other:
		return nil
	case photometa.Kept:
		f.metadataKept = true
		return nil
	}
	if f.size > maxStrippedPhoto {
		f.metadataKept = true
		return nil
	}
	data, err := io.ReadAll(f.file)
	if err != nil {
		return err
	}
	stripped, err := photometa.Strip(data)
	if err != nil {
		slog.Info("photo's metadata not stripped", "path", f.file.Name(), "err", err)
		f.metadataKept = true
		_, err := f.file.Seek(0, io.SeekStart)
		return err
	}
	f.ReadSeeker, f.size, f.modTime = bytes.NewReader(stripped), int64(len(stripped)), time.Time{}
	return nil
}

// noticeMetadataKept tells the user if f went out with its metadata.
func (f *outgoingFile) noticeMetadataKept(srv *ipc.Server) {
	if f.metadataKept {
		broadcast(srv, ui.NoticeMsg{Text: f.name + " goes with its metadata, which may say where and when it was recorded: kage can't remove it"})
	}
}
