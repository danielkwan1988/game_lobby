package game

import (
	"errors"
	"strings"
	"testing"
)

const validManifest = `{
  "gameId": "upside-down-world",
  "name": "反转大陆",
  "nameEn": "Mirrorfall",
  "version": "0.5.0",
  "category": "board",
  "entry": "index.html",
  "icon": "icon.png",
  "statsFormat": "stats-format.js",
  "modes": [
    {
      "id": "standard-2",
      "name": "标准对战 · 2人",
      "nameEn": "Standard (2P)",
      "minPlayers": 2,
      "maxPlayers": 2,
      "configSchema": {
        "altarCount": { "type": "enum", "label": "祭坛数量", "values": [0, 1, 3, 5], "default": 1 },
        "moraleCap": { "type": "number", "label": "士气上限", "default": 6, "min": 3, "max": 12 },
        "manualSetup": { "type": "boolean", "label": "手动铺设地形", "default": false }
      }
    },
    {
      "id": "brawl",
      "name": "大乱斗 · 10轮计分",
      "minPlayers": 2,
      "maxPlayers": 4,
      "configSchema": {
        "moraleCap": { "type": "number", "label": "士气上限", "default": 6, "min": 3, "max": 12 }
      }
    }
  ],
  "tags": ["策略", "双面棋盘"]
}`

func mustParse(t *testing.T, raw string) Manifest {
	t.Helper()
	manifest, err := ParseManifest([]byte(raw))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return manifest
}

func TestParseValidManifest(t *testing.T) {
	manifest := mustParse(t, validManifest)

	if manifest.GameID != "upside-down-world" || manifest.Version != "0.5.0" {
		t.Fatalf("identity wrong: %#v", manifest)
	}
	if manifest.MinPlayers() != 2 || manifest.MaxPlayers() != 4 {
		t.Fatalf("player span = %d-%d, want 2-4", manifest.MinPlayers(), manifest.MaxPlayers())
	}
	if manifest.LocalisedName("zh") != "反转大陆" || manifest.LocalisedName("en-US") != "Mirrorfall" {
		t.Fatal("localised names wrong")
	}
	if _, ok := manifest.Mode("brawl"); !ok {
		t.Fatal("brawl mode missing")
	}
}

func TestManifestRejectsBadIdentity(t *testing.T) {
	cases := map[string]string{
		"empty id":      `{"gameId":"","name":"x","version":"1.0.0","entry":"index.html","modes":[{"id":"m","name":"M","maxPlayers":2}]}`,
		"upper id":      `{"gameId":"BadID","name":"x","version":"1.0.0","entry":"index.html","modes":[{"id":"m","name":"M","maxPlayers":2}]}`,
		"short id":      `{"gameId":"ab","name":"x","version":"1.0.0","entry":"index.html","modes":[{"id":"m","name":"M","maxPlayers":2}]}`,
		"no name":       `{"gameId":"good-id","name":"  ","version":"1.0.0","entry":"index.html","modes":[{"id":"m","name":"M","maxPlayers":2}]}`,
		"bad version":   `{"gameId":"good-id","name":"x","version":"v1","entry":"index.html","modes":[{"id":"m","name":"M","maxPlayers":2}]}`,
		"no entry":      `{"gameId":"good-id","name":"x","version":"1.0.0","entry":"","modes":[{"id":"m","name":"M","maxPlayers":2}]}`,
		"no modes":      `{"gameId":"good-id","name":"x","version":"1.0.0","entry":"index.html","modes":[]}`,
		"unknown field": `{"gameId":"good-id","name":"x","version":"1.0.0","entry":"index.html","modes":[{"id":"m","name":"M","maxPlayers":2}],"surprise":true}`,
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseManifest([]byte(raw)); err == nil {
				t.Fatal("manifest accepted")
			} else if !errors.Is(err, ErrManifestInvalid) {
				t.Fatalf("err = %v, want ErrManifestInvalid", err)
			}
		})
	}
}

func TestManifestRejectsPathEscapes(t *testing.T) {
	cases := []string{
		`{"gameId":"good-id","name":"x","version":"1.0.0","entry":"../../etc/passwd","modes":[{"id":"m","name":"M","maxPlayers":2}]}`,
		`{"gameId":"good-id","name":"x","version":"1.0.0","entry":"/absolute/index.html","modes":[{"id":"m","name":"M","maxPlayers":2}]}`,
		`{"gameId":"good-id","name":"x","version":"1.0.0","entry":"index.html","icon":"https://evil.test/icon.png","modes":[{"id":"m","name":"M","maxPlayers":2}]}`,
		`{"gameId":"good-id","name":"x","version":"1.0.0","entry":"index.html","statsFormat":"..\\win.js","modes":[{"id":"m","name":"M","maxPlayers":2}]}`,
	}
	for index, raw := range cases {
		if _, err := ParseManifest([]byte(raw)); err == nil {
			t.Fatalf("case %d: path escape accepted", index)
		}
	}
}

func TestManifestRejectsBadModes(t *testing.T) {
	cases := map[string]string{
		"duplicate id":   `{"gameId":"good-id","name":"x","version":"1.0.0","entry":"index.html","modes":[{"id":"m","name":"A","maxPlayers":2},{"id":"m","name":"B","maxPlayers":2}]}`,
		"too many seats": `{"gameId":"good-id","name":"x","version":"1.0.0","entry":"index.html","modes":[{"id":"m","name":"M","maxPlayers":99}]}`,
		"zero seats":     `{"gameId":"good-id","name":"x","version":"1.0.0","entry":"index.html","modes":[{"id":"m","name":"M","maxPlayers":0}]}`,
		"min above max":  `{"gameId":"good-id","name":"x","version":"1.0.0","entry":"index.html","modes":[{"id":"m","name":"M","minPlayers":5,"maxPlayers":2}]}`,
		"bad mode id":    `{"gameId":"good-id","name":"x","version":"1.0.0","entry":"index.html","modes":[{"id":"Bad Mode","name":"M","maxPlayers":2}]}`,
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseManifest([]byte(raw)); err == nil {
				t.Fatal("manifest accepted")
			}
		})
	}
}

func TestManifestRejectsBadConfigSchema(t *testing.T) {
	cases := map[string]string{
		"unknown type":         `{"type":"color","label":"颜色"}`,
		"missing label":        `{"type":"number","label":"","default":1}`,
		"min above max":        `{"type":"number","label":"值","min":10,"max":1}`,
		"default out of range": `{"type":"number","label":"值","min":1,"max":5,"default":9}`,
		"default not number":   `{"type":"number","label":"值","default":"文字"}`,
		"default not bool":     `{"type":"boolean","label":"开关","default":"yes"}`,
		"enum without values":  `{"type":"enum","label":"选项","values":[]}`,
		"enum default outside": `{"type":"enum","label":"选项","values":[1,2],"default":7}`,
		"bad max length":       `{"type":"string","label":"文本","maxLength":0}`,
	}
	for name, field := range cases {
		t.Run(name, func(t *testing.T) {
			raw := `{"gameId":"good-id","name":"x","version":"1.0.0","entry":"index.html","modes":[{"id":"m","name":"M","maxPlayers":2,"configSchema":{"field":` + field + `}}]}`
			if _, err := ParseManifest([]byte(raw)); err == nil {
				t.Fatal("schema accepted")
			}
		})
	}
}

func TestManifestNormalisesPathsAndDefaults(t *testing.T) {
	raw := `{"gameId":"upside-down-world","name":" 反转大陆 ","version":" 0.5.0 ","entry":"./dist/index.html","icon":"./icon.png","modes":[{"id":"m","name":"M","maxPlayers":3}]}`
	manifest := mustParse(t, raw)

	if manifest.GameID != "upside-down-world" {
		t.Fatalf("gameId = %q", manifest.GameID)
	}
	if manifest.Entry != "dist/index.html" || manifest.Icon != "icon.png" {
		t.Fatalf("paths = %q / %q", manifest.Entry, manifest.Icon)
	}
	if manifest.Category != "board" {
		t.Fatalf("category default = %q", manifest.Category)
	}
	if manifest.Modes[0].MinPlayers != 3 {
		t.Fatalf("minPlayers should mirror maxPlayers, got %d", manifest.Modes[0].MinPlayers)
	}
}

func TestResolveConfigAppliesDefaults(t *testing.T) {
	manifest := mustParse(t, validManifest)
	mode, resolved, err := manifest.ResolveConfig("standard-2", nil)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if mode.ID != "standard-2" {
		t.Fatalf("mode = %q", mode.ID)
	}
	if resolved["moraleCap"] != float64(6) {
		t.Fatalf("moraleCap default = %#v", resolved["moraleCap"])
	}
	if resolved["altarCount"] != float64(1) {
		t.Fatalf("altarCount default = %#v", resolved["altarCount"])
	}
	if resolved["manualSetup"] != false {
		t.Fatalf("manualSetup default = %#v", resolved["manualSetup"])
	}
}

func TestResolveConfigAcceptsValidOverrides(t *testing.T) {
	manifest := mustParse(t, validManifest)
	_, resolved, err := manifest.ResolveConfig("standard-2", map[string]any{
		"moraleCap":   float64(9),
		"altarCount":  float64(5),
		"manualSetup": true,
	})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if resolved["moraleCap"] != float64(9) || resolved["altarCount"] != float64(5) || resolved["manualSetup"] != true {
		t.Fatalf("overrides lost: %#v", resolved)
	}
}

func TestResolveConfigRejectsOutOfRangeAndUnknownKeys(t *testing.T) {
	manifest := mustParse(t, validManifest)
	cases := map[string]map[string]any{
		"below min":    {"moraleCap": float64(1)},
		"above max":    {"moraleCap": float64(99)},
		"wrong type":   {"moraleCap": "六"},
		"enum outside": {"altarCount": float64(2)},
		"bool as text": {"manualSetup": "true"},
		"unknown key":  {"cheatMode": true},
	}
	for name, requested := range cases {
		t.Run(name, func(t *testing.T) {
			if _, _, err := manifest.ResolveConfig("standard-2", requested); err == nil {
				t.Fatal("config accepted")
			} else if !errors.Is(err, ErrConfigInvalid) {
				t.Fatalf("err = %v, want ErrConfigInvalid", err)
			}
		})
	}
}

func TestResolveConfigRejectsUnknownModeAndListsOptions(t *testing.T) {
	manifest := mustParse(t, validManifest)
	_, _, err := manifest.ResolveConfig("no-such-mode", nil)
	if !errors.Is(err, ErrUnknownMode) {
		t.Fatalf("err = %v, want ErrUnknownMode", err)
	}
	if !strings.Contains(err.Error(), "standard-2") || !strings.Contains(err.Error(), "brawl") {
		t.Fatalf("error must list available modes: %v", err)
	}
}

func TestResolveSeatsRespectsModeBoundsAndGlobalCap(t *testing.T) {
	manifest := mustParse(t, validManifest)
	brawl, _ := manifest.Mode("brawl")

	seats, err := manifest.ResolveSeats(brawl, 0, 8)
	if err != nil || seats != 4 {
		t.Fatalf("default seats = %d err = %v, want 4", seats, err)
	}
	if seats, err := manifest.ResolveSeats(brawl, 3, 8); err != nil || seats != 3 {
		t.Fatalf("narrowed seats = %d err = %v, want 3", seats, err)
	}
	if _, err := manifest.ResolveSeats(brawl, 5, 8); err == nil {
		t.Fatal("seats above the mode maximum accepted")
	}
	if _, err := manifest.ResolveSeats(brawl, 1, 8); err == nil {
		t.Fatal("seats below the mode minimum accepted")
	}
	if _, err := manifest.ResolveSeats(brawl, 4, 3); err == nil {
		t.Fatal("global cap ignored")
	}
}

func TestResolveConfigStepValidation(t *testing.T) {
	raw := `{"gameId":"step-game","name":"步长","version":"1.0.0","entry":"index.html","modes":[{"id":"m","name":"M","maxPlayers":2,"configSchema":{"boardSize":{"type":"number","label":"棋盘","min":5,"max":19,"step":2,"default":9}}}]}`
	manifest := mustParse(t, raw)

	if _, _, err := manifest.ResolveConfig("m", map[string]any{"boardSize": float64(11)}); err != nil {
		t.Fatalf("on-step value rejected: %v", err)
	}
	if _, _, err := manifest.ResolveConfig("m", map[string]any{"boardSize": float64(10)}); err == nil {
		t.Fatal("off-step value accepted")
	}
}
