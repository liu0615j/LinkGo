package appcore

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"linkgo/internal/configimport"
	"linkgo/internal/singboxgen"
)

// PinnedSingBoxVersion 是锁定的 sing-box 官方版本（与 singboxgen 的
// 1.12+ schema 基线一致）。获取与校验方式见 docs/windows-prototype.md
// 与 THIRD_PARTY_NOTICES.md。升级须回归 singboxgen 与本包测试。
const PinnedSingBoxVersion = "1.14.9"

// engineBinaryName 是当前平台的 sing-box 可执行文件名。
func engineBinaryName() string {
	if runtime.GOOS == "windows" {
		return "sing-box.exe"
	}
	return "sing-box"
}

// FindEngine 按约定顺序定位 sing-box 二进制：
//  1. Options.EnginePath（显式指定）
//  2. 环境变量 LINKGO_SINGBOX_PATH
//  3. 数据目录下 sing-box(.exe)
//  4. 程序同目录下 sing-box(.exe)
//  5. PATH 中的 sing-box
//
// 找不到返回空字符串。
func (c *Core) FindEngine() string {
	candidates := []string{}
	if c.opts.EnginePath != "" {
		candidates = append(candidates, c.opts.EnginePath)
	}
	if env := os.Getenv("LINKGO_SINGBOX_PATH"); env != "" {
		candidates = append(candidates, env)
	}
	candidates = append(candidates, filepath.Join(c.opts.DataDir, engineBinaryName()))
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), engineBinaryName()))
	}
	for _, p := range candidates {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	if p, err := exec.LookPath(engineBinaryName()); err == nil {
		return p
	}
	return ""
}

// startEngine 生成配置 → sing-box check 预检 → 启动子进程 → 等 mixed 端口监听。
// 任一步失败都返回中文原因，且不留半截进程。
func (c *Core) startEngine(nodes []configimport.Node, genOpts singboxgen.Options) error {
	enginePath := c.FindEngine()
	if enginePath == "" {
		return fmt.Errorf("找不到 sing-box 引擎程序。请把官方 sing-box %s 放到数据目录或程序旁边，或设置环境变量 LINKGO_SINGBOX_PATH（见 docs/windows-prototype.md）", PinnedSingBoxVersion)
	}
	res, err := singboxgen.Generate(nodes, genOpts)
	if err != nil {
		return err
	}
	// 生成的配置含节点凭据，0600 落盘。
	if err := os.WriteFile(c.configPath(), res.Config, 0o600); err != nil {
		return fmt.Errorf("写引擎配置失败：%v", err)
	}
	_ = os.Chmod(c.configPath(), 0o600)

	// 预检：sing-box check -c <config>
	checkCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	checkCmd := exec.CommandContext(checkCtx, enginePath, "check", "-c", c.configPath())
	hideWindow(checkCmd)
	var checkOut bytes.Buffer
	checkCmd.Stdout = &checkOut
	checkCmd.Stderr = &checkOut
	if err := checkCmd.Run(); err != nil {
		return fmt.Errorf("引擎配置校验没通过：%s", tailText(checkOut.String(), 400))
	}

	eng, err := startEngineProc(enginePath, c.configPath(), c.opts.MixedPort, c.engineLogs, c.onEngineExit)
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.engine = eng
	c.mu.Unlock()

	if err := eng.waitListening(c.opts.StartTimeout); err != nil {
		c.mu.Lock()
		if c.engine == eng {
			c.engine = nil
		}
		c.mu.Unlock()
		eng.stop()
		return err
	}
	return nil
}

// engineProc 是一个 sing-box 子进程。
type engineProc struct {
	cmd     *exec.Cmd
	port    int
	done    chan struct{}
	exitErr error
	once    sync.Once
}

func startEngineProc(enginePath, configPath string, mixedPort int, logs *logBuffer, onExit func(*engineProc, error)) (*engineProc, error) {
	cmd := exec.Command(enginePath, "run", "-c", configPath)
	hideWindow(cmd)
	// 给子进程的环境只加端口/配置路径（测试 stub 也靠它知道监听哪），
	// 不传任何订阅/凭据。
	cmd.Env = append(os.Environ(),
		"LINKGO_MIXED_PORT="+strconv.Itoa(mixedPort),
		"LINKGO_CONFIG="+configPath,
	)
	w := &logWriter{logs: logs}
	cmd.Stdout = w
	cmd.Stderr = w
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("启动引擎失败：%v", err)
	}
	eng := &engineProc{cmd: cmd, port: mixedPort, done: make(chan struct{})}
	go func() {
		err := cmd.Wait()
		eng.exitErr = err
		close(eng.done)
		if onExit != nil {
			onExit(eng, err)
		}
	}()
	return eng, nil
}

// waitListening 等 mixed 端口能连上，或进程先退出/超时。
func (e *engineProc) waitListening(timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(e.port))
	for {
		select {
		case <-e.done:
			if e.exitErr != nil {
				return fmt.Errorf("引擎启动后马上退出了：%v（看数据页日志）", e.exitErr)
			}
			return fmt.Errorf("引擎启动后马上退出了（看数据页日志）")
		default:
		}
		conn, err := net.DialTimeout("tcp", addr, 300*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("引擎在 %s 内没监听本地端口 %d，可能端口被占用或引擎启动卡住（看数据页日志）", timeout, e.port)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// stop 停止子进程：先礼貌终止，超时强杀。幂等。
// 总等待封顶 5 秒：cmd.Wait 可能因输出管道被子进程占住而久等，
// 断开/退出绝不能无限卡住（2026-12-18 真机大圆圈关不掉后加固）。
func (e *engineProc) stop() {
	e.once.Do(func() {
		terminateProcess(e.cmd.Process)
		select {
		case <-e.done:
			return
		case <-time.After(3 * time.Second):
		}
		_ = e.cmd.Process.Kill()
		select {
		case <-e.done:
		case <-time.After(2 * time.Second):
		}
	})
}

func tailText(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) > max {
		s = "…" + s[len(s)-max:]
	}
	if s == "" {
		return "（引擎没给出原因）"
	}
	return s
}

// logBuffer 是有界日志尾缓冲。
type logBuffer struct {
	mu    sync.Mutex
	lines []string
	max   int
}

func newLogBuffer(max int) *logBuffer { return &logBuffer{max: max} }

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func (b *logBuffer) add(line string) {
	line = ansiRe.ReplaceAllString(strings.TrimRight(line, "\r\n"), "")
	if strings.TrimSpace(line) == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.lines = append(b.lines, line)
	if len(b.lines) > b.max {
		b.lines = b.lines[len(b.lines)-b.max:]
	}
}

func (b *logBuffer) tail() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]string, len(b.lines))
	copy(out, b.lines)
	return out
}

// logWriter 把子进程输出按行写入 logBuffer。
type logWriter struct {
	logs *logBuffer
	mu   sync.Mutex
	buf  []byte
}

func (w *logWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			break
		}
		w.logs.add(string(w.buf[:i]))
		w.buf = w.buf[i+1:]
	}
	if len(w.buf) > 8192 { // 防无换行长输出撑爆
		w.logs.add(string(w.buf))
		w.buf = nil
	}
	return len(p), nil
}
