package report

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// extensions name the files a directory report copies by their media type.
var extensions = map[string]string{
	"image/png":        ".png",
	"image/jpeg":       ".jpg",
	"image/gif":        ".gif",
	"image/webp":       ".webp",
	"image/svg+xml":    ".svg",
	"video/mp4":        ".mp4",
	"video/webm":       ".webm",
	"video/quicktime":  ".mov",
	"audio/mpeg":       ".mp3",
	"audio/wave":       ".wav",
	"audio/mp4":        ".m4a",
	"audio/ogg":        ".ogg",
	"application/ogg":  ".ogg",
	"application/json": ".json",
	"text/plain":       ".txt",
	"application/pdf":  ".pdf",
}

// WriteDir writes the directory form of the HTML report: index.html, and
// every output and every file an input reads under files/, named by the
// hash of its content. Nothing is embedded, so the page stays small however
// many outputs there are, and the directory can be zipped and sent.
func WriteDir(dir string, r *Report) error {
	files := filepath.Join(dir, "files")
	if err := os.MkdirAll(files, 0o755); err != nil {
		return err
	}

	names := map[*File]string{}
	for _, f := range r.Files {
		data := f.Data()
		if f.Missing || data == nil {
			continue
		}

		name := fileName(f, data)
		path := filepath.Join(files, name)
		if _, err := os.Stat(path); err == nil {
			names[f] = name
			continue
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			return err
		}
		names[f] = name
	}

	var page bytes.Buffer
	h := HTML{Link: func(f *File) string {
		if name, ok := names[f]; ok {
			return "files/" + name
		}
		return ""
	}}
	if err := h.Write(&page, r); err != nil {
		return err
	}

	return os.WriteFile(filepath.Join(dir, "index.html"), page.Bytes(), 0o644)
}

// fileName is the content's SHA-256, then the extension its media type has,
// or the one an input's path has.
func fileName(f *File, data []byte) string {
	sum, ok := strings.CutPrefix(f.Ref, "sha256:")
	if !ok || f.Input {
		h := sha256.Sum256(data)
		sum = hex.EncodeToString(h[:])
	}

	ext := extensions[f.MediaType]
	if ext == "" && f.Input {
		ext = strings.ToLower(filepath.Ext(f.Ref))
	}
	if ext == "" {
		ext = ".bin"
	}

	return sum + ext
}
