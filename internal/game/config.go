package game

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

var (
	ErrUnknownMode   = errors.New("unknown game mode")
	ErrConfigInvalid = errors.New("room config rejected")
)

// ResolveConfig validates player-supplied room settings against the mode's
// schema and fills in defaults. This is the enforcement point for the split of
// responsibility: the game declares what is configurable, the lobby decides
// whether a given room request is legal, and the game later just consumes the
// resolved map.
func (m Manifest) ResolveConfig(modeID string, requested map[string]any) (Mode, map[string]any, error) {
	mode, ok := m.Mode(modeID)
	if !ok {
		available := make([]string, 0, len(m.Modes))
		for _, candidate := range m.Modes {
			available = append(available, candidate.ID)
		}
		sort.Strings(available)
		return Mode{}, nil, fmt.Errorf("%w: %q（可选：%s）", ErrUnknownMode, modeID, strings.Join(available, ", "))
	}

	resolved := make(map[string]any, len(mode.ConfigSchema))
	problems := make([]string, 0, 4)

	for key, field := range mode.ConfigSchema {
		raw, provided := requested[key]
		if !provided || raw == nil {
			if field.Default != nil {
				resolved[key] = field.Default
			}
			continue
		}
		value, problem := coerceField(key, field, raw)
		if problem != "" {
			problems = append(problems, problem)
			continue
		}
		resolved[key] = value
	}

	for key := range requested {
		if _, known := mode.ConfigSchema[key]; !known {
			problems = append(problems, fmt.Sprintf("%s 不是该模式支持的配置项", key))
		}
	}

	if len(problems) > 0 {
		sort.Strings(problems)
		return Mode{}, nil, fmt.Errorf("%w: %s", ErrConfigInvalid, strings.Join(problems, "; "))
	}
	return mode, resolved, nil
}

// ResolveSeats validates room capacity against the selected mode's bounds.
func (m Manifest) ResolveSeats(mode Mode, requested int, hardCap int) (int, error) {
	seats := requested
	if seats == 0 {
		seats = mode.MaxPlayers
	}
	lowest := mode.MinPlayers
	if lowest == 0 {
		lowest = mode.MaxPlayers
	}
	if seats < lowest || seats > mode.MaxPlayers {
		return 0, fmt.Errorf("%w: 人数需在 %d-%d 之间", ErrConfigInvalid, lowest, mode.MaxPlayers)
	}
	if hardCap > 0 && seats > hardCap {
		return 0, fmt.Errorf("%w: 房间人数上限为 %d", ErrConfigInvalid, hardCap)
	}
	return seats, nil
}

func coerceField(key string, field ConfigField, raw any) (any, string) {
	switch field.Type {
	case FieldNumber:
		value, ok := toFloat(raw)
		if !ok {
			return nil, key + " 需为数字"
		}
		if outOfRange(value, field.Min, field.Max) {
			bounds := describeBounds(field)
			return nil, key + " 超出允许范围" + bounds
		}
		if field.Step != nil && *field.Step > 0 && field.Min != nil {
			steps := (value - *field.Min) / *field.Step
			if steps != float64(int64(steps+0.5)) {
				return nil, fmt.Sprintf("%s 需以 %g 为步长", key, *field.Step)
			}
		}
		return value, ""
	case FieldBoolean:
		value, ok := raw.(bool)
		if !ok {
			return nil, key + " 需为布尔值"
		}
		return value, ""
	case FieldEnum:
		if !containsValue(field.Values, raw) {
			return nil, key + " 需为以下之一：" + describeValues(field.Values)
		}
		return raw, ""
	case FieldString:
		value, ok := raw.(string)
		if !ok {
			return nil, key + " 需为字符串"
		}
		if field.MaxLen != nil && len([]rune(value)) > *field.MaxLen {
			return nil, fmt.Sprintf("%s 长度不能超过 %d", key, *field.MaxLen)
		}
		return value, ""
	}
	return nil, key + " 的类型声明无效"
}

func describeBounds(field ConfigField) string {
	switch {
	case field.Min != nil && field.Max != nil:
		return fmt.Sprintf("（%g-%g）", *field.Min, *field.Max)
	case field.Min != nil:
		return fmt.Sprintf("（不小于 %g）", *field.Min)
	case field.Max != nil:
		return fmt.Sprintf("（不大于 %g）", *field.Max)
	}
	return ""
}

func describeValues(values []any) string {
	parts := make([]string, 0, len(values))
	for _, value := range values {
		parts = append(parts, fmt.Sprintf("%v", value))
	}
	return strings.Join(parts, ", ")
}
