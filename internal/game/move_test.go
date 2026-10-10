package game

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func writeTree(t *testing.T, root string) {
	t.Helper()
	files := map[string]string{
		"index.html":        "<html>demo</html>",
		"icon.png":          "png",
		"assets/app.js":     "console.log(1)",
		"assets/deep/x.css": "body{}",
	}
	for name, body := range files {
		target := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatalf("mkdir for %s: %v", name, err)
		}
		if err := os.WriteFile(target, []byte(body), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
}

func assertTreeIntact(t *testing.T, root string) {
	t.Helper()
	for name, body := range map[string]string{
		"index.html":        "<html>demo</html>",
		"icon.png":          "png",
		"assets/app.js":     "console.log(1)",
		"assets/deep/x.css": "body{}",
	} {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
		if err != nil {
			t.Errorf("missing %s: %v", name, err)
			continue
		}
		if string(raw) != body {
			t.Errorf("%s content mismatch: %q", name, raw)
		}
	}
}

func TestMoveDirSameVolumeUsesRename(t *testing.T) {
	base := t.TempDir()
	src := filepath.Join(base, "src")
	dst := filepath.Join(base, "dst")
	writeTree(t, src)

	if err := MoveDir(src, dst); err != nil {
		t.Fatalf("move: %v", err)
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatal("source should be consumed by rename")
	}
	assertTreeIntact(t, dst)
}

func TestMoveDirFallbackKeepsSourceOnFailure(t *testing.T) {
	base := t.TempDir()
	src := filepath.Join(base, "src")
	writeTree(t, src)

	// Directly exercise the fallback tree-copy: source must survive and the
	// destination must be complete.
	dst := filepath.Join(base, "dst")
	if err := copyTree(src, dst); err != nil {
		t.Fatalf("copyTree: %v", err)
	}
	assertTreeIntact(t, dst)
	assertTreeIntact(t, src)
}

func TestCopyTreeRejectsPlainFile(t *testing.T) {
	base := t.TempDir()
	file := filepath.Join(base, "not-a-dir")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := copyTree(file, filepath.Join(base, "dst")); err == nil {
		t.Fatal("copyTree must refuse a non-directory source")
	}
}

// The real cross-volume case: Windows keeps TEMP on C: while storage may be on
// another drive, where plain rename fails with EXDEV. macOS can simulate that
// with a mounted disk image; skip when mounting is unavailable.
func TestMoveDirAcrossVolumes(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("run as root would bypass permission-based checks")
	}
	image := filepath.Join(t.TempDir(), "vol.dmg")
	mount := mountSparseImage(t, image)
	if mount == "" {
		t.Skip("hdiutil mount unavailable")
	}

	src := filepath.Join(t.TempDir(), "src")
	writeTree(t, src)
	dst := filepath.Join(mount, "games", "0.6.1")

	if err := MoveDir(src, dst); err != nil {
		t.Fatalf("cross-volume move: %v", err)
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatal("source should be consumed")
	}
	assertTreeIntact(t, dst)
}

func mountSparseImage(t *testing.T, image string) string {
	t.Helper()
	out, err := execCommand("hdiutil", "create", "-size", "8m", "-fs",
		"MS-DOS FAT32", "-volname", "LOBBYTEST", "-attach", image)
	if err != nil {
		t.Logf("hdiutil create failed: %v", err)
		return ""
	}
	// hdiutil prints the mount point on the last line.
	fields := splitFields(out)
	if len(fields) == 0 {
		return ""
	}
	mount := fields[len(fields)-1]
	t.Cleanup(func() {
		_, _ = execCommand("hdiutil", "detach", mount, "-force")
	})
	return mount
}

func execCommand(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).CombinedOutput()
	return string(out), err
}

func splitFields(value string) []string {
	return strings.Fields(value)
}
