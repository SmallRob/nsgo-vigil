package fleet

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type apiClient struct {
	baseURL    string
	http       *http.Client
	actionHTTP *http.Client
	streamHTTP *http.Client
	serverRoot string
}

func newAPIClient(serverRoot, host string, port int) *apiClient {
	transport := &http.Transport{
		MaxIdleConns:        16,
		MaxIdleConnsPerHost: 8,
		IdleConnTimeout:     60 * time.Second,
		DialContext: (&net.Dialer{
			Timeout: 3 * time.Second,
		}).DialContext,
	}
	return &apiClient{
		baseURL:    fmt.Sprintf("http://%s:%d", host, port),
		serverRoot: serverRoot,
		http: &http.Client{
			Transport: transport,
			Timeout:   10 * time.Second,
		},
		actionHTTP: &http.Client{
			Transport: transport,
			Timeout:   150 * time.Second,
		},
		streamHTTP: &http.Client{
			Transport: transport,
			Timeout:   0, // SSE 长连接由 ctx 管理
		},
	}
}

// withHost appends host_id when a non-local host is selected.
func withHost(path, hostID string) string {
	if hostID == "" {
		return path
	}
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	return path + sep + "host_id=" + url.QueryEscape(hostID)
}

func (c *apiClient) getJSON(path string, out any) error {
	req, err := http.NewRequest("GET", c.baseURL+path, nil)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func (c *apiClient) putSettings(patch map[string]any) (Settings, error) {
	b, _ := json.Marshal(patch)
	req, err := http.NewRequest("PUT", c.baseURL+"/api/settings", bytes.NewReader(b))
	if err != nil {
		return Settings{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.actionHTTP.Do(req)
	if err != nil {
		return Settings{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		bb, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return Settings{}, fmt.Errorf("%s", strings.TrimSpace(string(bb)))
	}
	var env struct {
		Settings Settings `json:"settings"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		return Settings{}, err
	}
	return env.Settings, nil
}

// putJSON sends a JSON body to a PUT endpoint and decodes the response.
func (c *apiClient) putJSON(path string, body any, out any) error {
	b, _ := json.Marshal(body)
	req, err := http.NewRequest("PUT", c.baseURL+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.actionHTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		bb, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("%s", strings.TrimSpace(string(bb)))
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// postJSON sends an empty POST to a JSON endpoint and decodes the response.
func (c *apiClient) postJSON(path string, out any) error {
	req, err := http.NewRequest("POST", c.baseURL+path, nil)
	if err != nil {
		return err
	}
	resp, err := c.actionHTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		bb, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("%s", strings.TrimSpace(string(bb)))
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func (c *apiClient) resetSettings() (Settings, error) {
	req, err := http.NewRequest("POST", c.baseURL+"/api/settings/reset", nil)
	if err != nil {
		return Settings{}, err
	}
	resp, err := c.actionHTTP.Do(req)
	if err != nil {
		return Settings{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		bb, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return Settings{}, fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(bb)))
	}
	var env struct {
		Settings Settings `json:"settings"`
	}
	err = json.NewDecoder(resp.Body).Decode(&env)
	return env.Settings, err
}

func (c *apiClient) postAction(action string) (map[string]any, error) {
	req, err := http.NewRequest("POST", c.baseURL+"/api/actions/"+url.PathEscape(action), nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.actionHTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		bb, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(bb)))
	}
	var env struct {
		OK     bool           `json:"ok"`
		Result map[string]any `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		return nil, err
	}
	return env.Result, nil
}

func (c *apiClient) healthOK(timeout time.Duration) bool {
	hc := &http.Client{Timeout: timeout}
	resp, err := hc.Get(c.baseURL + "/api/health")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 512))
	return resp.StatusCode == http.StatusOK
}

// ensureDaemon launches the backend silently when it is not running and waits
// for /api/health to answer.
func (c *apiClient) ensureDaemon(logf func(string, ...any)) error {
	if c.healthOK(1500 * time.Millisecond) {
		return nil
	}
	if portOpen(portFromBase(c.baseURL)) {
		deadline := time.Now().Add(20 * time.Second)
		for time.Now().Before(deadline) {
			if c.healthOK(time.Second) {
				return nil
			}
			time.Sleep(400 * time.Millisecond)
		}
	}

	pyExe := serverPython(c.serverRoot)
	if pyExe == "" {
		return fmt.Errorf("未找到服务端虚拟环境（%s/.venv），请先启动 Vigil 服务端或运行 apps/server 的安装脚本", c.serverRoot)
	}
	mainPy := filepath.Join(c.serverRoot, "server", "main.py")
	if _, err := os.Stat(mainPy); err != nil {
		mainPy = filepath.Join(c.serverRoot, "main.py")
	}
	if _, err := os.Stat(mainPy); err != nil {
		return fmt.Errorf("未找到服务端入口 main.py（%s）", c.serverRoot)
	}
	logDir := filepath.Join(c.serverRoot, "logs")
	_ = os.MkdirAll(logDir, 0o755)
	out, err := os.OpenFile(filepath.Join(logDir, "daemon.out"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		out = nil
	}
	cmd := exec.Command(pyExe, mainPy)
	cmd.Dir = filepath.Dir(mainPy)
	cmd.Stdin = nil
	if out != nil {
		cmd.Stdout = out
		cmd.Stderr = out
	} else {
		cmd.Stdout = io.Discard
		cmd.Stderr = io.Discard
	}
	cmd.SysProcAttr = sysProcAttrNoWindow()
	err = cmd.Start()
	if out != nil {
		_ = out.Close()
	}
	if err != nil {
		return fmt.Errorf("拉起守护进程失败: %w", err)
	}
	_ = cmd.Process.Release()
	logf("已拉起后端守护进程 pid=%d", cmd.Process.Pid)

	deadline := time.Now().Add(25 * time.Second)
	for time.Now().Before(deadline) {
		if c.healthOK(time.Second) {
			return nil
		}
		time.Sleep(400 * time.Millisecond)
	}
	return fmt.Errorf("守护进程启动超时（25 秒内 /api/health 未就绪）")
}

func serverPython(serverRoot string) string {
	if v := os.Getenv("VIGIL_SERVER_PYTHON"); v != "" {
		return v
	}
	candidates := []string{
		filepath.Join(serverRoot, ".venv", "Scripts", "pythonw.exe"),
		filepath.Join(serverRoot, ".venv", "Scripts", "python.exe"),
		filepath.Join(serverRoot, ".venv", "bin", "python3"),
		filepath.Join(serverRoot, ".venv", "bin", "python"),
	}
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

func portFromBase(base string) string {
	u, err := url.Parse(base)
	if err != nil {
		return "8752"
	}
	return u.Port()
}

func portOpen(port string) bool {
	c, err := net.DialTimeout("tcp", "127.0.0.1:"+port, 500*time.Millisecond)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// sseStream consumes /api/stream, reconnecting on failure or a 15s silence.
func (c *apiClient) sseStream(ctx context.Context, onPayload func(SSEPayload), onState func(bool)) {
	backoff := 2 * time.Second
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		streamCtx, cancel := context.WithCancel(ctx)
		var lastMu sync.Mutex
		lastMsg := time.Now()

		req, err := http.NewRequestWithContext(streamCtx, "GET", c.baseURL+"/api/stream", nil)
		if err != nil {
			cancel()
			return
		}
		req.Header.Set("Accept", "text/event-stream")
		req.Header.Set("Cache-Control", "no-cache")
		resp, err := c.streamHTTP.Do(req)
		if err != nil {
			cancel()
			onState(false)
			if !sleepCtx(ctx, backoff) {
				return
			}
			if backoff < 10*time.Second {
				backoff *= 2
			}
			continue
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			cancel()
			onState(false)
			sleepCtx(ctx, backoff)
			continue
		}
		backoff = 2 * time.Second
		onState(true)

		doneWatch := make(chan struct{})
		go func() {
			t := time.NewTicker(4 * time.Second)
			defer t.Stop()
			for {
				select {
				case <-doneWatch:
					return
				case <-streamCtx.Done():
					return
				case now := <-t.C:
					lastMu.Lock()
					idle := now.Sub(lastMsg)
					lastMu.Unlock()
					if idle > 15*time.Second {
						cancel()
						return
					}
				}
			}
		}()

		reader := bufio.NewReaderSize(resp.Body, 64*1024)
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				break
			}
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "data:") {
				data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
				var p SSEPayload
				if json.Unmarshal([]byte(data), &p) == nil {
					lastMu.Lock()
					lastMsg = time.Now()
					lastMu.Unlock()
					onPayload(p)
				}
			}
		}
		close(doneWatch)
		resp.Body.Close()
		cancel()
		onState(false)
		if !sleepCtx(ctx, 2*time.Second) {
			return
		}
	}
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// openInBrowser hands a URL to the platform's default handler.
func openInBrowser(target string) {
	_ = openTarget(target)
}

func openInNotepad(path string) {
	if _, err := os.Stat(path); err != nil {
		_ = os.MkdirAll(filepath.Dir(path), 0o755)
		_ = os.WriteFile(path, []byte{}, 0o644)
	}
	_ = openTarget(path)
}
