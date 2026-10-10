package game

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

var (
	ErrPackageTooLarge   = errors.New("package exceeds the configured size limit")
	ErrPackageMalformed  = errors.New("package is not a readable zip archive")
	ErrUnsafePackagePath = errors.New("package contains an unsafe path")
	ErrEntryMissing      = errors.New("declared entry file is absent from the package")
	ErrEmptyPackage      = errors.New("package contains no files")
)

// Extraction describes an unpacked game bundle.
type Extraction struct {
	Manifest  Manifest
	Dir       string
	FileCount int
	TotalSize int64
	Hash      string
}

// Limits constrains what an upload may contain. Guards against zip bombs and
// pathological archives regardless of who uploaded them.
type Limits struct {
	MaxArchiveBytes   int64
	MaxTotalBytes     int64
	MaxFileCount      int
	MaxSingleFile     int64
	AllowedExtensions map[string]bool
}

func DefaultLimits(maxArchiveMB int) Limits {
	if maxArchiveMB <= 0 {
		maxArchiveMB = 200
	}
	archive := int64(maxArchiveMB) << 20
	return Limits{
		MaxArchiveBytes: archive,
		MaxTotalBytes:   archive * 4,
		MaxFileCount:    4000,
		MaxSingleFile:   archive,
		AllowedExtensions: map[string]bool{
			".html": true, ".htm": true, ".js": true, ".mjs": true, ".cjs": true,
			".css": true, ".json": true, ".map": true, ".txt": true, ".md": true,
			".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true,
			".svg": true, ".ico": true, ".avif": true, ".bmp": true,
			".woff": true, ".woff2": true, ".ttf": true, ".otf": true, ".eot": true,
			".mp3": true, ".ogg": true, ".wav": true, ".m4a": true, ".webm": true, ".mp4": true,
			".wasm": true, ".glb": true, ".gltf": true, ".bin": true, ".data": true,
		},
	}
}

// ExtractPackage validates and unpacks a game zip into destDir.
func ExtractPackage(archivePath, destDir string, limits Limits) (Extraction, error) {
	info, err := os.Stat(archivePath)
	if err != nil {
		return Extraction{}, err
	}
	if limits.MaxArchiveBytes > 0 && info.Size() > limits.MaxArchiveBytes {
		return Extraction{}, fmt.Errorf("%w: %d bytes > %d", ErrPackageTooLarge, info.Size(), limits.MaxArchiveBytes)
	}

	hash, err := fileHash(archivePath)
	if err != nil {
		return Extraction{}, err
	}

	reader, err := zip.OpenReader(archivePath)
	if err != nil {
		return Extraction{}, fmt.Errorf("%w: %s", ErrPackageMalformed, err.Error())
	}
	defer reader.Close()

	root, err := detectRoot(reader)
	if err != nil {
		return Extraction{}, err
	}

	manifestRaw, err := readManifest(reader, root)
	if err != nil {
		return Extraction{}, err
	}
	manifest, err := ParseManifest(manifestRaw)
	if err != nil {
		return Extraction{}, err
	}

	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return Extraction{}, err
	}

	var written int64
	var count int
	entryFound := false
	runtimeFiles := map[string]string{}
	if manifest.Runtime != nil {
		for _, artifact := range manifest.Runtime.Artifacts() {
			runtimeFiles[artifact.Path] = artifact.SHA256
		}
	}
	seen := map[string]bool{}

	for _, item := range reader.File {
		relative, skip, err := relativeName(item.Name, root)
		if err != nil {
			return Extraction{}, err
		}
		if skip {
			continue
		}
		if seen[relative] {
			return Extraction{}, fmt.Errorf("%w: duplicate path %s", ErrUnsafePackagePath, relative)
		}
		seen[relative] = true
		if item.FileInfo().IsDir() {
			if err := os.MkdirAll(filepath.Join(destDir, filepath.FromSlash(relative)), 0o755); err != nil {
				return Extraction{}, err
			}
			continue
		}
		if mode := item.Mode(); mode&os.ModeSymlink != 0 {
			return Extraction{}, fmt.Errorf("%w: symlink %q", ErrUnsafePackagePath, item.Name)
		}
		if extension := strings.ToLower(path.Ext(relative)); extension != "" &&
			limits.AllowedExtensions != nil && !limits.AllowedExtensions[extension] && runtimeFiles[relative] == "" {
			return Extraction{}, fmt.Errorf("%w: 不允许的文件类型 %s（%s）", ErrUnsafePackagePath, extension, relative)
		}
		count++
		if limits.MaxFileCount > 0 && count > limits.MaxFileCount {
			return Extraction{}, fmt.Errorf("%w: 文件数超过 %d", ErrPackageTooLarge, limits.MaxFileCount)
		}

		size, err := extractFile(item, filepath.Join(destDir, filepath.FromSlash(relative)), limits)
		if err != nil {
			return Extraction{}, err
		}
		written += size
		if limits.MaxTotalBytes > 0 && written > limits.MaxTotalBytes {
			return Extraction{}, fmt.Errorf("%w: 解压后体积超过 %d 字节", ErrPackageTooLarge, limits.MaxTotalBytes)
		}
		if relative == manifest.Entry {
			entryFound = true
		}
	}

	if count == 0 {
		return Extraction{}, ErrEmptyPackage
	}
	if !entryFound {
		return Extraction{}, fmt.Errorf("%w: %s", ErrEntryMissing, manifest.Entry)
	}
	for label, candidate := range map[string]string{"icon": manifest.Icon, "statsFormat": manifest.StatsFormat} {
		if candidate == "" {
			continue
		}
		if _, err := os.Stat(filepath.Join(destDir, filepath.FromSlash(candidate))); err != nil {
			return Extraction{}, fmt.Errorf("%w: %s 指向的 %s 不存在", ErrEntryMissing, label, candidate)
		}
	}
	for file, want := range runtimeFiles {
		got, err := fileHash(filepath.Join(destDir, filepath.FromSlash(file)))
		if err != nil || got != want {
			return Extraction{}, fmt.Errorf("%w: runtime file missing or SHA256 mismatch: %s", ErrUnsafePackagePath, file)
		}
	}

	return Extraction{
		Manifest:  manifest,
		Dir:       destDir,
		FileCount: count,
		TotalSize: written,
		Hash:      hash,
	}, nil
}

func extractFile(item *zip.File, target string, limits Limits) (int64, error) {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return 0, err
	}
	source, err := item.Open()
	if err != nil {
		return 0, err
	}
	defer source.Close()

	sink, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return 0, err
	}
	defer sink.Close()

	limit := limits.MaxSingleFile
	if limit <= 0 {
		limit = 1 << 30
	}
	written, err := io.Copy(sink, io.LimitReader(source, limit+1))
	if err != nil {
		return 0, err
	}
	if written > limit {
		return 0, fmt.Errorf("%w: 单个文件超过 %d 字节（%s）", ErrPackageTooLarge, limit, item.Name)
	}
	return written, nil
}

// detectRoot supports archives that wrap everything in a single folder.
func detectRoot(reader *zip.ReadCloser) (string, error) {
	for _, item := range reader.File {
		if path.Clean(item.Name) == "manifest.json" {
			return "", nil
		}
	}
	prefixes := map[string]bool{}
	for _, item := range reader.File {
		cleaned := strings.TrimPrefix(path.Clean(item.Name), "./")
		if cleaned == "." || cleaned == "" {
			continue
		}
		parts := strings.SplitN(cleaned, "/", 2)
		if len(parts) == 2 && parts[1] == "manifest.json" {
			prefixes[parts[0]] = true
		}
	}
	if len(prefixes) == 1 {
		for prefix := range prefixes {
			return prefix, nil
		}
	}
	return "", ErrManifestMissing
}

func readManifest(reader *zip.ReadCloser, root string) ([]byte, error) {
	want := "manifest.json"
	if root != "" {
		want = root + "/manifest.json"
	}
	for _, item := range reader.File {
		if strings.TrimPrefix(path.Clean(item.Name), "./") != want {
			continue
		}
		handle, err := item.Open()
		if err != nil {
			return nil, err
		}
		defer handle.Close()
		return io.ReadAll(io.LimitReader(handle, 1<<20))
	}
	return nil, ErrManifestMissing
}

// relativeName rejects zip-slip style names and strips the wrapper folder.
func relativeName(raw, root string) (string, bool, error) {
	if strings.Contains(raw, "\\") {
		return "", false, fmt.Errorf("%w: %q", ErrUnsafePackagePath, raw)
	}
	if strings.HasPrefix(raw, "/") || strings.Contains(raw, ":") {
		return "", false, fmt.Errorf("%w: %q", ErrUnsafePackagePath, raw)
	}
	cleaned := strings.TrimPrefix(path.Clean(raw), "./")
	if cleaned == "." || cleaned == "" {
		return "", true, nil
	}
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", false, fmt.Errorf("%w: %q", ErrUnsafePackagePath, raw)
	}
	for _, segment := range strings.Split(cleaned, "/") {
		if segment == ".." {
			return "", false, fmt.Errorf("%w: %q", ErrUnsafePackagePath, raw)
		}
		if strings.HasPrefix(segment, "__MACOSX") {
			return "", true, nil
		}
	}
	if strings.HasPrefix(cleaned, "__MACOSX/") || path.Base(cleaned) == ".DS_Store" {
		return "", true, nil
	}
	if root != "" {
		if cleaned == root {
			return "", true, nil
		}
		if !strings.HasPrefix(cleaned, root+"/") {
			return "", true, nil
		}
		cleaned = strings.TrimPrefix(cleaned, root+"/")
	}
	if cleaned == "" {
		return "", true, nil
	}
	return cleaned, false, nil
}

func fileHash(location string) (string, error) {
	handle, err := os.Open(location)
	if err != nil {
		return "", err
	}
	defer handle.Close()
	digest := sha256.New()
	if _, err := io.Copy(digest, handle); err != nil {
		return "", err
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}
