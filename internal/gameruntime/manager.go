package gameruntime

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	p "github.com/o-daniel-guan/upside-down-lobby/internal/gameprotocol"
)

type instance struct {
	endpoint  p.Endpoint
	cmd       *exec.Cmd
	done      chan struct{}
	container string
	log       *os.File
}
type Manager struct {
	mu       sync.Mutex
	db       *sql.DB
	root     string
	running  map[string]*instance
	client   *http.Client
	logger   *slog.Logger
	closing  bool
	locks    map[string]*sync.Mutex
	launches sync.WaitGroup
	owner    string
}

func New(db *sql.DB, storage string, logger *slog.Logger) *Manager {
	root, _ := filepath.Abs(storage)
	return &Manager{db: db, root: root, running: map[string]*instance{}, locks: map[string]*sync.Mutex{}, client: &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, logger: logger}
}
func (m *Manager) Configured(ctx context.Context, id, version string) bool {
	_, err := m.Binding(ctx, id, version)
	return err == nil
}
func (m *Manager) Binding(ctx context.Context, id, version string) (p.Binding, error) {
	var b p.Binding
	var raw string
	err := m.db.QueryRowContext(ctx, `SELECT binding FROM game_runtimes WHERE game_id=? AND version=?`, id, version).Scan(&raw)
	if err != nil {
		return b, fmt.Errorf("游戏服务未配置: %s@%s: %w", id, version, err)
	}
	err = json.Unmarshal([]byte(raw), &b)
	return b, err
}
func (m *Manager) Register(ctx context.Context, b p.Binding) error {
	if existing, err := m.Binding(ctx, b.GameID, b.GameVersion); err == nil {
		a, _ := json.Marshal(existing)
		v, _ := json.Marshal(b)
		if string(a) != string(v) {
			return errors.New("运行配置已锁定，请使用新游戏版本")
		}
		_, err = m.Ensure(ctx, existing)
		return err
	}
	if err := b.Runtime.Validate(); err != nil {
		return err
	}
	if b.Runtime.Kind == "external" && b.Credential == "" {
		return errors.New("外部游戏服务必须配置访问密钥")
	}
	if _, err := m.Ensure(ctx, b); err != nil {
		return err
	}
	raw, err := json.Marshal(b)
	if err != nil {
		return err
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `INSERT INTO game_runtimes(game_id,version,binding) VALUES(?,?,?)`, b.GameID, b.GameVersion, string(raw)); err != nil {
		return err
	}
	return tx.Commit()
}
func (m *Manager) Prepare(ctx context.Context, id, version, packagePath string, spec *p.Runtime) error {
	if _, err := m.Binding(ctx, id, version); err == nil {
		b, _ := m.Binding(ctx, id, version)
		e, err := m.Ensure(ctx, b)
		if err != nil {
			return err
		}
		var info p.Info
		if err = m.call(ctx, e, "/v1/info", nil, &info); err != nil {
			return err
		}
		if info.Protocol != p.Protocol || info.GameID != id || info.EngineVersion != b.Runtime.EngineVersion {
			return errors.New("游戏服务身份不匹配")
		}
		return nil
	}
	if spec == nil {
		return errors.New("该版本未提供运行清单")
	}
	return m.Register(ctx, p.Binding{GameID: id, GameVersion: version, PackagePath: packagePath, Runtime: *spec})
}
func key(b p.Binding) string {
	raw, _ := json.Marshal(b)
	sum := sha256.Sum256(raw)
	return b.GameID + "-" + hex.EncodeToString(sum[:10])
}
func containerName(owner string, b p.Binding) string {
	raw, _ := json.Marshal(b)
	sum := sha256.Sum256(raw)
	return "lobby-game-" + owner + "-" + hex.EncodeToString(sum[:10])
}
func (m *Manager) artifact(b p.Binding, a p.Artifact) (string, error) {
	base := filepath.Join(m.root, filepath.FromSlash(b.PackagePath))
	file := filepath.Join(base, filepath.FromSlash(a.Path))
	rel, err := filepath.Rel(base, file)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", errors.New("运行文件路径无效")
	}
	info, err := os.Lstat(file)
	if err != nil || !info.Mode().IsRegular() {
		return "", errors.New("运行文件不存在或不是普通文件")
	}
	f, err := os.Open(file)
	if err != nil {
		return "", err
	}
	defer f.Close()
	sum := sha256.New()
	if _, err = io.Copy(sum, f); err != nil {
		return "", err
	}
	if hex.EncodeToString(sum.Sum(nil)) != a.SHA256 {
		return "", errors.New("运行文件 SHA256 不一致")
	}
	return file, nil
}
func (m *Manager) Ensure(ctx context.Context, b p.Binding) (p.Endpoint, error) {
	k := key(b)
	m.mu.Lock()
	lock := m.locks[k]
	if lock == nil {
		lock = &sync.Mutex{}
		m.locks[k] = lock
	}
	m.mu.Unlock()
	lock.Lock()
	defer lock.Unlock()
	m.mu.Lock()
	if m.closing {
		m.mu.Unlock()
		return p.Endpoint{}, errors.New("游戏运行管理器已关闭")
	}
	if inst := m.running[k]; inst != nil {
		alive := true
		if inst.done != nil {
			select {
			case <-inst.done:
				alive = false
			default:
			}
		}
		if alive {
			m.mu.Unlock()
			return inst.endpoint, nil
		}
		delete(m.running, k)
	}
	m.launches.Add(1)
	m.mu.Unlock()
	defer m.launches.Done()
	for _, a := range b.Runtime.Files {
		if _, err := m.artifact(b, a); err != nil {
			return p.Endpoint{}, err
		}
	}
	token := b.Credential
	if token == "" {
		raw := make([]byte, 32)
		if _, err := rand.Read(raw); err != nil {
			return p.Endpoint{}, err
		}
		token = hex.EncodeToString(raw)
	}
	inst := &instance{endpoint: p.Endpoint{Token: token}}
	switch b.Runtime.Kind {
	case "external":
		inst.endpoint.URL = strings.TrimRight(b.Runtime.URL, "/")
	case "executable":
		a, ok := b.Runtime.Executables[runtime.GOOS+"-"+runtime.GOARCH]
		if !ok {
			return p.Endpoint{}, fmt.Errorf("游戏包不包含 %s-%s 可执行文件", runtime.GOOS, runtime.GOARCH)
		}
		file, err := m.artifact(b, a)
		if err != nil {
			return p.Endpoint{}, err
		}
		if runtime.GOOS != "windows" {
			if err = os.Chmod(file, 0o755); err != nil {
				return p.Endpoint{}, err
			}
		}
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return p.Endpoint{}, err
		}
		port := listener.Addr().(*net.TCPAddr).Port
		listener.Close()
		inst.endpoint.URL = "http://127.0.0.1:" + strconv.Itoa(port)
		logDir := filepath.Join(m.root, "runtime-logs")
		if err = os.MkdirAll(logDir, 0o755); err != nil {
			return p.Endpoint{}, err
		}
		inst.log, err = os.OpenFile(filepath.Join(logDir, k+".log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return p.Endpoint{}, err
		}
		inst.cmd = exec.Command(file)
		inst.cmd.Dir = filepath.Dir(file)
		inst.cmd.Env = serviceEnv(token, port, "127.0.0.1")
		inst.cmd.Stdout = inst.log
		inst.cmd.Stderr = inst.log
		if err = inst.cmd.Start(); err != nil {
			inst.log.Close()
			return p.Endpoint{}, err
		}
		inst.done = make(chan struct{})
		go func() { _ = inst.cmd.Wait(); inst.log.Close(); close(inst.done) }()
	case "docker":
		if b.Runtime.Docker == nil {
			return p.Endpoint{}, errors.New("Docker 运行清单缺失")
		}
		d := b.Runtime.Docker
		archive, err := m.artifact(b, d.Artifact)
		if err != nil {
			return p.Endpoint{}, err
		}
		c, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		if out, err := exec.CommandContext(c, "docker", "load", "-i", archive).CombinedOutput(); err != nil {
			return p.Endpoint{}, fmt.Errorf("加载游戏镜像失败: %s: %w", out, err)
		}
		owner, err := m.ownerID()
		if err != nil {
			return p.Endpoint{}, err
		}
		inst.container = containerName(owner, b)
		_ = exec.CommandContext(c, "docker", "rm", "-f", inst.container).Run()
		portMapping := "127.0.0.1::" + strconv.Itoa(d.Port)
		host := "127.0.0.1"
		if os.Getenv("GAME_RUNTIME_DOCKER_NETWORK") != "" {
			portMapping = ""
			host = inst.container
		}
		platform, err := exec.CommandContext(c, "docker", "image", "inspect", d.Image, "--format", "{{.Os}}/{{.Architecture}}").Output()
		if err != nil {
			return p.Endpoint{}, err
		}
		args := []string{"run", "-d", "--platform", strings.TrimSpace(string(platform)), "--name", inst.container, "--label", "lobby.game.runtime=1", "--label", "lobby.runtime.owner=" + owner, "--cap-drop", "ALL", "--security-opt", "no-new-privileges", "--pids-limit", "128", "-e", "GAME_SERVICE_TOKEN=" + token, "-e", "GAME_SERVICE_PORT=" + strconv.Itoa(d.Port), "-e", "GAME_SERVICE_HOST=0.0.0.0"}
		if portMapping != "" {
			args = append(args, "-p", portMapping)
		} else {
			args = append(args, "--network", os.Getenv("GAME_RUNTIME_DOCKER_NETWORK"))
		}
		args = append(args, d.Image)
		if out, err := exec.CommandContext(c, "docker", args...).CombinedOutput(); err != nil {
			return p.Endpoint{}, fmt.Errorf("启动游戏容器失败: %s: %w", out, err)
		}
		port := d.Port
		if portMapping != "" {
			out, err := exec.CommandContext(c, "docker", "port", inst.container, strconv.Itoa(d.Port)+"/tcp").Output()
			if err != nil {
				m.stopInstance(inst)
				return p.Endpoint{}, err
			}
			_, s, e := net.SplitHostPort(strings.TrimSpace(string(out)))
			if e != nil {
				m.stopInstance(inst)
				return p.Endpoint{}, e
			}
			port, _ = strconv.Atoi(s)
		}
		inst.endpoint.URL = "http://" + net.JoinHostPort(host, strconv.Itoa(port))
	default:
		return p.Endpoint{}, errors.New("游戏运行模式无效")
	}
	deadline := time.Now().Add(20 * time.Second)
	var last error
	for time.Now().Before(deadline) {
		var info p.Info
		probe, cancel := context.WithTimeout(ctx, time.Second)
		err := m.call(probe, inst.endpoint, "/v1/info", nil, &info)
		cancel()
		if err == nil {
			if info.Protocol != p.Protocol || info.GameID != b.GameID || info.EngineVersion != b.Runtime.EngineVersion {
				m.stopInstance(inst)
				return p.Endpoint{}, errors.New("游戏服务协议、gameId 或引擎版本不匹配")
			}
			inst.endpoint.Info = info
			m.mu.Lock()
			if m.closing {
				m.mu.Unlock()
				m.stopInstance(inst)
				return p.Endpoint{}, errors.New("游戏管理器已关闭")
			}
			m.running[k] = inst
			m.mu.Unlock()
			return inst.endpoint, nil
		}
		last = err
		if b.Runtime.Kind == "external" {
			break
		}
		if inst.done != nil {
			select {
			case <-inst.done:
				m.stopInstance(inst)
				return p.Endpoint{}, errors.New("游戏进程已退出，请查看 runtime-logs")
			default:
			}
		}
		select {
		case <-ctx.Done():
			m.stopInstance(inst)
			return p.Endpoint{}, ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
	m.stopInstance(inst)
	return p.Endpoint{}, fmt.Errorf("游戏服务未就绪: %w", last)
}

func (m *Manager) ownerID() (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.owner != "" {
		return m.owner, nil
	}
	file := filepath.Join(m.root, ".runtime-owner")
	raw, err := os.ReadFile(file)
	if err == nil && len(strings.TrimSpace(string(raw))) == 24 {
		m.owner = strings.TrimSpace(string(raw))
		return m.owner, nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if err = os.MkdirAll(m.root, 0o755); err != nil {
		return "", err
	}
	value := make([]byte, 12)
	if _, err = rand.Read(value); err != nil {
		return "", err
	}
	m.owner = hex.EncodeToString(value)
	if err = os.WriteFile(file, []byte(m.owner), 0o600); err != nil {
		m.owner = ""
		return "", err
	}
	return m.owner, nil
}
func serviceEnv(token string, port int, host string) []string {
	out := []string{}
	for _, key := range []string{"PATH", "SystemRoot", "WINDIR", "TEMP", "TMP", "HOME", "LANG"} {
		if value := os.Getenv(key); value != "" {
			out = append(out, key+"="+value)
		}
	}
	return append(out, "GAME_SERVICE_TOKEN="+token, "GAME_SERVICE_PORT="+strconv.Itoa(port), "GAME_SERVICE_HOST="+host)
}
func (m *Manager) call(ctx context.Context, e p.Endpoint, path string, body any, target any) error {
	var in io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		in = bytes.NewReader(raw)
	}
	method := "GET"
	if body != nil {
		method = "POST"
	}
	req, err := http.NewRequestWithContext(ctx, method, e.URL+path, in)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+e.Token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := m.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, (32<<20)+1))
	if err != nil {
		return err
	}
	if len(data) > 32<<20 {
		return errors.New("游戏服务响应过大")
	}
	if resp.StatusCode != 200 {
		return fmt.Errorf("游戏服务返回 HTTP %d", resp.StatusCode)
	}
	return json.Unmarshal(data, target)
}
func (m *Manager) Evaluate(ctx context.Context, b p.Binding, request p.Request) (p.Response, error) {
	var out p.Response
	e, err := m.Ensure(ctx, b)
	if err != nil {
		return out, err
	}
	err = m.call(ctx, e, "/v1/evaluate", request, &out)
	if err != nil {
		m.mu.Lock()
		inst := m.running[key(b)]
		delete(m.running, key(b))
		m.mu.Unlock()
		if inst != nil {
			m.stopInstance(inst)
		}
		return out, fmt.Errorf("游戏服务暂时不可用，操作未提交: %w", err)
	}
	if out.Protocol != p.Protocol || out.EngineVersion != b.Runtime.EngineVersion {
		return out, errors.New("游戏服务响应版本不匹配")
	}
	if out.Error != "" {
		return out, errors.New(out.Error)
	}
	return out, nil
}
func (m *Manager) stopInstance(inst *instance) {
	if inst.cmd != nil && inst.cmd.Process != nil {
		_ = inst.cmd.Process.Kill()
		if inst.done != nil {
			<-inst.done
		}
	}
	if inst.container != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = exec.CommandContext(ctx, "docker", "rm", "-f", inst.container).Run()
	}
}
func (m *Manager) Close() {
	m.mu.Lock()
	m.closing = true
	m.mu.Unlock()
	m.launches.Wait()
	m.mu.Lock()
	all := m.running
	m.running = map[string]*instance{}
	m.mu.Unlock()
	for _, inst := range all {
		m.stopInstance(inst)
	}
}
