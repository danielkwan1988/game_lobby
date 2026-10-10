package game

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/o-daniel-guan/upside-down-lobby/internal/gameprotocol"
	"path"
	"regexp"
	"strconv"
	"strings"
)

var (
	ErrManifestMissing = errors.New("manifest.json not found in package")
	ErrManifestInvalid = errors.New("manifest.json is invalid")
)

var (
	gameIDPattern  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,62}[a-z0-9]$`)
	versionPattern = regexp.MustCompile(`^\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$`)
	modeIDPattern  = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,30}$`)
)

// FieldType enumerates the config controls the lobby can render for a mode.
type FieldType string

const (
	FieldNumber  FieldType = "number"
	FieldBoolean FieldType = "boolean"
	FieldEnum    FieldType = "enum"
	FieldString  FieldType = "string"
)

// ConfigField declares one room-creation control. The lobby renders it and
// validates player input against these bounds; the game consumes the result.
type ConfigField struct {
	Type    FieldType `json:"type"`
	Label   string    `json:"label"`
	LabelEn string    `json:"labelEn,omitempty"`
	Default any       `json:"default,omitempty"`
	Min     *float64  `json:"min,omitempty"`
	Max     *float64  `json:"max,omitempty"`
	Step    *float64  `json:"step,omitempty"`
	Values  []any     `json:"values,omitempty"`
	MaxLen  *int      `json:"maxLength,omitempty"`
}

// Mode is a playable variant with its own player count and config schema.
type Mode struct {
	ID           string                 `json:"id"`
	Name         string                 `json:"name"`
	NameEn       string                 `json:"nameEn,omitempty"`
	MinPlayers   int                    `json:"minPlayers"`
	MaxPlayers   int                    `json:"maxPlayers"`
	Description  string                 `json:"description,omitempty"`
	ConfigSchema map[string]ConfigField `json:"configSchema,omitempty"`
}

// Manifest is the contract every uploaded game ships. It replaces the original
// design's "executable + HTTP endpoints" model: a game is a static front-end
// bundle, so name/icon/version/stats-format are declared here or provided as
// in-package assets instead of requiring a running process per room.
type Manifest struct {
	Runtime       *gameprotocol.Runtime `json:"runtime,omitempty"`
	GameID        string                `json:"gameId"`
	Name          string                `json:"name"`
	NameEn        string                `json:"nameEn,omitempty"`
	Version       string                `json:"version"`
	Description   string                `json:"description,omitempty"`
	DescriptionEn string                `json:"descriptionEn,omitempty"`
	Category      string                `json:"category,omitempty"`
	Entry         string                `json:"entry"`
	Icon          string                `json:"icon,omitempty"`
	StatsFormat   string                `json:"statsFormat,omitempty"`
	Modes         []Mode                `json:"modes"`
	Tags          []string              `json:"tags,omitempty"`
	Changelog     string                `json:"changelog,omitempty"`
	RelayProtocol string                `json:"relayProtocol,omitempty"`
}

// MinPlayers/MaxPlayers span every mode so the lobby can show "2-4 人".
func (m Manifest) MinPlayers() int {
	lowest := 0
	for _, mode := range m.Modes {
		if lowest == 0 || mode.MinPlayers < lowest {
			lowest = mode.MinPlayers
		}
	}
	return lowest
}

func (m Manifest) MaxPlayers() int {
	highest := 0
	for _, mode := range m.Modes {
		if mode.MaxPlayers > highest {
			highest = mode.MaxPlayers
		}
	}
	return highest
}

func (m Manifest) Mode(id string) (Mode, bool) {
	for _, mode := range m.Modes {
		if mode.ID == id {
			return mode, true
		}
	}
	return Mode{}, false
}

func (m Manifest) LocalisedName(locale string) string {
	if strings.HasPrefix(strings.ToLower(locale), "en") && m.NameEn != "" {
		return m.NameEn
	}
	return m.Name
}

// ParseManifest validates the raw manifest bytes. Every rejection carries a
// field-level reason so uploaders can fix the package without guessing.
func ParseManifest(raw []byte) (Manifest, error) {
	var manifest Manifest
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&manifest); err != nil {
		return Manifest{}, fmt.Errorf("%w: %s", ErrManifestInvalid, err.Error())
	}
	if err := manifest.Validate(); err != nil {
		return Manifest{}, err
	}
	manifest.normalise()
	return manifest, nil
}

func (m *Manifest) normalise() {
	m.GameID = strings.ToLower(strings.TrimSpace(m.GameID))
	m.Name = strings.TrimSpace(m.Name)
	m.NameEn = strings.TrimSpace(m.NameEn)
	m.Version = strings.TrimSpace(m.Version)
	m.Entry = path.Clean(strings.TrimPrefix(strings.TrimSpace(m.Entry), "./"))
	if m.Icon != "" {
		m.Icon = path.Clean(strings.TrimPrefix(strings.TrimSpace(m.Icon), "./"))
	}
	if m.StatsFormat != "" {
		m.StatsFormat = path.Clean(strings.TrimPrefix(strings.TrimSpace(m.StatsFormat), "./"))
	}
	if m.Category == "" {
		m.Category = "board"
	}
	for index := range m.Modes {
		if m.Modes[index].MinPlayers == 0 {
			m.Modes[index].MinPlayers = m.Modes[index].MaxPlayers
		}
	}
}

func (m Manifest) Validate() error {
	problems := make([]string, 0, 8)
	if m.Runtime != nil {
		if err := m.Runtime.Validate(); err != nil {
			problems = append(problems, err.Error())
		}
	}
	for _, p := range []string{m.Entry, m.Icon, m.StatsFormat} {
		if strings.HasPrefix(strings.ToLower(path.Clean(p)), "runtime/") {
			problems = append(problems, "前端资源不能指向 runtime/ 私有目录")
		}
	}

	if !gameIDPattern.MatchString(strings.TrimSpace(m.GameID)) {
		problems = append(problems, "gameId 需为 3-64 位小写字母、数字或连字符")
	}
	if strings.TrimSpace(m.Name) == "" || len([]rune(m.Name)) > 100 {
		problems = append(problems, "name 必填且不超过 100 字")
	}
	if len([]rune(m.NameEn)) > 100 {
		problems = append(problems, "nameEn 不超过 100 字")
	}
	if !versionPattern.MatchString(strings.TrimSpace(m.Version)) {
		problems = append(problems, "version 需符合语义化版本，如 1.0.0")
	}
	if problem := validateRelativePath(m.Entry, "entry", true); problem != "" {
		problems = append(problems, problem)
	}
	if problem := validateRelativePath(m.Icon, "icon", false); problem != "" {
		problems = append(problems, problem)
	}
	if problem := validateRelativePath(m.StatsFormat, "statsFormat", false); problem != "" {
		problems = append(problems, problem)
	}
	if len(m.Modes) == 0 {
		problems = append(problems, "modes 至少需要一个游戏模式")
	}
	if len(m.Modes) > 20 {
		problems = append(problems, "modes 不能超过 20 个")
	}

	seen := map[string]bool{}
	for index, mode := range m.Modes {
		prefix := "modes[" + strconv.Itoa(index) + "]"
		if !modeIDPattern.MatchString(mode.ID) {
			problems = append(problems, prefix+".id 需为小写字母、数字、下划线或连字符")
		}
		if seen[mode.ID] {
			problems = append(problems, prefix+".id 重复："+mode.ID)
		}
		seen[mode.ID] = true
		if strings.TrimSpace(mode.Name) == "" {
			problems = append(problems, prefix+".name 必填")
		}
		if mode.MaxPlayers < 1 || mode.MaxPlayers > 16 {
			problems = append(problems, prefix+".maxPlayers 需在 1-16 之间")
		}
		if mode.MinPlayers != 0 && (mode.MinPlayers < 1 || mode.MinPlayers > mode.MaxPlayers) {
			problems = append(problems, prefix+".minPlayers 需在 1 与 maxPlayers 之间")
		}
		for key, field := range mode.ConfigSchema {
			problems = append(problems, validateField(prefix+".configSchema."+key, field)...)
		}
	}

	if len(problems) > 0 {
		return fmt.Errorf("%w: %s", ErrManifestInvalid, strings.Join(problems, "; "))
	}
	return nil
}

func validateField(prefix string, field ConfigField) []string {
	problems := make([]string, 0, 2)
	switch field.Type {
	case FieldNumber:
		if field.Min != nil && field.Max != nil && *field.Min > *field.Max {
			problems = append(problems, prefix+" 的 min 不能大于 max")
		}
		if field.Default != nil {
			value, ok := toFloat(field.Default)
			if !ok {
				problems = append(problems, prefix+" 的 default 需为数字")
			} else if outOfRange(value, field.Min, field.Max) {
				problems = append(problems, prefix+" 的 default 超出 min/max 范围")
			}
		}
	case FieldBoolean:
		if field.Default != nil {
			if _, ok := field.Default.(bool); !ok {
				problems = append(problems, prefix+" 的 default 需为布尔值")
			}
		}
	case FieldEnum:
		if len(field.Values) == 0 {
			problems = append(problems, prefix+" 的 values 不能为空")
		}
		if field.Default != nil && len(field.Values) > 0 && !containsValue(field.Values, field.Default) {
			problems = append(problems, prefix+" 的 default 必须出现在 values 中")
		}
	case FieldString:
		if field.MaxLen != nil && *field.MaxLen <= 0 {
			problems = append(problems, prefix+" 的 maxLength 需为正数")
		}
		if field.Default != nil {
			if _, ok := field.Default.(string); !ok {
				problems = append(problems, prefix+" 的 default 需为字符串")
			}
		}
	default:
		problems = append(problems, prefix+" 的 type 需为 number/boolean/enum/string")
	}
	if strings.TrimSpace(field.Label) == "" {
		problems = append(problems, prefix+" 的 label 必填")
	}
	return problems
}

// validateRelativePath keeps packages from escaping their own directory.
func validateRelativePath(value, field string, required bool) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		if required {
			return field + " 必填"
		}
		return ""
	}
	if strings.HasPrefix(trimmed, "/") || strings.Contains(trimmed, "\\") {
		return field + " 需为包内相对路径"
	}
	if strings.Contains(trimmed, "://") {
		return field + " 不支持外部 URL"
	}
	cleaned := path.Clean(strings.TrimPrefix(trimmed, "./"))
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return field + " 不允许越出包目录"
	}
	return ""
}

func toFloat(value any) (float64, bool) {
	switch typed := value.(type) {
	case float64:
		return typed, true
	case float32:
		return float64(typed), true
	case int:
		return float64(typed), true
	case int64:
		return float64(typed), true
	case json.Number:
		parsed, err := typed.Float64()
		return parsed, err == nil
	}
	return 0, false
}

func outOfRange(value float64, min, max *float64) bool {
	if min != nil && value < *min {
		return true
	}
	if max != nil && value > *max {
		return true
	}
	return false
}

func containsValue(values []any, target any) bool {
	targetNumber, targetIsNumber := toFloat(target)
	for _, candidate := range values {
		if candidate == target {
			return true
		}
		if targetIsNumber {
			if number, ok := toFloat(candidate); ok && number == targetNumber {
				return true
			}
		}
	}
	return false
}
