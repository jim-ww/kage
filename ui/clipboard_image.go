package ui

import (
	"bytes"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/atotto/clipboard"

	"github.com/jim-ww/kage/ui/event"
)

// errNoImage is readClipboardImage's error for a clipboard without an image.
var errNoImage = errors.New("no image on clipboard")

// Swapped out by tests.
var (
	readClipboardImageFn  = readClipboardImage
	readClipboardText     = clipboard.ReadAll
	writeClipboardText    = clipboard.WriteAll
	writeClipboardImageFn = writeClipboardImageData
)

// writeClipboardImageData puts data, an image of type mimeType, on the
// system clipboard. wl-copy and xclip stay behind to serve it, detached so
// it outlives kage.
func writeClipboardImageData(data []byte, mimeType string) error {
	var cmd *exec.Cmd
	switch {
	case os.Getenv("WAYLAND_DISPLAY") != "":
		if _, err := exec.LookPath("wl-copy"); err != nil {
			return fmt.Errorf("wl-copy not found (install wl-clipboard)")
		}
		cmd = exec.Command("wl-copy", "--type", mimeType)
	case os.Getenv("DISPLAY") != "":
		if _, err := exec.LookPath("xclip"); err != nil {
			return fmt.Errorf("xclip not found")
		}
		cmd = exec.Command("xclip", "-selection", "clipboard", "-t", mimeType, "-i")
	default:
		return fmt.Errorf("no Wayland or X11 display detected")
	}
	// No output captured: the process left serving the clipboard would
	// hold the pipe open, and Run wait on it.
	cmd.Stdin = bytes.NewReader(data)
	cmd.SysProcAttr = detachedSysProcAttr()
	return cmd.Run()
}

// copyImageFile puts the image at path on the clipboard.
func copyImageFile(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return writeClipboardImageFn(data, imageMIMEType(path, data))
}

// imageMIMEType is the type of the image at path holding data: by its
// content, else by its name (an SVG sniffs as text).
func imageMIMEType(path string, data []byte) string {
	if t := http.DetectContentType(data); strings.HasPrefix(t, "image/") {
		return t
	}
	if t, _, err := mime.ParseMediaType(mime.TypeByExtension(filepath.Ext(path))); err == nil && strings.HasPrefix(t, "image/") {
		return t
	}
	return "application/octet-stream"
}

// readClipboardImage fetches raw image bytes directly from the system
// clipboard, bypassing the terminal entirely: terminals only paste text, and
// one that pastes binary runs it through the same escape-sequence parser
// as keystrokes, mangling it.
func readClipboardImage() ([]byte, error) {
	switch {
	case os.Getenv("WAYLAND_DISPLAY") != "":
		return readClipboardImageWayland()
	case os.Getenv("DISPLAY") != "":
		return readClipboardImageX11()
	default:
		return nil, fmt.Errorf("no Wayland or X11 display detected")
	}
}

func readClipboardImageWayland() ([]byte, error) {
	if _, err := exec.LookPath("wl-paste"); err != nil {
		return nil, fmt.Errorf("wl-paste not found (install wl-clipboard)")
	}
	types, err := exec.Command("wl-paste", "--list-types").Output()
	if err != nil {
		return nil, fmt.Errorf("listing clipboard types: %w", err)
	}
	mimeType, ok := firstImageMIMEType(string(types))
	if !ok {
		return nil, errNoImage
	}
	out, err := exec.Command("wl-paste", "-t", mimeType, "-n").Output()
	if err != nil {
		return nil, fmt.Errorf("reading clipboard image: %w", err)
	}
	return out, nil
}

func readClipboardImageX11() ([]byte, error) {
	if _, err := exec.LookPath("xclip"); err != nil {
		return nil, fmt.Errorf("xclip not found")
	}
	targets, err := exec.Command("xclip", "-selection", "clipboard", "-t", "TARGETS", "-o").Output()
	if err != nil {
		return nil, fmt.Errorf("listing clipboard targets: %w", err)
	}
	mimeType, ok := firstImageMIMEType(string(targets))
	if !ok {
		return nil, errNoImage
	}
	out, err := exec.Command("xclip", "-selection", "clipboard", "-t", mimeType, "-o").Output()
	if err != nil {
		return nil, fmt.Errorf("reading clipboard image: %w", err)
	}
	return out, nil
}

// firstImageMIMEType picks the first "image/*" line out of a newline-listed
// set of MIME types (wl-paste --list-types / xclip -t TARGETS output),
// preferring gif (an animation is often offered beside a png of its first
// frame, which would lose it), then png since it's lossless and universally
// supported.
func firstImageMIMEType(list string) (string, bool) {
	var first string
	hasPNG := false
	for _, line := range strings.Split(list, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "image/") {
			continue
		}
		if line == "image/gif" {
			return line, true
		}
		if line == "image/png" {
			hasPNG = true
		}
		if first == "" {
			first = line
		}
	}
	if hasPNG {
		return "image/png", true
	}
	return first, first != ""
}

// writeClipboardImage saves clipboard image bytes to a temp file, sniffing
// the extension from content so it opens in the right viewer.
func writeClipboardImage(data []byte) (string, error) {
	mimeType := http.DetectContentType(data)
	ext := ".bin"
	if exts, err := mime.ExtensionsByType(mimeType); err == nil && len(exts) > 0 {
		ext = exts[0]
	}
	path := filepath.Join(os.TempDir(), "kage-clipboard-"+time.Now().Format("20060102-150405.000")+ext)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return "", err
	}
	return path, nil
}

// pasteClipboard is the compose box's paste key: the clipboard's image,
// staged as an attachment, if it holds one, else its text: long text is
// staged as a file, the rest handed on as a bracketed paste so it's handled
// the same (file paths staged, short text typed). The image wins when both
// are offered: a browser's "copy image" adds the image's URL as text.
func pasteClipboard() Msg {
	msg := pasteClipboardImage()
	res, ok := msg.(clipboardPasteResultMsg)
	if !ok || res.err == nil {
		return msg
	}
	if text, err := readClipboardText(); err == nil && text != "" {
		if _, files := droppedFilePaths(text); !files && len(text) > pasteAsFileThreshold {
			path, err := writePasteAsFile(text)
			return clipboardPasteResultMsg{path: path, err: err}
		}
		return event.Paste{Content: text}
	}
	if errors.Is(res.err, errNoImage) {
		res.err = errors.New("clipboard is empty")
	}
	return res
}

// pasteClipboardText is the plain-text paste key, for terminals that pass it
// on: the clipboard's text as the bracketed paste other terminals make of
// that key themselves, else what the paste key does.
func pasteClipboardText() Msg {
	if text, err := readClipboardText(); err == nil && text != "" {
		return event.Paste{Content: text}
	}
	return pasteClipboard()
}

// pasteClipboardImage stages the clipboard's image, for a bracketed paste
// that came empty: the terminal's own paste key with no text on the
// clipboard.
func pasteClipboardImage() Msg {
	data, err := readClipboardImageFn()
	if err != nil {
		return clipboardPasteResultMsg{err: err}
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return clipboardPasteResultMsg{err: errNoImage}
	}
	path, err := writeClipboardImage(data)
	if err != nil {
		return clipboardPasteResultMsg{err: err}
	}
	return clipboardPasteResultMsg{path: path}
}

// clipboardPasteResultMsg is a clipboard image saved to path to be staged,
// or why it couldn't be.
type clipboardPasteResultMsg struct {
	path string
	err  error
}
