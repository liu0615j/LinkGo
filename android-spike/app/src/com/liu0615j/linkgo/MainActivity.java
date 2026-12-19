package com.liu0615j.linkgo;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.Intent;
import android.content.SharedPreferences;
import android.graphics.Color;
import android.net.VpnService;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.text.InputType;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.widget.Button;
import android.widget.EditText;
import android.widget.FrameLayout;
import android.widget.LinearLayout;
import android.widget.RadioButton;
import android.widget.ScrollView;
import android.widget.Switch;
import android.widget.TextView;
import android.widget.Toast;

import org.json.JSONArray;
import org.json.JSONObject;

import java.io.File;
import java.io.FileOutputStream;
import java.net.Inet4Address;
import java.net.InetAddress;
import java.net.InetSocketAddress;
import java.net.NetworkInterface;
import java.net.Socket;
import java.net.SocketTimeoutException;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Collections;
import java.util.Comparator;
import java.util.HashMap;
import java.util.List;
import java.util.Map;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

import io.nekohasekai.libbox.Libbox;
import io.nekohasekai.linkgocore.Linkgocore;

/**
 * 链行 LinkGo（工作名）安卓试用版界面：首页/配置/数据/设置四标签，
 * 白底黑字、底栏固定不随内容滚动。软件不内置任何节点，节点全部由
 * 用户导入（订阅链接/粘贴）。未真机验证，不能给客户使用。
 */
public class MainActivity extends Activity {
    private static final String PREFS = "linkgo";
    private static final int SHARE_PORT = 18081;

    private SharedPreferences prefs;
    private final Handler handler = new Handler(Looper.getMainLooper());
    private LinearLayout[] pages = new LinearLayout[4];
    private Button[] tabButtons = new Button[4];
    private int currentTab = 0;

    private TextView homeStatus;
    private TextView homeNode;
    private Button connectButton;
    private Button[] modeButtons = new Button[3];
    private EditText urlInput;
    private EditText pasteInput;
    private TextView configSummary;
    private LinearLayout nodeList;
    private Button delayButton;
    private boolean delayTesting;
    private final Map<Integer, DelayResult> delays = new ConcurrentHashMap<>();

    private static class DelayResult {
        final String state; // ok / timeout / failed
        final long ms;
        DelayResult(String state, long ms) { this.state = state; this.ms = ms; }
    }
    private TextView dataText;
    private Switch shareSwitch;
    private TextView shareInfo;
    private JSONObject summary; // 最近一次导入摘要（无凭据）

    @Override
    protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);
        try {
            CrashLog.install(this);
            prefs = getSharedPreferences(PREFS, MODE_PRIVATE);
            // 上次连接中崩溃残留：先恢复未连接，绝不自动拉起服务。
            if (prefs.getBoolean("wasConnecting", false) && !LinkVpnService.isRunning()) {
                prefs.edit().putBoolean("wasConnecting", false).apply();
                LinkVpnService.resetState("未连接（上次连接中断，点连接重试）");
            }
            try {
                if (Build.VERSION.SDK_INT >= 33 && checkSelfPermission(
                        "android.permission.POST_NOTIFICATIONS") != 0) {
                    requestPermissions(new String[]{"android.permission.POST_NOTIFICATIONS"}, 2);
                }
            } catch (Throwable t) { CrashLog.record(this, "通知权限请求失败", t); }
            setContentView(buildRoot());
            try { refreshSummary(); }
            catch (Throwable t) { CrashLog.record(this, "启动读配置失败", t); }
            handler.postDelayed(this::tick, 800);
        } catch (Throwable t) {
            CrashLog.record(this, "启动失败", t);
            TextView tv = new TextView(this);
            tv.setText("链行启动出错，已记录。\n" + t + "\n\n" + CrashLog.read(this));
            tv.setPadding(dp(16), dp(16), dp(16), dp(16));
            setContentView(tv);
        }
    }

    private void tick() {
        try {
            refreshHome();
            if (currentTab == 2) refreshData();
        } catch (Throwable t) { CrashLog.record(this, "界面刷新失败", t); }
        handler.postDelayed(this::tick, 1000);
    }

    // ---------- 界面骨架：标题 + 中间滚动 + 底栏固定 ----------

    private View buildRoot() {
        LinearLayout root = new LinearLayout(this);
        root.setOrientation(LinearLayout.VERTICAL);
        root.setBackgroundColor(Color.WHITE);

        TextView title = new TextView(this);
        title.setText("链行 LinkGo（试用版 0.1.27）");
        title.setTextSize(20);
        title.setTextColor(Color.BLACK);
        title.setPadding(dp(16), dp(14), dp(16), dp(10));
        root.addView(title);

        ScrollView scroll = new ScrollView(this);
        FrameLayout frame = new FrameLayout(this);
        pages[0] = buildHomePage();
        pages[1] = buildConfigPage();
        pages[2] = buildDataPage();
        pages[3] = buildSettingsPage();
        for (LinearLayout p : pages) frame.addView(p);
        scroll.addView(frame);
        root.addView(scroll, new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, 0, 1f));

        LinearLayout bottom = new LinearLayout(this);
        bottom.setOrientation(LinearLayout.HORIZONTAL);
        bottom.setBackgroundColor(Color.WHITE);
        bottom.setPadding(dp(8), dp(6), dp(8), dp(10));
        String[] names = {"首页", "配置", "数据", "设置"};
        for (int i = 0; i < 4; i++) {
            final int idx = i;
            Button b = new Button(this);
            b.setText(names[i]);
            b.setTextSize(15);
            b.setOnClickListener(v -> selectTab(idx));
            tabButtons[i] = b;
            bottom.addView(b, new LinearLayout.LayoutParams(0,
                    ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
        }
        root.addView(bottom);
        selectTab(0);
        return root;
    }

    private void selectTab(int idx) {
        currentTab = idx;
        for (int i = 0; i < 4; i++) {
            pages[i].setVisibility(i == idx ? View.VISIBLE : View.GONE);
            tabButtons[i].setBackgroundColor(i == idx ? Color.rgb(219, 234, 254) : Color.WHITE);
            tabButtons[i].setTextColor(i == idx ? Color.rgb(30, 64, 175) : Color.BLACK);
        }
        if (idx == 2) refreshData();
        if (idx == 3) refreshShareInfo();
    }

    private LinearLayout page() {
        LinearLayout p = new LinearLayout(this);
        p.setOrientation(LinearLayout.VERTICAL);
        p.setPadding(dp(16), dp(8), dp(16), dp(24));
        return p;
    }

    private TextView label(String text, float size) {
        TextView t = new TextView(this);
        t.setText(text);
        t.setTextSize(size);
        t.setTextColor(Color.BLACK);
        t.setPadding(0, dp(8), 0, dp(4));
        return t;
    }

    private Button button(String text) {
        Button b = new Button(this);
        b.setText(text);
        b.setTextSize(16);
        return b;
    }

    private int dp(int v) {
        return Math.round(v * getResources().getDisplayMetrics().density);
    }

    // ---------- 首页 ----------

    private LinearLayout buildHomePage() {
        LinearLayout p = page();
        homeStatus = label("未连接", 24);
        p.addView(homeStatus);
        homeNode = label("还没有节点，先到「配置」导入你自己的订阅或节点", 15);
        p.addView(homeNode);
        connectButton = button("连接");
        connectButton.setOnClickListener(v -> toggleConnect());
        p.addView(connectButton);
        p.addView(label("分流模式", 16));
        LinearLayout modes = new LinearLayout(this);
        modes.setOrientation(LinearLayout.HORIZONTAL);
        String[] modeNames = {"规则", "全局", "直连"};
        String[] modeValues = {"rule", "global", "direct"};
        for (int i = 0; i < 3; i++) {
            final String value = modeValues[i];
            Button b = button(modeNames[i]);
            b.setOnClickListener(v -> setMode(value));
            modeButtons[i] = b;
            modes.addView(b, new LinearLayout.LayoutParams(0,
                    ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
        }
        p.addView(modes);
        p.addView(label("规则模式试用版说明：私有网段直连、其余走代理；"
                + "国内直连规则集还没接入。软件里没有内置节点，"
                + "不导入就连不了。", 13));
        return p;
    }

    private void refreshHome() {
        homeStatus.setText(LinkVpnService.statusDetail());
        boolean running = LinkVpnService.isRunning();
        boolean connecting = LinkVpnService.isConnecting();
        connectButton.setText(connecting ? "取消连接" : running ? "断开" : "连接");
        String mode = prefs.getString("mode", "rule");
        String[] values = {"rule", "global", "direct"};
        for (int i = 0; i < 3; i++) {
            boolean sel = values[i].equals(mode);
            modeButtons[i].setBackgroundColor(sel ? Color.rgb(219, 234, 254) : Color.WHITE);
            modeButtons[i].setTextColor(sel ? Color.rgb(30, 64, 175) : Color.BLACK);
        }
        if (summary == null) {
            homeNode.setText("还没有节点，先到「配置」导入你自己的订阅或节点");
        } else {
            String selected = prefs.getString("selectedName", "");
            homeNode.setText("共 " + summary.optInt("nodeCount") + " 个节点，可用 "
                    + summary.optInt("usableCount") + " 个"
                    + (selected.isEmpty() ? "，自动选最快" : "，当前选：" + selected)
                    + (running ? "\n已连接后请打开浏览器试一下；打不开就到「配置」"
                            + "测延迟，换一个毫秒小的节点再连。" : ""));
        }
    }

    private void setMode(String mode) {
        prefs.edit().putString("mode", mode).apply();
        refreshHome();
        if (LinkVpnService.isRunning() || LinkVpnService.isConnecting()) applyConfigAndStart();
    }

    // ---------- 配置 ----------

    private LinearLayout buildConfigPage() {
        LinearLayout p = page();
        p.addView(label("导入订阅链接", 16));
        urlInput = new EditText(this);
        urlInput.setHint("粘贴你自己的订阅链接 https://…");
        urlInput.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_URI);
        // 不回填已保存的订阅链接，防止拍照时泄漏 token。
        p.addView(urlInput);
        Button importUrl = button("导入订阅");
        importUrl.setOnClickListener(v -> importSubscription());
        p.addView(importUrl);

        p.addView(label("或粘贴节点 / Clash 配置", 16));
        pasteInput = new EditText(this);
        pasteInput.setHint("粘贴节点链接（每行一个）或 Clash YAML 内容");
        pasteInput.setMinLines(4);
        pasteInput.setGravity(Gravity.TOP);
        p.addView(pasteInput);
        Button importPaste = button("导入粘贴内容");
        importPaste.setOnClickListener(v -> {
            String content = pasteInput.getText().toString();
            pasteInput.setText("");
            urlInput.setText("");
            importText(content);
        });
        p.addView(importPaste);

        configSummary = label("", 14);
        p.addView(configSummary);
        p.addView(label("节点（点选一个，或选自动）", 16));
        delayButton = button("测延迟");
        delayButton.setOnClickListener(v -> testDelays());
        p.addView(delayButton);
        p.addView(label("点「测延迟」测全部可用节点，测完按快慢排（数字越小越快）。"
                + "延迟是直连节点服务器的连接时间，仅供参考；"
                + "UDP 类节点（如 hysteria2、tuic）可能测出超时但仍能用。", 13));
        nodeList = new LinearLayout(this);
        nodeList.setOrientation(LinearLayout.VERTICAL);
        p.addView(nodeList);
        return p;
    }

    private void importSubscription() {
        String url = urlInput.getText().toString().trim();
        // 点击后立刻清空两个输入框，防止拍照泄漏订阅链接/节点凭据。
        urlInput.setText("");
        pasteInput.setText("");
        if (url.isEmpty()) {
            toast("先粘贴订阅链接");
            return;
        }
        toast("正在抓取订阅…");
        new Thread(() -> {
            try {
                String content = Linkgocore.fetchContent(url);
                runOnUiThread(() -> {
                    prefs.edit().putString("url", url).apply();
                    importText(content);
                });
            } catch (Throwable t) {
                runOnUiThread(() -> toast("导入失败：" + t.getMessage()));
            }
        }, "linkgo-fetch").start();
    }

    private void importText(String content) {
        if (content == null || content.trim().isEmpty()) {
            toast("内容是空的");
            return;
        }
        try {
            String json = Linkgocore.summarize(content);
            prefs.edit().putString("content", content)
                    .putString("selectedTag", "").putString("selectedName", "").apply();
            summary = new JSONObject(json);
            delays.clear();
            rebuildNodeList();
            refreshHome();
            toast("导入完成：" + summary.optInt("usableCount") + " 个可用节点");
            if (LinkVpnService.isRunning() || LinkVpnService.isConnecting()) applyConfigAndStart();
        } catch (Throwable t) {
            toast("导入失败：" + t.getMessage());
        }
    }

    private void refreshSummary() {
        String content = prefs.getString("content", "");
        if (content.isEmpty()) {
            summary = null;
            rebuildNodeList();
            refreshHome();
            return;
        }
        try {
            summary = new JSONObject(Linkgocore.summarize(content));
        } catch (Throwable t) {
            summary = null;
            configSummary.setText("已保存的配置解析失败：" + t.getMessage());
        }
        rebuildNodeList();
        refreshHome();
    }

    private void rebuildNodeList() {
        if (nodeList == null) return;
        nodeList.removeAllViews();
        if (summary == null) {
            configSummary.setText("还没有导入。软件里没有内置节点，导入你自己的订阅或节点后这里会列出来。");
            return;
        }
        StringBuilder sb = new StringBuilder();
        sb.append("共 ").append(summary.optInt("nodeCount")).append(" 个节点，可用 ")
                .append(summary.optInt("usableCount")).append(" 个");
        if (summary.optInt("skippedCount") > 0) {
            sb.append("，跳过 ").append(summary.optInt("skippedCount")).append(" 个（原因见节点下方）");
        }
        JSONArray warnings = summary.optJSONArray("warnings");
        if (warnings != null) {
            for (int i = 0; i < warnings.length(); i++) {
                sb.append("\n").append(warnings.optString(i));
            }
        }
        configSummary.setText(sb.toString());

        String selectedTag = prefs.getString("selectedTag", "");
        RadioButton auto = new RadioButton(this);
        boolean autoSelected = selectedTag.isEmpty();
        auto.setText((autoSelected ? "✓ " : "") + "自动选最快");
        auto.setChecked(autoSelected);
        styleSelected(auto, autoSelected);
        auto.setOnClickListener(v -> selectNode("", ""));
        nodeList.addView(auto);

        JSONArray nodes = summary.optJSONArray("nodes");
        if (nodes == null) return;
        List<Integer> order = new ArrayList<>();
        for (int i = 0; i < nodes.length(); i++) order.add(i);
        Collections.sort(order, new Comparator<Integer>() {
            @Override public int compare(Integer a, Integer b) {
                JSONObject na = nodes.optJSONObject(a);
                JSONObject nb = nodes.optJSONObject(b);
                int ra = delayRank(na, a), rb = delayRank(nb, b);
                if (ra != rb) return ra - rb;
                if (ra == 0) {
                    long d = delays.get(a).ms - delays.get(b).ms;
                    if (d != 0) return d < 0 ? -1 : 1;
                }
                return a - b;
            }
        });
        for (int i : order) {
            JSONObject n = nodes.optJSONObject(i);
            if (n == null) continue;
            String name = n.optString("name");
            String tag = n.optString("tag");
            boolean usable = n.optBoolean("usable");
            boolean selected = usable && !tag.isEmpty() && tag.equals(selectedTag);
            RadioButton rb = new RadioButton(this);
            String delayText = "";
            if (usable) {
                DelayResult d = delays.get(i);
                if (d == null) delayText = "　未测";
                else if ("ok".equals(d.state)) delayText = "　" + d.ms + "ms";
                else if ("timeout".equals(d.state)) delayText = "　超时";
                else delayText = "　失败";
            }
            rb.setText((selected ? "✓ " : "") + name + "（" + n.optString("protocol") + "）"
                    + delayText
                    + (usable ? "" : "\n" + n.optString("skipReason")));
            rb.setEnabled(usable && !tag.isEmpty());
            rb.setChecked(selected);
            styleSelected(rb, selected);
            rb.setOnClickListener(v -> selectNode(tag, name));
            nodeList.addView(rb);
        }
    }

    private void styleSelected(RadioButton rb, boolean selected) {
        rb.setBackgroundColor(selected ? Color.rgb(219, 234, 254) : Color.WHITE);
        rb.setTextColor(selected ? Color.rgb(30, 64, 175) : Color.BLACK);
        rb.setPadding(dp(8), dp(8), dp(8), dp(8));
    }

    private int delayRank(JSONObject n, int index) {
        if (n == null || !n.optBoolean("usable")) return 3;
        DelayResult d = delays.get(index);
        if (d == null) return 1;
        return "ok".equals(d.state) ? 0 : 2;
    }

    /** 与电脑版一致：并发 TCP 连接 server:port 计时，超时 3 秒。 */
    private void testDelays() {
        if (delayTesting) return;
        if (summary == null) {
            toast("还没有可用节点，先导入订阅或节点再测延迟");
            return;
        }
        JSONArray nodes = summary.optJSONArray("nodes");
        final List<Integer> targets = new ArrayList<>();
        if (nodes != null) {
            for (int i = 0; i < nodes.length(); i++) {
                JSONObject n = nodes.optJSONObject(i);
                if (n != null && n.optBoolean("usable")
                        && !n.optString("server").isEmpty() && n.optInt("port") > 0) {
                    targets.add(i);
                }
            }
        }
        if (targets.isEmpty()) {
            toast("还没有可用节点，先导入订阅或节点再测延迟");
            return;
        }
        delayTesting = true;
        delayButton.setEnabled(false);
        delayButton.setText("正在测延迟…");
        toast("正在测延迟，稍等几秒…");
        final JSONArray snapshot = nodes;
        new Thread(() -> {
            ExecutorService pool = Executors.newFixedThreadPool(20);
            CountDownLatch latch = new CountDownLatch(targets.size());
            Map<Integer, DelayResult> results = new ConcurrentHashMap<>();
            for (final int index : targets) {
                pool.execute(() -> {
                    JSONObject n = snapshot.optJSONObject(index);
                    String server = n == null ? "" : n.optString("server");
                    int port = n == null ? 0 : n.optInt("port");
                    long start = System.nanoTime();
                    Socket socket = new Socket();
                    try {
                        socket.connect(new InetSocketAddress(server, port), 3000);
                        long ms = (System.nanoTime() - start) / 1000000L;
                        results.put(index, new DelayResult("ok", ms));
                    } catch (SocketTimeoutException e) {
                        results.put(index, new DelayResult("timeout", 0));
                    } catch (Throwable e) {
                        String msg = String.valueOf(e.getMessage());
                        boolean timeout = msg.contains("timed out") || msg.contains("timeout");
                        results.put(index, new DelayResult(timeout ? "timeout" : "failed", 0));
                    } finally {
                        try { socket.close(); } catch (Throwable ignored) {}
                        latch.countDown();
                    }
                });
            }
            try { latch.await(); } catch (InterruptedException ignored) {}
            pool.shutdownNow();
            runOnUiThread(() -> {
                delays.clear();
                delays.putAll(results);
                delayTesting = false;
                delayButton.setEnabled(true);
                delayButton.setText("测延迟");
                rebuildNodeList();
                int ok = 0;
                for (DelayResult d : results.values()) if ("ok".equals(d.state)) ok++;
                toast("延迟测完，已按快慢排（" + ok + "/" + targets.size() + " 个连得上）");
            });
        }, "linkgo-delay").start();
    }

    private void selectNode(String tag, String name) {
        prefs.edit().putString("selectedTag", tag).putString("selectedName", name).apply();
        rebuildNodeList();
        refreshHome();
        if (LinkVpnService.isRunning() || LinkVpnService.isConnecting()) applyConfigAndStart();
    }

    // ---------- 数据 ----------

    private LinearLayout buildDataPage() {
        LinearLayout p = page();
        p.addView(label("运行状态与日志", 16));
        dataText = label("", 13);
        p.addView(dataText);
        Button clear = button("清除已导入配置");
        clear.setOnClickListener(v -> new AlertDialog.Builder(this)
                .setTitle("清除配置？")
                .setMessage("会断开连接并删掉已导入的订阅和节点。")
                .setPositiveButton("清除", (d, w) -> {
                    stopVpn();
                    prefs.edit().remove("content").remove("url")
                            .remove("selectedTag").remove("selectedName").apply();
                    urlInput.setText("");
                    pasteInput.setText("");
                    delays.clear();
                    refreshSummary();
                    toast("已清除");
                })
                .setNegativeButton("取消", null).show());
        p.addView(clear);
        return p;
    }

    private void refreshData() {
        StringBuilder sb = new StringBuilder();
        sb.append("状态：").append(LinkVpnService.stateText()).append("\n");
        try {
            sb.append("内核 sing-box：").append(Libbox.version()).append("\n");
            sb.append("自有核心：").append(Linkgocore.version()).append("\n");
        } catch (Throwable t) {
            sb.append("版本读取失败：").append(t.getMessage()).append("\n");
        }
        sb.append("\n日志（最近）：\n").append(LinkVpnService.logTail());
        sb.append("\n\n内核日志（脱敏，最近）：\n").append(LinkVpnService.kernelLogTail());
        sb.append("\n\n连接步骤（最后一步就是卡住的位置）：\n").append(StepLog.read(this));
        sb.append("\n崩溃/失败记录：\n").append(CrashLog.read(this));
        sb.append("\nnative/Go 崩溃报告：\n").append(StepLog.readNativeCrash(this));
        dataText.setText(sb.toString());
    }

    // ---------- 设置 ----------

    private LinearLayout buildSettingsPage() {
        LinearLayout p = page();
        p.addView(label("局域网代理共享", 16));
        shareSwitch = new Switch(this);
        shareSwitch.setText("允许局域网设备用本机代理（端口 " + SHARE_PORT + "）");
        shareSwitch.setChecked(prefs.getBoolean("share", false));
        shareSwitch.setOnCheckedChangeListener((v, checked) -> {
            if (checked) {
                new AlertDialog.Builder(this)
                        .setTitle("打开代理共享？")
                        .setMessage("不用密码，同一 Wi-Fi 下的设备都能用。"
                                + "只在自己家 Wi-Fi 打开，公共 Wi-Fi 不要开。")
                        .setPositiveButton("打开", (d, w) -> setShare(true))
                        .setNegativeButton("取消", (d, w) -> shareSwitch.setChecked(false))
                        .setOnCancelListener(d -> shareSwitch.setChecked(false))
                        .show();
            } else {
                setShare(false);
            }
        });
        p.addView(shareSwitch);
        shareInfo = label("", 14);
        p.addView(shareInfo);
        p.addView(label("关于", 16));
        p.addView(label("链行 LinkGo（工作名）试用版 0.1.27，未真机验证，"
                + "不能给客户使用。内核 sing-box（GPL-3.0），"
                + "关于与许可证见随包说明。软件不内置节点、不设账号后台。", 13));
        return p;
    }

    private void setShare(boolean enabled) {
        prefs.edit().putBoolean("share", enabled).apply();
        refreshShareInfo();
        if (LinkVpnService.isRunning() || LinkVpnService.isConnecting()) applyConfigAndStart();
    }

    private void refreshShareInfo() {
        if (!prefs.getBoolean("share", false)) {
            shareInfo.setText("共享已关闭。");
            return;
        }
        String ip = lanIPv4();
        if (!LinkVpnService.isRunning()) {
            shareInfo.setText("共享已打开，连接后生效。");
        } else if (ip == null) {
            shareInfo.setText("共享已打开，但没读到局域网地址，请确认连着 Wi-Fi。");
        } else {
            shareInfo.setText("其他设备填代理 " + ip + " 端口 " + SHARE_PORT
                    + "（HTTP/SOCKS5，不用密码）。");
        }
    }

    private String lanIPv4() {
        try {
            for (NetworkInterface ni : Collections.list(NetworkInterface.getNetworkInterfaces())) {
                if (!ni.isUp() || ni.isLoopback()) continue;
                for (InetAddress addr : Collections.list(ni.getInetAddresses())) {
                    if (addr instanceof Inet4Address && addr.isSiteLocalAddress()
                            && !addr.getHostAddress().startsWith("172.19.")) {
                        return addr.getHostAddress();
                    }
                }
            }
        } catch (Throwable ignored) {
        }
        return null;
    }

    // ---------- 连接 ----------

    private void toggleConnect() {
        if (LinkVpnService.isConnecting()) {
            // 连接中点按钮 = 取消（0.1.21 及以前按钮仍显示「连接」，
            // 再点会重复启动、清掉步骤记录，越点越乱）。
            StepLog.step(this, "用户在连接中点了取消");
            LinkVpnService.cancelConnecting();
            stopVpn();
            toast("已取消连接");
            refreshHome();
            return;
        }
        if (LinkVpnService.isRunning()) {
            stopVpn();
            return;
        }
        if (prefs.getString("content", "").isEmpty()) {
            toast("还没有节点，先到「配置」导入");
            selectTab(1);
            return;
        }
        StepLog.clear(this);
        StepLog.step(this, "1 点了连接，检查 VPN 授权");
        Intent prepare = VpnService.prepare(this);
        if (prepare != null) {
            StepLog.step(this, "2 弹出 VPN 授权框，等用户点允许");
            startActivityForResult(prepare, 1);
        } else {
            StepLog.step(this, "2 VPN 已授权，不用弹窗");
            applyConfigAndStart();
        }
    }

    @Override
    protected void onActivityResult(int requestCode, int resultCode, Intent data) {
        super.onActivityResult(requestCode, resultCode, data);
        if (requestCode == 1 && resultCode == RESULT_OK) {
            StepLog.step(this, "3 VPN 授权已允许");
            applyConfigAndStart();
        } else if (requestCode == 1) {
            StepLog.step(this, "3 VPN 授权被拒绝");
            toast("VPN 授权被拒绝，无法连接");
        }
    }

    /** 生成配置写入内部文件并启动/重载服务。失败如实提示，不假装已连接。 */
    private void applyConfigAndStart() {
        String content = prefs.getString("content", "");
        if (content.isEmpty()) return;
        try {
            // 界面「自动选最快」存的是空 selectedTag，但核心约定空 =
            // 第一个可用节点、"auto" 才是 urltest 自动选最快（与电脑版
            // 一致）。0.1.21 及以前安卓把空直接传下去，界面说自动、
            // 实际连的是第一个节点，第一个节点不通就一直转圈。
            String selectedTag = prefs.getString("selectedTag", "");
            StepLog.step(this, "4 开始生成安卓配置（"
                    + (selectedTag.isEmpty() ? "自动选最快" : "手动选的节点") + "）");
            // 0.1.26：安卓不传 cachePath。cache_file 在安卓无用（关
            // 规则集、无 FakeIP），且 selector 启动先读 cache 里的
            // selected、命中就忽略配置 default，界面显示手动节点、
            // 内核可能实际连别的节点且无日志。
            String config = Linkgocore.generateAndroidConfig(
                    content,
                    prefs.getString("mode", "rule"),
                    selectedTag.isEmpty() ? "auto" : selectedTag,
                    prefs.getBoolean("share", false),
                    "");
            config = applyAndroidConfigFixes(config, !selectedTag.isEmpty());
            StepLog.step(this, "5 配置生成完成，写文件");
            File f = new File(getFilesDir(), "linkgo-config.json");
            try (FileOutputStream out = new FileOutputStream(f)) {
                out.write(config.getBytes(StandardCharsets.UTF_8));
            }
            StepLog.step(this, "6 配置文件写完，启动前台服务");
            prefs.edit().putBoolean("wasConnecting", true).commit();
            Intent intent = new Intent(this, LinkVpnService.class)
                    .setAction(LinkVpnService.ACTION_START);
            if (Build.VERSION.SDK_INT >= 26) {
                startForegroundService(intent);
            } else {
                startService(intent);
            }
            toast("正在连接…");
        } catch (Throwable t) {
            CrashLog.record(this, "生成配置/启动服务失败", t);
            toast("连接失败：" + t.getMessage());
            LinkVpnService.noteFailure(String.valueOf(t.getMessage()));
        }
        refreshHome();
        refreshShareInfo();
    }

    /**
     * 安卓配置修复注入（0.1.27；自有核心 core.go
     * 已同步改源，AAR 重打后与生成结果一致）：
     * 1) 去掉 route.default_network_strategy=fallback：默认接口已
     *    正确报 wlan0 时它只剩副作用——每次拨号超 300ms 就向所有
     *    非主接口竞速 BindToInterface，普通应用大概率 EPERM。
     * 2) dns.strategy=ipv4_only：prefer_ipv4 挡不住 AAAA 应答，
     *    双栈 TUN 下应用拿到 AAAA 后经不支持 IPv6 出口的节点黑洞。
     * 3) 手动选节点时删 urltest 组：旧版手动也并发测全部节点，
     *    与用户流量抢同一条 wlan0 与节点连接额度。
     * 4) DNS 去单点：节点域名解析的 dns-direct 由 DoH 改 UDP
     *    223.5.5.5（少一层 TLS 握手单点），default_domain_resolver
     *    带 5 秒超时与 ipv4_only；dns 整体超时 10 秒不无限等。
     * 5) 删 experimental.cache_file（安卓不传 cachePath 的双保险，
     *    旧 AAR 若仍生成也在这里去掉）。
     * 6) dns-remote 由 DoH 改 TCP 8.8.8.8（0.1.27）：旧
     *    https://1.1.1.1 经节点 TLS 握手被拒，所有新域名解析
     *    失败；TCP 去掉 TLS 单点，保留 detour proxy。
     * 注入失败则原样用生成配置，不挡连接，但记步骤日志。
     */
    private String applyAndroidConfigFixes(String config, boolean manual) {
        try {
            JSONObject root = new JSONObject(config);
            JSONObject route = root.optJSONObject("route");
            if (route != null) {
                route.remove("default_network_strategy");
                JSONObject resolver = new JSONObject();
                resolver.put("server", "dns-direct");
                resolver.put("timeout", "5s");
                resolver.put("strategy", "ipv4_only");
                route.put("default_domain_resolver", resolver);
            }
            JSONObject dns = root.optJSONObject("dns");
            if (dns != null) {
                dns.put("strategy", "ipv4_only");
                dns.put("timeout", "10s");
                JSONArray servers = dns.optJSONArray("servers");
                if (servers != null) {
                    for (int i = 0; i < servers.length(); i++) {
                        JSONObject server = servers.optJSONObject(i);
                        if (server != null && "dns-direct".equals(server.optString("tag"))) {
                            server.put("type", "udp");
                            server.put("server", "223.5.5.5");
                            server.remove("path");
                            server.remove("detour");
                            server.remove("server_port");
                        }
                        if (server != null && "dns-remote".equals(server.optString("tag"))) {
                            server.put("type", "tcp");
                            server.put("server", "8.8.8.8");
                            server.put("detour", "proxy");
                            server.remove("path");
                            server.remove("server_port");
                        }
                    }
                }
            }
            if (manual) {
                JSONArray outbounds = root.optJSONArray("outbounds");
                if (outbounds != null) {
                    JSONArray kept = new JSONArray();
                    for (int i = 0; i < outbounds.length(); i++) {
                        JSONObject ob = outbounds.optJSONObject(i);
                        if (ob == null) continue;
                        if ("urltest".equals(ob.optString("type"))) continue;
                        if ("selector".equals(ob.optString("type"))) {
                            JSONArray members = ob.optJSONArray("outbounds");
                            if (members != null) {
                                JSONArray keptMembers = new JSONArray();
                                for (int j = 0; j < members.length(); j++) {
                                    if (!"auto".equals(members.optString(j))) {
                                        keptMembers.put(members.optString(j));
                                    }
                                }
                                ob.put("outbounds", keptMembers);
                            }
                        }
                        kept.put(ob);
                    }
                    root.put("outbounds", kept);
                }
            }
            JSONObject experimental = root.optJSONObject("experimental");
            if (experimental != null) {
                experimental.remove("cache_file");
                if (experimental.length() == 0) root.remove("experimental");
            }
            return root.toString();
        } catch (Throwable t) {
            StepLog.step(this, "安卓配置修复注入失败，用原配置：" + t.getMessage());
            return config;
        }
    }

    private void stopVpn() {
        prefs.edit().putBoolean("wasConnecting", false).apply();
        startService(new Intent(this, LinkVpnService.class)
                .setAction(LinkVpnService.ACTION_STOP));
        toast("已请求断开");
        refreshHome();
    }

    private void toast(String text) {
        Toast.makeText(this, text, Toast.LENGTH_LONG).show();
    }
}
