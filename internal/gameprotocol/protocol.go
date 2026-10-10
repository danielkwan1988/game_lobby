package gameprotocol

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strings"
)

const Protocol = "lobby-game/1"

type Artifact struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}
type Docker struct {
	Artifact
	Image string `json:"image"`
	Port  int    `json:"port"`
}
type Runtime struct {
	Protocol      string              `json:"protocol"`
	EngineVersion string              `json:"engineVersion"`
	Kind          string              `json:"kind"`
	Executables   map[string]Artifact `json:"executables,omitempty"`
	Files         []Artifact          `json:"files,omitempty"`
	Docker        *Docker             `json:"docker,omitempty"`
	URL           string              `json:"url,omitempty"`
	Token         string              `json:"-"`
}
type Info struct {
	Protocol      string `json:"protocol"`
	GameID        string `json:"gameId"`
	EngineVersion string `json:"engineVersion"`
}
type Request struct {
	Protocol      string          `json:"protocol"`
	GameID        string          `json:"gameId"`
	EngineVersion string          `json:"engineVersion"`
	Operation     string          `json:"operation"`
	Options       json.RawMessage `json:"options"`
	State         json.RawMessage `json:"state,omitempty"`
	Seat          int             `json:"seat"`
	Action        map[string]any  `json:"action,omitempty"`
	Now           int64           `json:"now"`
}
type Response struct {
	Protocol      string                     `json:"protocol"`
	EngineVersion string                     `json:"engineVersion"`
	State         json.RawMessage            `json:"state"`
	Views         map[string]json.RawMessage `json:"views"`
	Meta          map[string]any             `json:"meta"`
	Result        map[string]any             `json:"result,omitempty"`
	Capacity      int                        `json:"capacity"`
	Changed       bool                       `json:"changed"`
	Error         string                     `json:"error,omitempty"`
}
type Binding struct {
	GameID      string  `json:"gameId"`
	GameVersion string  `json:"gameVersion"`
	PackagePath string  `json:"packagePath"`
	Runtime     Runtime `json:"runtime"`
	Credential  string  `json:"credential,omitempty"`
}
type Endpoint struct {
	URL   string
	Token string
	Info  Info
}
type Provider interface {
	Configured(context.Context, string, string) bool
	Evaluate(context.Context, Binding, Request) (Response, error)
	Binding(context.Context, string, string) (Binding, error)
}

var hashPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

func (r Runtime) Artifacts() map[string]Artifact {
	out := map[string]Artifact{}
	for platform, a := range r.Executables {
		out[platform] = a
	}
	for i, a := range r.Files {
		out[fmt.Sprint("file-", i)] = a
	}
	if r.Docker != nil {
		out["docker"] = r.Docker.Artifact
	}
	return out
}
func (r Runtime) Validate() error {
	if r.Protocol != Protocol {
		return fmt.Errorf("runtime.protocol 必须是 %s", Protocol)
	}
	if len(r.EngineVersion) == 0 || len(r.EngineVersion) > 32 {
		return fmt.Errorf("runtime.engineVersion 需要1至32字符")
	}
	switch r.Kind {
	case "executable":
		if len(r.Executables) == 0 {
			return fmt.Errorf("缺少 runtime.executables")
		}
	case "docker":
		if r.Docker == nil {
			return fmt.Errorf("缺少 runtime.docker")
		}
	case "external":
		u, e := url.Parse(r.URL)
		if e != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return fmt.Errorf("runtime.url 无效")
		}
	default:
		return fmt.Errorf("runtime.kind 只支持 executable、docker、external")
	}
	for _, a := range r.Artifacts() {
		p := path.Clean(a.Path)
		if !strings.HasPrefix(p, "runtime/") || p != a.Path || strings.ContainsAny(p, "\\:") || !hashPattern.MatchString(a.SHA256) {
			return fmt.Errorf("运行文件必须位于 runtime/ 且声明 SHA256")
		}
	}
	if r.Docker != nil {
		if !strings.HasPrefix(r.Docker.Image, "sha256:") || !hashPattern.MatchString(strings.TrimPrefix(r.Docker.Image, "sha256:")) {
			return fmt.Errorf("Docker 镜像必须声明完整 image ID")
		}
		if r.Docker.Port < 1 || r.Docker.Port > 65535 {
			return fmt.Errorf("Docker 服务端口无效")
		}
	}
	return nil
}
