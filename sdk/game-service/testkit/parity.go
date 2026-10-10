package testkit

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"fmt"
	sdk "lobby.games/sdk"
	"os"
	"reflect"
	"sort"
	"testing"
	"time"
)

func Parity(t *testing.T, path string, makeEngine func(json.RawMessage) (sdk.Engine, int), state func(sdk.Engine) any) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	scanner := bufio.NewScanner(gz)
	scanner.Buffer(make([]byte, 65536), 8<<20)
	n := 0
	for scanner.Scan() {
		var c struct {
			Before json.RawMessage `json:"before"`
			After  json.RawMessage `json:"after"`
			Action sdk.Action      `json:"action"`
			OK     bool            `json:"ok"`
			Game   string          `json:"game"`
		}
		if err = json.Unmarshal(scanner.Bytes(), &c); err != nil {
			t.Fatal(err)
		}
		e, seat := makeEngine(c.Before)
		err = e.Apply(seat, c.Action, time.Now().UnixMilli())
		if (err == nil) != c.OK {
			t.Fatalf("%d %v: Go=%v JS ok=%v", n, c.Action, err, c.OK)
		}
		if c.OK {
			actual, _ := sdk.JSONMap(state(e))
			var expected map[string]any
			_ = json.Unmarshal(c.After, &expected)
			if c.Game == "world" {
				if _, ok := expected["manualSetup"]; !ok {
					expected["manualSetup"] = false
				}
			}
			normalize(actual)
			normalize(expected)
			if !reflect.DeepEqual(actual, expected) {
				t.Fatalf("%d %v %s", n, c.Action, diff("", actual, expected))
			}
		}
		n++
	}
	if err = scanner.Err(); err != nil {
		t.Fatal(err)
	}
	t.Logf("validated %d original transitions", n)
}
func normalize(m map[string]any) {
	delete(m, "log")
	delete(m, "notes")
	delete(m, "version")
	for _, k := range []string{"route", "direction", "location"} {
		if m[k] == nil {
			delete(m, k)
		}
	}
	if b, ok := m["bonuses"].(map[string]any); ok {
		for k, v := range b {
			if v == float64(0) {
				delete(b, k)
			}
		}
	}
	for _, v := range m {
		switch x := v.(type) {
		case map[string]any:
			normalize(x)
		case []any:
			for _, n := range x {
				if m, ok := n.(map[string]any); ok {
					normalize(m)
				}
			}
		}
	}
}
func diff(path string, a, b any) string {
	if reflect.DeepEqual(a, b) {
		return ""
	}
	if x, ok := a.(map[string]any); ok {
		if y, ok := b.(map[string]any); ok {
			keys := []string{}
			for k := range x {
				keys = append(keys, k)
			}
			for k := range y {
				if _, ok := x[k]; !ok {
					keys = append(keys, k)
				}
			}
			sort.Strings(keys)
			for _, k := range keys {
				if d := diff(path+"."+k, x[k], y[k]); d != "" {
					return d
				}
			}
		}
	}
	if x, ok := a.([]any); ok {
		if y, ok := b.([]any); ok && len(x) == len(y) {
			for i := range x {
				if d := diff(fmt.Sprintf("%s[%d]", path, i), x[i], y[i]); d != "" {
					return d
				}
			}
		}
	}
	return fmt.Sprintf("%s: Go=%v JS=%v", path, a, b)
}
