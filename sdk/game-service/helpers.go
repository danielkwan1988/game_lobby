package gameservice

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
)

type RuleError string

func Need(ok bool, message string) {
	if !ok {
		panic(RuleError(message))
	}
}
func Clone[T any](v T) T {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	var out T
	if err = json.Unmarshal(raw, &out); err != nil {
		panic(err)
	}
	return out
}
func Num(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	case json.Number:
		i, _ := n.Int64()
		return int(i)
	case string:
		i, _ := strconv.Atoi(n)
		return i
	}
	return 0
}
func Str(v any) string { s, _ := v.(string); return s }
func Flag(v any) bool  { b, _ := v.(bool); return b }
func Integer(a Action, key string) (int, error) {
	v, ok := a[key]
	if !ok {
		return 0, fmt.Errorf("缺少 %s", key)
	}
	n := Num(v)
	switch v.(type) {
	case int, int64, float64, json.Number:
	default:
		return 0, fmt.Errorf("%s 必须是整数", key)
	}
	if f, ok := v.(float64); ok && f != float64(n) {
		return 0, fmt.Errorf("%s 必须是整数", key)
	}
	return n, nil
}
func Has[T comparable](a []T, v T) bool {
	for _, n := range a {
		if n == v {
			return true
		}
	}
	return false
}
func Uniq[T comparable](a []T) []T {
	out := []T{}
	for _, v := range a {
		if !Has(out, v) {
			out = append(out, v)
		}
	}
	return out
}
func Check(ok bool, message string) error {
	if !ok {
		return errors.New(message)
	}
	return nil
}
func DecodeConfig[T any](v map[string]any, defaults T) (T, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return defaults, err
	}
	err = json.Unmarshal(raw, &defaults)
	return defaults, err
}
func RandomStep(seed *uint32, n int) int {
	x := *seed
	if x == 0 {
		x = 1
	}
	x ^= x << 13
	x ^= x >> 17
	x ^= x << 5
	*seed = x
	if n <= 0 {
		return 0
	}
	return int(uint64(x) * uint64(n) >> 32)
}
func Shuffle[T any](a []T, seed *uint32) {
	for i := len(a) - 1; i > 0; i-- {
		j := RandomStep(seed, i+1)
		a[i], a[j] = a[j], a[i]
	}
}
func JSONMap(v any) (map[string]any, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	err = json.Unmarshal(raw, &out)
	return out, err
}
