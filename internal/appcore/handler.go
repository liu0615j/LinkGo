package appcore

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// Handler 返回面板 HTTP API（契约见 docs/windows-prototype.md）。
// panelHTML 为内嵌面板页面，GET / 返回它。
// 只应监听 127.0.0.1；handler 额外拒绝非回环来源，双保险。
func (c *Core) Handler(panelHTML []byte) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(panelHTML)
	})
	mux.HandleFunc("/api/status", c.handleStatus)
	mux.HandleFunc("/api/logs", c.handleLogs)
	mux.HandleFunc("/api/import", c.handleImport)
	mux.HandleFunc("/api/connect", c.handleAction(func() error { return c.Connect() }))
	mux.HandleFunc("/api/disconnect", c.handleAction(func() error { return c.Disconnect() }))
	mux.HandleFunc("/api/clear", c.handleAction(func() error { return c.ClearProfile() }))
	mux.HandleFunc("/api/delete-source", c.handleDeleteSource)
	mux.HandleFunc("/api/update-source", c.handleUpdateSource)
	mux.HandleFunc("/api/mode", c.handleMode)
	mux.HandleFunc("/api/share", c.handleShare)
	mux.HandleFunc("/api/settings", c.handleSettings)
	mux.HandleFunc("/api/select", c.handleSelect)
	mux.HandleFunc("/api/delay", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		c.logs.add("收到面板请求：" + r.URL.Path)
		var req struct {
			SourceID string `json:"sourceId"`
		}
		_ = decodeJSONBody(r, &req)
		c.writeResult(w, c.TestDelaysForSource(r.Context(), strings.TrimSpace(req.SourceID)))
	})
	mux.HandleFunc("/api/quit", c.handleQuit)
	return loopbackOnly(mux)
}

func loopbackOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			host = r.RemoteAddr
		}
		ip := net.ParseIP(host)
		if ip == nil || !ip.IsLoopback() {
			http.Error(w, "只允许本机访问", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// writeResult 成功返回状态；失败返回 {error, status}，面板据此显示中文原因。
func (c *Core) writeResult(w http.ResponseWriter, err error) {
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":  err.Error(),
			"status": c.Status(),
		})
		return
	}
	writeJSON(w, http.StatusOK, c.Status())
}

func (c *Core) handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, http.StatusOK, c.Status())
}

func (c *Core) handleLogs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"logs": c.Logs(), "engineLogs": c.EngineLogs()})
}

type importRequest struct {
	URL  string `json:"url"`
	Text string `json:"text"`
	Name string `json:"name"`
}

func (c *Core) handleImport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req importRequest
	if err := decodeJSONBody(r, &req); err != nil {
		c.writeResult(w, err)
		return
	}
	var err error
	switch {
	case strings.TrimSpace(req.URL) != "":
		err = c.ImportURL(r.Context(), strings.TrimSpace(req.URL))
	case strings.TrimSpace(req.Text) != "":
		err = c.ImportText(req.Name, req.Text)
	default:
		err = errString("请粘贴订阅链接或节点内容再导入")
	}
	c.writeResult(w, err)
}

func (c *Core) handleAction(fn func() error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		c.logs.add("收到面板请求：" + r.URL.Path)
		c.writeResult(w, fn())
	}
}

func (c *Core) handleDeleteSource(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		ID string `json:"id"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		c.writeResult(w, err)
		return
	}
	c.logs.add("收到面板请求：/api/delete-source")
	c.writeResult(w, c.DeleteSource(strings.TrimSpace(req.ID)))
}

func (c *Core) handleMode(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Mode string `json:"mode"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		c.writeResult(w, err)
		return
	}
	c.writeResult(w, c.SetMode(req.Mode))
}

func (c *Core) handleShare(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		c.writeResult(w, err)
		return
	}
	c.logs.add("收到面板请求：/api/share 目标=" + onOff(req.Enabled))
	c.writeResult(w, c.SetShare(req.Enabled))
}

func (c *Core) handleSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Key     string `json:"key"`
		Enabled bool   `json:"enabled"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		c.writeResult(w, err)
		return
	}
	c.logs.add("收到面板请求：/api/settings " + req.Key + " 目标=" + onOff(req.Enabled))
	c.writeResult(w, c.SetSetting(req.Key, req.Enabled))
}

func (c *Core) handleSelect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Tag string `json:"tag"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		c.writeResult(w, err)
		return
	}
	c.writeResult(w, c.SelectNode(req.Tag))
}

func decodeJSONBody(r *http.Request, v any) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, 11<<20))
	if err != nil {
		return errString("读取请求失败")
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return nil // 空 body 按零值处理（connect 等无参动作）
	}
	if err := json.Unmarshal(body, v); err != nil {
		return errString("请求格式不对")
	}
	return nil
}

type errString string

func (e errString) Error() string { return string(e) }

// handleQuit 面板「退出程序」：先回响应让面板显示「已退出」，
// 再恢复系统代理、停引擎，最后调入口的 QuitFunc 关服务结束进程。
// 只允许回环来源（loopbackOnly 已挡非本机），且只接受 POST，
// 避免浏览器预取/误点链接把程序关掉。
func (c *Core) handleQuit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if c.opts.QuitFunc == nil {
		c.writeResult(w, errString("退出入口未接入：请重新双击程序打开面板再退出"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"message": "程序正在退出：恢复系统代理、停止引擎后关闭。可以关掉这个网页了。",
	})
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	quit := c.opts.QuitFunc
	go func() {
		// 给响应留足送达时间再清理退出，免得面板把正常退出误报成
		// Failed to fetch（2026-12-18 真机出现过）。
		time.Sleep(600 * time.Millisecond)
		c.Shutdown()
		quit()
	}()
}

func (c *Core) handleUpdateSource(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		ID string `json:"id"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		c.writeResult(w, err)
		return
	}
	c.logs.add("收到面板请求：/api/update-source")
	c.writeResult(w, c.UpdateSource(r.Context(), strings.TrimSpace(req.ID)))
}
