package game

import (
	"archive/zip"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type zipEntry struct {
	name    string
	body    string
	symlink bool
	mode    os.FileMode
}

func buildZip(t *testing.T, entries []zipEntry) string {
	t.Helper()
	location := filepath.Join(t.TempDir(), "package.zip")
	handle, err := os.Create(location)
	if err != nil {
		t.Fatalf("create zip: %v", err)
	}
	defer handle.Close()

	writer := zip.NewWriter(handle)
	for _, entry := range entries {
		header := &zip.FileHeader{Name: entry.name, Method: zip.Deflate}
		if entry.symlink {
			header.SetMode(os.ModeSymlink | 0o777)
		} else if entry.mode != 0 {
			header.SetMode(entry.mode)
		}
		target, err := writer.CreateHeader(header)
		if err != nil {
			t.Fatalf("create entry %s: %v", entry.name, err)
		}
		if _, err := target.Write([]byte(entry.body)); err != nil {
			t.Fatalf("write entry %s: %v", entry.name, err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return location
}

const packageManifest = `{
  "gameId": "demo-game",
  "name": "演示游戏",
  "version": "1.0.0",
  "entry": "index.html",
  "icon": "icon.png",
  "modes": [{"id": "standard", "name": "标准", "maxPlayers": 2}]
}`

func goodPackage(t *testing.T) string {
	return buildZip(t, []zipEntry{
		{name: "manifest.json", body: packageManifest},
		{name: "index.html", body: "<html><body>game</body></html>"},
		{name: "icon.png", body: "fake-png-bytes"},
		{name: "assets/app.js", body: "console.log('hi')"},
		{name: "assets/style.css", body: "body{}"},
	})
}

func TestExtractGoodPackage(t *testing.T) {
	destination := filepath.Join(t.TempDir(), "unpacked")
	extraction, err := ExtractPackage(goodPackage(t), destination, DefaultLimits(200))
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if extraction.Manifest.GameID != "demo-game" {
		t.Fatalf("manifest = %#v", extraction.Manifest)
	}
	if extraction.FileCount != 5 {
		t.Fatalf("file count = %d, want 5", extraction.FileCount)
	}
	if len(extraction.Hash) != 64 {
		t.Fatalf("hash = %q", extraction.Hash)
	}
	for _, relative := range []string{"manifest.json", "index.html", "icon.png", "assets/app.js"} {
		if _, err := os.Stat(filepath.Join(destination, relative)); err != nil {
			t.Errorf("missing extracted file %s: %v", relative, err)
		}
	}
}

func TestExtractSupportsSingleWrapperFolder(t *testing.T) {
	archive := buildZip(t, []zipEntry{
		{name: "demo-game/manifest.json", body: packageManifest},
		{name: "demo-game/index.html", body: "<html></html>"},
		{name: "demo-game/icon.png", body: "png"},
	})
	destination := filepath.Join(t.TempDir(), "unpacked")
	extraction, err := ExtractPackage(archive, destination, DefaultLimits(200))
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if extraction.FileCount != 3 {
		t.Fatalf("file count = %d, want 3", extraction.FileCount)
	}
	if _, err := os.Stat(filepath.Join(destination, "index.html")); err != nil {
		t.Fatalf("wrapper folder must be stripped: %v", err)
	}
	if _, err := os.Stat(filepath.Join(destination, "demo-game")); err == nil {
		t.Fatal("wrapper folder leaked into the extraction")
	}
}

func TestExtractRejectsZipSlip(t *testing.T) {
	cases := map[string]string{
		"parent traversal": "../escaped.html",
		"deep traversal":   "assets/../../escaped.js",
		"absolute path":    "/etc/passwd",
		"windows path":     "..\\escaped.html",
	}
	for name, hostile := range cases {
		t.Run(name, func(t *testing.T) {
			archive := buildZip(t, []zipEntry{
				{name: "manifest.json", body: packageManifest},
				{name: "index.html", body: "<html></html>"},
				{name: "icon.png", body: "png"},
				{name: hostile, body: "pwned"},
			})
			destination := filepath.Join(t.TempDir(), "unpacked")
			_, err := ExtractPackage(archive, destination, DefaultLimits(200))
			if err == nil {
				t.Fatal("hostile path accepted")
			}
			if !errors.Is(err, ErrUnsafePackagePath) {
				t.Fatalf("err = %v, want ErrUnsafePackagePath", err)
			}
			if _, statErr := os.Stat(filepath.Join(filepath.Dir(destination), "escaped.html")); statErr == nil {
				t.Fatal("file escaped the destination directory")
			}
		})
	}
}

func TestExtractRejectsSymlinks(t *testing.T) {
	archive := buildZip(t, []zipEntry{
		{name: "manifest.json", body: packageManifest},
		{name: "index.html", body: "<html></html>"},
		{name: "icon.png", body: "png"},
		{name: "secrets", body: "/etc/passwd", symlink: true},
	})
	_, err := ExtractPackage(archive, filepath.Join(t.TempDir(), "unpacked"), DefaultLimits(200))
	if !errors.Is(err, ErrUnsafePackagePath) {
		t.Fatalf("err = %v, want ErrUnsafePackagePath", err)
	}
}

func TestExtractRejectsExecutablesAndUnknownTypes(t *testing.T) {
	for _, hostile := range []string{"server.exe", "run.sh", "payload.so", "tool.bin.gz", "native.dylib"} {
		t.Run(hostile, func(t *testing.T) {
			archive := buildZip(t, []zipEntry{
				{name: "manifest.json", body: packageManifest},
				{name: "index.html", body: "<html></html>"},
				{name: "icon.png", body: "png"},
				{name: hostile, body: "binary"},
			})
			_, err := ExtractPackage(archive, filepath.Join(t.TempDir(), "unpacked"), DefaultLimits(200))
			if err == nil {
				t.Fatalf("%s accepted; game packages must stay static front-end assets", hostile)
			}
			if !errors.Is(err, ErrUnsafePackagePath) {
				t.Fatalf("err = %v, want ErrUnsafePackagePath", err)
			}
		})
	}
}

func TestExtractRequiresManifest(t *testing.T) {
	archive := buildZip(t, []zipEntry{
		{name: "index.html", body: "<html></html>"},
	})
	_, err := ExtractPackage(archive, filepath.Join(t.TempDir(), "unpacked"), DefaultLimits(200))
	if !errors.Is(err, ErrManifestMissing) {
		t.Fatalf("err = %v, want ErrManifestMissing", err)
	}
}

func TestExtractRequiresDeclaredEntryAndAssets(t *testing.T) {
	t.Run("missing entry", func(t *testing.T) {
		archive := buildZip(t, []zipEntry{
			{name: "manifest.json", body: packageManifest},
			{name: "icon.png", body: "png"},
			{name: "other.html", body: "<html></html>"},
		})
		_, err := ExtractPackage(archive, filepath.Join(t.TempDir(), "unpacked"), DefaultLimits(200))
		if !errors.Is(err, ErrEntryMissing) {
			t.Fatalf("err = %v, want ErrEntryMissing", err)
		}
	})

	t.Run("missing icon", func(t *testing.T) {
		archive := buildZip(t, []zipEntry{
			{name: "manifest.json", body: packageManifest},
			{name: "index.html", body: "<html></html>"},
		})
		_, err := ExtractPackage(archive, filepath.Join(t.TempDir(), "unpacked"), DefaultLimits(200))
		if !errors.Is(err, ErrEntryMissing) {
			t.Fatalf("err = %v, want ErrEntryMissing", err)
		}
	})
}

func TestExtractRejectsInvalidManifestInsideArchive(t *testing.T) {
	archive := buildZip(t, []zipEntry{
		{name: "manifest.json", body: `{"gameId":"x","name":"","version":"nope","entry":"","modes":[]}`},
		{name: "index.html", body: "<html></html>"},
	})
	_, err := ExtractPackage(archive, filepath.Join(t.TempDir(), "unpacked"), DefaultLimits(200))
	if !errors.Is(err, ErrManifestInvalid) {
		t.Fatalf("err = %v, want ErrManifestInvalid", err)
	}
}

func TestExtractEnforcesSizeLimits(t *testing.T) {
	t.Run("archive too large", func(t *testing.T) {
		limits := DefaultLimits(200)
		limits.MaxArchiveBytes = 10
		_, err := ExtractPackage(goodPackage(t), filepath.Join(t.TempDir(), "unpacked"), limits)
		if !errors.Is(err, ErrPackageTooLarge) {
			t.Fatalf("err = %v, want ErrPackageTooLarge", err)
		}
	})

	t.Run("inflated payload too large", func(t *testing.T) {
		archive := buildZip(t, []zipEntry{
			{name: "manifest.json", body: packageManifest},
			{name: "index.html", body: "<html></html>"},
			{name: "icon.png", body: "png"},
			{name: "bloat.json", body: strings.Repeat("a", 200000)},
		})
		limits := DefaultLimits(200)
		limits.MaxTotalBytes = 1000
		_, err := ExtractPackage(archive, filepath.Join(t.TempDir(), "unpacked"), limits)
		if !errors.Is(err, ErrPackageTooLarge) {
			t.Fatalf("err = %v, want ErrPackageTooLarge", err)
		}
	})

	t.Run("too many files", func(t *testing.T) {
		entries := []zipEntry{
			{name: "manifest.json", body: packageManifest},
			{name: "index.html", body: "<html></html>"},
			{name: "icon.png", body: "png"},
		}
		for index := 0; index < 20; index++ {
			entries = append(entries, zipEntry{name: "asset" + itoa(index) + ".js", body: "x"})
		}
		limits := DefaultLimits(200)
		limits.MaxFileCount = 5
		_, err := ExtractPackage(buildZip(t, entries), filepath.Join(t.TempDir(), "unpacked"), limits)
		if !errors.Is(err, ErrPackageTooLarge) {
			t.Fatalf("err = %v, want ErrPackageTooLarge", err)
		}
	})
}

func TestExtractSkipsMacOSNoise(t *testing.T) {
	archive := buildZip(t, []zipEntry{
		{name: "manifest.json", body: packageManifest},
		{name: "index.html", body: "<html></html>"},
		{name: "icon.png", body: "png"},
		{name: "__MACOSX/._index.html", body: "junk"},
		{name: ".DS_Store", body: "junk"},
	})
	destination := filepath.Join(t.TempDir(), "unpacked")
	extraction, err := ExtractPackage(archive, destination, DefaultLimits(200))
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if extraction.FileCount != 3 {
		t.Fatalf("file count = %d, want 3 (noise skipped)", extraction.FileCount)
	}
	if _, err := os.Stat(filepath.Join(destination, ".DS_Store")); err == nil {
		t.Fatal(".DS_Store should not be extracted")
	}
}

func TestExtractRejectsBrokenArchive(t *testing.T) {
	location := filepath.Join(t.TempDir(), "broken.zip")
	if err := os.WriteFile(location, []byte("this is not a zip"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	_, err := ExtractPackage(location, filepath.Join(t.TempDir(), "unpacked"), DefaultLimits(200))
	if !errors.Is(err, ErrPackageMalformed) {
		t.Fatalf("err = %v, want ErrPackageMalformed", err)
	}
}

func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	digits := [12]byte{}
	position := len(digits)
	negative := value < 0
	if negative {
		value = -value
	}
	for value > 0 {
		position--
		digits[position] = byte('0' + value%10)
		value /= 10
	}
	if negative {
		position--
		digits[position] = '-'
	}
	return string(digits[position:])
}
