// Command linkgo 是链行 LinkGo（工作名）的桌面入口：
// 本地 HTTP 服务内嵌面板 + appcore 核心 + sing-box 子进程。
//
// 双击试用形态（Windows 单文件试用版，未经 Windows 真机验证）：
//   - 单文件版把官方 sing-box 引擎内嵌在程序里，第一次打开自动释放
//     到数据目录并校验哈希，不用解压、不用把几个文件放一起。
//   - 双击 LinkGo.exe 启动后自动用默认浏览器打开面板
//     http://127.0.0.1:18767（--no-open 可关）；控制台窗口保留，
//     能看到启动信息与报错，启动失败时窗口会停住等回车（--no-pause 可关）。
//   - 退出路径：面板「设置」里点「退出程序」（推荐，先恢复系统代理
//     再停引擎）、控制台按 Ctrl+C、直接关控制台窗口（Windows 下注册了
//     控制台关闭事件处理，尽量清理后退出）。
//   - 实在没机会清理的死法（任务管理器结束任务、崩溃、断电）靠
//     appcore 的启动残留恢复：下次打开程序会自动把系统代理恢复原值。
//   - 面板端口已被本程序占用时（重复双击），不报错退出，而是直接
//     打开已在运行的那个面板；被别的程序占用才报错并停住窗口说明。
//
// 面板内嵌方式：go:embed 只能嵌本目录及子目录文件，不能跨目录引用
// ../../ui/panel.html，所以 ui/panel.html 是源文件，本目录 panel.html
// 是它的复制件并被 embed；panel_sync_test.go 校验两份逐字节一致，
// 改面板时改 ui/panel.html 后同步复制过来（见 docs/windows-prototype.md）。
//
// 用法：
//
//	linkgo [--port 18767] [--data-dir <目录>] [--singbox <路径>]
//	       [--no-rulesets] [--no-open] [--no-pause] [--version]
//
// 只监听 127.0.0.1。Windows 下连接时写系统代理、断开/退出恢复原值；
// 非 Windows 不自动改系统代理（面板明示）。TUN 本阶段未接入。
package main

import (
	"bufio"
	_ "embed"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"linkgo/internal/appcore"
)

//go:embed panel.html
var panelHTML []byte

func main() {
	port := flag.Int("port", appcore.DefaultPanelPort, "面板监听端口（只绑 127.0.0.1）")
	dataDir := flag.String("data-dir", "", "数据目录（默认：Windows %LOCALAPPDATA%\\LinkGo，其余用户配置目录/linkgo）")
	singboxPath := flag.String("singbox", "", "sing-box 二进制路径（默认按 LINKGO_SINGBOX_PATH/数据目录/程序旁/PATH 查找）")
	noRuleSets := flag.Bool("no-rulesets", false, "关闭规则集（离线验证用；规则模式降级为私有网段直连、其余代理）")
	noOpen := flag.Bool("no-open", false, "启动后不自动打开浏览器面板")
	noPause := flag.Bool("no-pause", false, "启动失败时不停住控制台窗口等回车（Windows 双击时默认停住，方便看报错）")
	showVersion := flag.Bool("version", false, "显示版本号后退出")
	flag.Parse()

	if *showVersion {
		fmt.Printf("链行 LinkGo %s %s\n", appcore.AppVersion, appcore.AppVersionNote)
		return
	}

	// fatal 打印原因后退出；Windows 双击启动时停住窗口，不然报错一闪而过。
	fatal := func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, format+"\n", args...)
		pauseBeforeExit(*noPause)
		os.Exit(1)
	}

	dir := *dataDir
	if dir == "" {
		var err error
		dir, err = appcore.DefaultDataDir()
		if err != nil {
			fatal("找不到数据目录：%v", err)
		}
	}

	addr := net.JoinHostPort("127.0.0.1", fmt.Sprint(*port))
	panelURL := "http://" + addr

	// 先占面板端口再建核心：重复双击时第二个实例在这里就发现已有实例，
	// 直接打开它的面板退出，不会去动系统代理残留检查、更不会抢引擎。
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		if probeExistingPanel(panelURL) {
			fmt.Printf("链行 LinkGo 已经在运行了，面板在这里：%s\n", panelURL)
			if !*noOpen {
				if oerr := openBrowser(panelURL); oerr != nil {
					fmt.Printf("没能自动打开浏览器，请手动打开上面的地址。\n")
				}
			}
			return
		}
		fatal("面板端口 %s 被别的程序占用或无法监听：%v\n请先关掉占用这个端口的程序，再重新打开链行 LinkGo。", addr, err)
	}

	// 运行日志：程序若被杀毒软件杀掉或意外退出，数据目录里留一行记录，
	// 下次打开能看出上次是正常退出还是没了（不记订阅/节点内容）。
	runLog := func(msg string) {
		f, err := os.OpenFile(dir+"/linkgo-run.log", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return
		}
		_, _ = fmt.Fprintf(f, "%s %s\n", time.Now().Format("2006-01-02 15:04:05"), msg)
		_ = f.Close()
	}
	_ = os.MkdirAll(dir, 0o700)
	runLog("启动 链行 LinkGo " + appcore.AppVersion)

	var core *appcore.Core
	var server *http.Server
	var shutdownOnce sync.Once
	var quitRequested atomic.Bool
	// shutdown 是所有退出路径的统一清理：恢复系统代理、停引擎、关服务。
	shutdown := func() {
		shutdownOnce.Do(func() {
			if core != nil {
				core.Shutdown()
			}
			if server != nil {
				_ = server.Close()
			}
		})
	}

	// 单文件版：没显式指定引擎时，先把内嵌引擎释放到数据目录。
	// 释放失败就停住说明，不开一个连不上的面板让用户白试。
	enginePath := *singboxPath
	if enginePath == "" {
		if files := embeddedEngineFiles(); len(files) > 0 {
			fmt.Println("正在准备连接引擎（第一次打开稍等几秒）…")
			ep, eerr := appcore.EnsureEmbeddedEngine(dir, files)
			if eerr != nil {
				_ = ln.Close()
				fatal("连接引擎准备失败：%v\n请把这个黑色窗口拍照反馈；也可能是杀毒软件拦了，先不要乱点允许。", eerr)
			}
			enginePath = ep
		}
	}

	core, err = appcore.New(appcore.Options{
		DataDir:         dir,
		EnginePath:      enginePath,
		DisableRuleSets: *noRuleSets,
		QuitFunc:        func() { quitRequested.Store(true); runLog("面板退出程序"); shutdown() },
	})
	if err != nil {
		_ = ln.Close()
		fatal("启动失败：%v", err)
	}

	server = &http.Server{
		Handler:           core.Handler(panelHTML),
		ReadHeaderTimeout: 10 * time.Second,
	}

	st := core.Status()
	fmt.Printf("链行 LinkGo %s %s 已启动，面板：%s\n", appcore.AppVersion, appcore.AppVersionNote, panelURL)
	fmt.Printf("数据目录：%s\n", dir)
	if st.Engine.Available {
		fmt.Printf("sing-box 引擎：%s（锁定版本 %s）\n", st.Engine.FileName, st.Engine.PinnedVersion)
	} else {
		fmt.Printf("还没找到 sing-box 引擎（锁定版本 %s）。面板可先打开导入，但连接会失败，请把这个黑色窗口拍照反馈。\n", st.Engine.PinnedVersion)
	}
	if st.Note != "" {
		// 如启动时自动恢复了残留系统代理，控制台也明示。
		fmt.Println(st.Note)
	}
	fmt.Println("退出：在面板「设置」里点「退出程序」，或在此窗口按 Ctrl+C（都会恢复系统代理、停止引擎）。")
	fmt.Println("注意：只关浏览器标签不会退出程序；这个控制台窗口开着，程序就在运行。")

	// Ctrl+C / SIGTERM / 关终端（SIGHUP）退出清理。
	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	go func() {
		<-sigCh
		shutdown()
	}()

	// Windows 关控制台窗口/注销/关机事件：尽量清理后退出
	// （非 Windows 为 no-op，靠上面的信号）。
	registerConsoleCloseHandler(func() {
		shutdown()
		os.Exit(0)
	})

	if !*noOpen {
		go func() {
			if oerr := openBrowser(panelURL); oerr != nil {
				fmt.Printf("没能自动打开浏览器，请手动打开 %s\n", panelURL)
			}
		}()
	}

	// 自动连接开着且已导入节点时，启动后自动连接（设置页开关）。
	go core.AutoConnectOnStartup()

	if err := server.Serve(ln); err != nil && err != http.ErrServerClosed {
		fmt.Fprintln(os.Stderr, "服务退出：", err)
		runLog("服务意外退出：" + err.Error())
		shutdown()
		pauseBeforeExit(*noPause)
		os.Exit(1)
	}
	shutdown()
	runLog("已退出")
	if !quitRequested.Load() {
		// 不是从面板退出的（关窗口/Ctrl+C 除外都会走到这里）：停住窗口
		// 让用户看清并拍照，不要无声消失。
		fmt.Println("程序已退出。如果不是你关的，请把这个黑色窗口拍照反馈。")
		pauseBeforeExit(*noPause)
	}
}

// probeExistingPanel 判断面板端口上是否已经有一个链行 LinkGo 在运行
// （重复双击时打开已有面板，而不是报端口占用）。
func probeExistingPanel(panelURL string) bool {
	client := &http.Client{Timeout: 800 * time.Millisecond}
	resp, err := client.Get(panelURL + "/api/status")
	if err != nil {
		return false
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	var st struct {
		State  string `json:"state"`
		Engine struct {
			PinnedVersion string `json:"pinnedVersion"`
		} `json:"engine"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
		return false
	}
	switch st.State {
	case appcore.StateDisconnected, appcore.StateConnecting,
		appcore.StateConnected, appcore.StateFailed:
		return st.Engine.PinnedVersion != ""
	}
	return false
}

// pauseBeforeExit 在 Windows 双击启动失败时停住控制台窗口等回车，
// 免得报错一闪而过。非 Windows、--no-pause、或 stdin 不是控制台时不停。
func pauseBeforeExit(noPause bool) {
	if noPause || runtime.GOOS != "windows" {
		return
	}
	fi, err := os.Stdin.Stat()
	if err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		return
	}
	fmt.Println("按回车键关闭这个窗口…")
	_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
}
