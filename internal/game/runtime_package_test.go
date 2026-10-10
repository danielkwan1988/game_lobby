package game

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"testing"
)

func TestExecutableArtifactsMustBeDeclaredAndMatchHash(t *testing.T) {
	raw := []byte("this is opaque executable data, not run by extraction")
	sum := sha256.Sum256(raw)
	var m map[string]any
	_ = json.Unmarshal([]byte(packageManifest), &m)
	m["runtime"] = map[string]any{"protocol": "lobby-game/1", "engineVersion": "v1", "kind": "executable", "executables": map[string]any{"windows-amd64": map[string]any{"path": "runtime/game.exe", "sha256": hex.EncodeToString(sum[:])}}}
	manifest, _ := json.Marshal(m)
	entries := []zipEntry{{name: "manifest.json", body: string(manifest)}, {name: "index.html", body: "game"}, {name: "icon.png", body: "icon"}, {name: "runtime/game.exe", body: string(raw)}}
	if _, err := ExtractPackage(buildZip(t, entries), t.TempDir(), DefaultLimits(8)); err != nil {
		t.Fatal(err)
	}
	entries[3].body = "modified"
	if _, err := ExtractPackage(buildZip(t, entries), t.TempDir(), DefaultLimits(8)); !errors.Is(err, ErrUnsafePackagePath) {
		t.Fatal("hash mismatch accepted", err)
	}
	entries[3].body = string(raw)
	entries = append(entries, zipEntry{name: "assets/hidden.exe", body: "code"})
	if _, err := ExtractPackage(buildZip(t, entries), t.TempDir(), DefaultLimits(8)); !errors.Is(err, ErrUnsafePackagePath) {
		t.Fatal("undeclared executable accepted", err)
	}
}
