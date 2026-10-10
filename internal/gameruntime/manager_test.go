package gameruntime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	p "github.com/o-daniel-guan/upside-down-lobby/internal/gameprotocol"
	"github.com/o-daniel-guan/upside-down-lobby/internal/store"
	_ "modernc.org/sqlite"
)

func TestContainerNameFitsDNSLabel(t *testing.T) {
	owner := strings.Repeat("a", 24)
	b := p.Binding{GameID: strings.Repeat("game", 16), GameVersion: "1.0.0"}
	name := containerName(owner, b)
	if len(name) > 63 || !regexp.MustCompile(`^[a-z0-9][a-z0-9-]*[a-z0-9]$`).MatchString(name) {
		t.Fatal("container hostname is not a DNS label", name)
	}
	b.GameVersion = "2.0.0"
	if containerName(owner, b) == name || containerName(strings.Repeat("b", 24), b) == containerName(owner, b) {
		t.Fatal("container identity collision")
	}
}

func TestPackagedExecutableLifecycle(t *testing.T) {
	db := store.NewTestDB(t)
	if _, err := db.Exec(`INSERT INTO games(id,name) VALUES ('counter-demo','Counter')`); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	dir := filepath.Join(root, "games", "counter-demo", "1.0.0", "runtime")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	filename := "server"
	if runtime.GOOS == "windows" {
		filename += ".exe"
	}
	file := filepath.Join(dir, filename)
	cmd := exec.Command("go", "build", "-o", file, "./examples/counter")
	cmd.Dir = "../../sdk/game-service"
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	b := p.Binding{GameID: "counter-demo", GameVersion: "1.0.0", PackagePath: "games/counter-demo/1.0.0", Runtime: p.Runtime{Protocol: p.Protocol, EngineVersion: "counter-v1", Kind: "executable", Executables: map[string]p.Artifact{runtime.GOOS + "-" + runtime.GOARCH: {Path: "runtime/" + filename, SHA256: hex.EncodeToString(sum[:])}}}}
	manager := New(db.DB, root, slog.New(slog.NewTextHandler(io.Discard, nil)))
	defer manager.Close()
	if err = manager.Register(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	options := json.RawMessage(`{"gameId":"counter-demo","capacity":2,"names":["A","B"],"seed":1}`)
	request := p.Request{Protocol: p.Protocol, GameID: "counter-demo", EngineVersion: "counter-v1", Operation: "create", Options: options, Now: time.Now().UnixMilli()}
	initial, err := manager.Evaluate(t.Context(), b, request)
	if err != nil {
		t.Fatal(err)
	}
	manager.mu.Lock()
	inst := manager.running[key(b)]
	manager.mu.Unlock()
	if err = inst.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	<-inst.done
	request.Operation = "apply"
	request.State = initial.State
	request.Seat = 0
	request.Action = map[string]any{"type": "increment"}
	next, err := manager.Evaluate(context.Background(), b, request)
	if err != nil {
		t.Fatal(err)
	}
	var state map[string]any
	_ = json.Unmarshal(next.State, &state)
	if state["count"] != float64(1) {
		t.Fatal(state)
	}
	if err = manager.Register(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	b.Runtime.EngineVersion = "wrong"
	if err = manager.Register(t.Context(), b); err == nil {
		t.Fatal("runtime binding changed in place")
	}
}
