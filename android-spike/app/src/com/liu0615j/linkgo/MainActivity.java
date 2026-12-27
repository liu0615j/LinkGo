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
import android.graphics.Typeface;
import android.graphics.Outline;
import android.graphics.drawable.GradientDrawable;
import android.view.ViewOutlineProvider;
import android.widget.ImageView;
import android.widget.ProgressBar;
import android.text.InputType;
import android.text.Spannable;
import android.text.SpannableStringBuilder;
import android.text.style.ForegroundColorSpan;
import android.text.style.StyleSpan;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.widget.Button;
import android.widget.EditText;
import android.widget.FrameLayout;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.Switch;
import android.widget.TextView;
import android.widget.Toast;

import org.json.JSONArray;
import org.json.JSONObject;

import java.io.File;
import java.io.FileOutputStream;
import java.io.InputStream;
import java.io.OutputStream;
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
    private TextView homeAction;
    private TextView homeModeHint;
    private FrameLayout connectCircle;
    private ProgressBar connectProgress;
    private Button[] modeButtons = new Button[3];
    private EditText urlInput;
    private EditText pasteInput;
    private TextView configSummary;
    private LinearLayout sourceList;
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

        LinearLayout titleRow = new LinearLayout(this);
        titleRow.setOrientation(LinearLayout.HORIZONTAL);
        titleRow.setGravity(Gravity.BOTTOM);
        titleRow.setPadding(dp(16), dp(14), dp(16), dp(10));
        TextView title = new TextView(this);
        title.setText("链行 LinkGo");
        title.setTextSize(22);
        title.setTypeface(Typeface.DEFAULT_BOLD);
        title.setTextColor(Color.BLACK);
        titleRow.addView(title);
        TextView version = new TextView(this);
        version.setText("  试用版 0.1.37");
        version.setTextSize(12);
        version.setTextColor(Color.rgb(107, 114, 128));
        titleRow.addView(version);
        root.addView(titleRow);

        ScrollView scroll = new ScrollView(this);
        FrameLayout frame = new FrameLayout(this);
        pages[0] = buildHomePage();
        pages[1] = buildConfigPage();
        pages[2] = buildDataPage();
        pages[3] = buildSettingsPage();
        for (LinearLayout p : pages) frame.addView(p);
        int screenH = getResources().getDisplayMetrics().heightPixels;
        pages[0].setMinimumHeight(Math.max(dp(520), screenH - dp(170)));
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
            tabButtons[i].setBackground(roundedBg(i == idx
                    ? Color.rgb(219, 234, 254) : Color.WHITE,
                    i == idx ? Color.rgb(147, 197, 253) : Color.WHITE, 12, 0));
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

    private GradientDrawable roundedBg(int fill, int stroke, int radiusDp, int strokeDp) {
        GradientDrawable d = new GradientDrawable();
        d.setShape(GradientDrawable.RECTANGLE);
        d.setColor(fill);
        d.setCornerRadius(dp(radiusDp));
        if (strokeDp > 0) d.setStroke(dp(strokeDp), stroke);
        return d;
    }

    private View spacer(float weight) {
        View v = new View(this);
        v.setLayoutParams(new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, 0, weight));
        return v;
    }

    private LinearLayout buildHomePage() {
        LinearLayout p = page();

        // 大圆圈上面的节点数卡片 tai 要求去掉，首页只留圆圈和模式。
        p.addView(spacer(1f));

        // 大圆圈开关：点圆圈 = 原来的连接/断开/取消逻辑
        connectCircle = new FrameLayout(this);
        connectCircle.setClickable(true);
        connectCircle.setFocusable(true);
        connectCircle.setContentDescription("连接开关");
        connectCircle.setOnClickListener(v -> toggleConnect());
        ImageView icon = new ImageView(this);
        icon.setImageResource(R.mipmap.ic_launcher);
        icon.setScaleType(ImageView.ScaleType.CENTER_CROP);
        icon.setClipToOutline(true);
        icon.setOutlineProvider(new ViewOutlineProvider() {
            @Override public void getOutline(View view, Outline outline) {
                outline.setOval(0, 0, view.getWidth(), view.getHeight());
            }
        });
        FrameLayout.LayoutParams iconLp = new FrameLayout.LayoutParams(dp(150), dp(150));
        iconLp.gravity = Gravity.CENTER;
        connectCircle.addView(icon, iconLp);
        connectProgress = new ProgressBar(this);
        connectProgress.setVisibility(View.GONE);
        FrameLayout.LayoutParams progLp = new FrameLayout.LayoutParams(dp(64), dp(64));
        progLp.gravity = Gravity.CENTER;
        connectCircle.addView(connectProgress, progLp);
        LinearLayout.LayoutParams circleLp = new LinearLayout.LayoutParams(dp(190), dp(190));
        circleLp.gravity = Gravity.CENTER_HORIZONTAL;
        p.addView(connectCircle, circleLp);

        homeAction = label("点击连接", 18);
        homeAction.setTypeface(Typeface.DEFAULT_BOLD);
        homeAction.setGravity(Gravity.CENTER);
        homeAction.setPadding(0, dp(14), 0, dp(2));
        p.addView(homeAction);

        homeStatus = label("未连接", 14);
        homeStatus.setGravity(Gravity.CENTER);
        homeStatus.setTextColor(Color.rgb(107, 114, 128));
        p.addView(homeStatus);

        p.addView(spacer(1f));

        TextView modeTitle = label("分流模式", 14);
        modeTitle.setTextColor(Color.rgb(107, 114, 128));
        p.addView(modeTitle);
        LinearLayout modes = new LinearLayout(this);
        modes.setOrientation(LinearLayout.HORIZONTAL);
        String[] modeNames = {"规则", "全局", "直连"};
        String[] modeValues = {"rule", "global", "direct"};
        for (int i = 0; i < 3; i++) {
            final String value = modeValues[i];
            Button b = button(modeNames[i]);
            b.setOnClickListener(v -> setMode(value));
            modeButtons[i] = b;
            LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(0, dp(52), 1f);
            if (i > 0) lp.leftMargin = dp(8);
            modes.addView(b, lp);
        }
        p.addView(modes);
        homeModeHint = label("", 13);
        homeModeHint.setTextColor(Color.rgb(107, 114, 128));
        homeModeHint.setGravity(Gravity.CENTER);
        p.addView(homeModeHint);
        return p;
    }

    private void refreshHome() {
        String detail = LinkVpnService.statusDetail();
        boolean running = LinkVpnService.isRunning();
        boolean connecting = LinkVpnService.isConnecting();
        homeStatus.setText(detail);
        homeStatus.setTextColor(detail.startsWith("连接失败")
                ? Color.rgb(220, 38, 38) : Color.rgb(107, 114, 128));
        homeAction.setText(connecting ? "连接中…点圆圈取消"
                : running ? "已连接 · 点击断开" : "点击连接");
        homeAction.setTextColor(running ? Color.rgb(22, 163, 74) : Color.BLACK);
        GradientDrawable ring = new GradientDrawable();
        ring.setShape(GradientDrawable.OVAL);
        ring.setColor(running ? Color.rgb(220, 252, 231)
                : connecting ? Color.rgb(219, 234, 254) : Color.WHITE);
        ring.setStroke(dp(4), running ? Color.rgb(34, 197, 94)
                : connecting ? Color.rgb(59, 130, 246) : Color.rgb(148, 163, 184));
        connectCircle.setBackground(ring);
        connectProgress.setVisibility(connecting ? View.VISIBLE : View.GONE);
        String mode = prefs.getString("mode", "rule");
        String[] values = {"rule", "global", "direct"};
        String[] names = {"规则", "全局", "直连"};
        String[] hints = {"规则：国内直连、国外走代理",
                "全局：全部走代理", "直连：全部直连，不走节点"};
        for (int i = 0; i < 3; i++) {
            boolean sel = values[i].equals(mode);
            modeButtons[i].setText(sel ? "✓ " + names[i] : names[i]);
            modeButtons[i].setBackground(roundedBg(sel
                    ? Color.rgb(219, 234, 254) : Color.rgb(248, 250, 252),
                    sel ? Color.rgb(59, 130, 246) : Color.rgb(203, 213, 225),
                    12, sel ? 2 : 1));
            modeButtons[i].setTextColor(sel ? Color.rgb(30, 64, 175) : Color.BLACK);
            if (sel) homeModeHint.setText(hints[i]
                    + " · 软件不内置节点，不导入连不了");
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
        Button scanImport = button("扫码导入");
        scanImport.setOnClickListener(v -> startScanImport());
        p.addView(scanImport);
        p.addView(label("扫订阅或节点的二维码导入，扫到的内容不会显示在页面上。", 13));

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
        p.addView(label("导入新的不会删旧的；同一订阅链接重复导入会更新那一条。", 13));

        p.addView(label("我的订阅 / 配置", 16));
        sourceList = new LinearLayout(this);
        sourceList.setOrientation(LinearLayout.VERTICAL);
        p.addView(sourceList);
        p.addView(label("点击订阅可以折叠和展开子节点；右边 ↻ 更新订阅；长按订阅行弹出菜单，可测试、更新、删除。"
                + "这里只显示订阅域名，不显示完整链接。", 13));

        configSummary = label("", 14);
        p.addView(configSummary);
        p.addView(label("节点选择", 16));
        delayButton = button("测延迟");
        delayButton.setOnClickListener(v -> testDelays(null));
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
        importSubscriptionUrl(url);
    }

    /** 扫码导入入口：先要相机权限，拒绝就中文提示，不打开扫码页。 */
    private void startScanImport() {
        urlInput.setText("");
        pasteInput.setText("");
        if (Build.VERSION.SDK_INT >= 23 && checkSelfPermission(
                "android.permission.CAMERA") != 0) {
            requestPermissions(new String[]{"android.permission.CAMERA"}, 4);
            return;
        }
        startActivityForResult(new Intent(this, ScanActivity.class), 3);
    }

    @Override
    public void onRequestPermissionsResult(int requestCode, String[] permissions,
                                           int[] grantResults) {
        super.onRequestPermissionsResult(requestCode, permissions, grantResults);
        if (requestCode == 4) {
            if (grantResults.length > 0 && grantResults[0] == 0) {
                startActivityForResult(new Intent(this, ScanActivity.class), 3);
            } else {
                toast("没给相机权限，扫不了码。可以到系统设置里允许链行用相机，或粘贴导入");
            }
        }
    }

    /**
     * 扫到的内容走现有导入链路：http/https 当订阅链接抓取，
     * 其余当节点/配置文本导入。内容不显示、不写日志、不进数据页。
     */
    private void importScanned(String text) {
        if (text == null || text.trim().isEmpty()) {
            toast("没扫到内容，再试一次");
            return;
        }
        String content = text.trim();
        String lower = content.toLowerCase(java.util.Locale.ROOT);
        if ((lower.startsWith("http://") || lower.startsWith("https://"))
                && !content.contains("\n")) {
            importSubscriptionUrl(content);
        } else {
            importText(content);
        }
    }

    private void importSubscriptionUrl(String url) {
        toast("正在抓取订阅…");
        new Thread(() -> {
            try {
                String content = Linkgocore.fetchContent(url);
                runOnUiThread(() -> importText(content, url));
            } catch (Throwable t) {
                runOnUiThread(() -> toast("导入失败：" + t.getMessage()));
            }
        }, "linkgo-fetch").start();
    }

    private void importText(String content) {
        importText(content, null);
    }

    /**
     * 导入一条来源：订阅链接（url 非空）同一链接重复导入刷新那一条，
     * 手动粘贴/扫码文本每次新增一条；已有订阅保留，可单独删除。
     * url 只存本机 prefs，界面只显示域名，绝不显示完整链接。
     */
    private void importText(String content, String url) {
        if (content == null || content.trim().isEmpty()) {
            toast("内容是空的");
            return;
        }
        try {
            // 先校验能解析再保存，坏内容不进来源列表。
            JSONObject one = new JSONObject(Linkgocore.summarize(content));
            JSONArray sources = loadSources();
            boolean refreshed = false;
            if (url != null && !url.isEmpty()) {
                for (int i = 0; i < sources.length(); i++) {
                    JSONObject src = sources.optJSONObject(i);
                    if (src != null && url.equals(src.optString("url"))) {
                        src.put("content", content);
                        refreshed = true;
                        break;
                    }
                }
            }
            if (!refreshed) {
                JSONObject src = new JSONObject();
                src.put("id", "src-" + System.nanoTime());
                src.put("kind", url != null && !url.isEmpty() ? "subscription" : "manual");
                src.put("url", url == null ? "" : url);
                src.put("content", content);
                sources.put(src);
            }
            saveSources(sources);
            delays.clear();
            refreshSummary();
            toast((refreshed ? "订阅已更新：" : "导入完成：")
                    + one.optInt("usableCount") + " 个可用节点");
            if (LinkVpnService.isRunning() || LinkVpnService.isConnecting()) applyConfigAndStart();
        } catch (Throwable t) {
            toast("导入失败：" + t.getMessage());
        }
    }

    // ---------- 多条来源（订阅/手动导入）存储与合并 ----------
    // AAR 未重打（本机无 NDK/go1.26），合并在 Java 层做：摘要逐条
    // Summarize 后合并、配置逐条 generateAndroidConfig 后合并出站；
    // core.go 已同步 SummarizeMulti/GenerateAndroidConfigMulti，
    // AAR 重打后改调核心入口，结果一致。

    /** 读来源列表；旧版单份 content/url 自动迁移成一条。 */
    private JSONArray loadSources() {
        try {
            String raw = prefs.getString("sources", "");
            if (!raw.isEmpty()) return new JSONArray(raw);
        } catch (Throwable ignored) {
        }
        JSONArray sources = new JSONArray();
        String content = prefs.getString("content", "");
        if (!content.isEmpty()) {
            try {
                String url = prefs.getString("url", "");
                JSONObject src = new JSONObject();
                src.put("id", "src-legacy");
                src.put("kind", url.isEmpty() ? "manual" : "subscription");
                src.put("url", url);
                src.put("content", content);
                sources.put(src);
            } catch (Throwable ignored) {
            }
        }
        return sources;
    }

    private void saveSources(JSONArray sources) {
        SharedPreferences.Editor e = prefs.edit()
                .putString("sources", sources.toString());
        // 同步旧字段供降级旧版读第一条（多条时旧版只看到第一条）。
        JSONObject first = sources.optJSONObject(0);
        if (first == null) {
            e.remove("content").remove("url");
        } else {
            e.putString("content", first.optString("content"));
            String url = first.optString("url");
            if (url.isEmpty()) e.remove("url"); else e.putString("url", url);
        }
        e.apply();
    }

    /** 脱敏标识：订阅只显示域名，绝不显示完整链接/token。 */
    private String sourceHost(JSONObject src) {
        String url = src == null ? "" : src.optString("url");
        try {
            String host = new java.net.URL(url).getHost();
            if (host != null && !host.isEmpty()) return host;
        } catch (Throwable ignored) {
        }
        return "订阅";
    }

    private String uniqueTag(String base, java.util.Set<String> used) {
        String tag = base == null ? "" : base.trim();
        if (tag.isEmpty()) tag = "node";
        if (!used.contains(tag)) {
            used.add(tag);
            return tag;
        }
        for (int i = 2; ; i++) {
            String candidate = tag + " (" + i + ")";
            if (!used.contains(candidate)) {
                used.add(candidate);
                return candidate;
            }
        }
    }

    private java.util.Set<String> reservedTags() {
        java.util.Set<String> used = new java.util.HashSet<>();
        String[] reserved = {"proxy", "auto", "direct", "block", "mixed-in",
                "lan-in", "dns-direct", "dns-remote", "dns-fakeip",
                "geosite-cn", "geoip-cn"};
        for (String r : reserved) used.add(r);
        return used;
    }

    /** 合并各条摘要；节点 tag 按 singboxgen 同规则重算去重。 */
    private JSONObject mergedSummary(JSONArray sources) throws Exception {
        JSONObject merged = new JSONObject();
        JSONArray nodes = new JSONArray();
        JSONArray warnings = new JSONArray();
        int nodeCount = 0, usableCount = 0, skippedCount = 0;
        java.util.Set<String> used = reservedTags();
        for (int i = 0; i < sources.length(); i++) {
            JSONObject src = sources.optJSONObject(i);
            if (src == null) continue;
            JSONObject one = new JSONObject(
                    Linkgocore.summarize(src.optString("content")));
            src.put("nodeCount", one.optInt("nodeCount"));
            nodeCount += one.optInt("nodeCount");
            usableCount += one.optInt("usableCount");
            skippedCount += one.optInt("skippedCount");
            JSONArray w = one.optJSONArray("warnings");
            if (w != null) for (int j = 0; j < w.length(); j++) warnings.put(w.optString(j));
            JSONArray ns = one.optJSONArray("nodes");
            if (ns == null) continue;
            for (int j = 0; j < ns.length(); j++) {
                JSONObject n = ns.optJSONObject(j);
                if (n == null) continue;
                n.put("sourceId", src.optString("id"));
                if (n.optBoolean("usable")) {
                    String base = n.optString("name").trim();
                    if (base.isEmpty()) {
                        base = n.optString("protocol") + "-"
                                + n.optString("server") + ":" + n.optInt("port");
                    }
                    n.put("tag", uniqueTag(base, used));
                }
                nodes.put(n);
            }
        }
        merged.put("nodeCount", nodeCount);
        merged.put("usableCount", usableCount);
        merged.put("skippedCount", skippedCount);
        merged.put("nodes", nodes);
        merged.put("warnings", warnings);
        return merged;
    }

    /** 合并各条生成配置：节点出站合并去重，selector/urltest 重建。 */
    private String mergedConfig(JSONArray sources, String mode, boolean share)
            throws Exception {
        JSONObject base = null;
        JSONArray nodeOutbounds = new JSONArray();
        JSONArray nodeTags = new JSONArray();
        java.util.Set<String> used = reservedTags();
        Throwable firstError = null;
        for (int i = 0; i < sources.length(); i++) {
            JSONObject src = sources.optJSONObject(i);
            if (src == null) continue;
            JSONObject cfg;
            try {
                cfg = new JSONObject(Linkgocore.generateAndroidConfig(
                        src.optString("content"), mode, "auto", share, ""));
            } catch (Throwable t) {
                // 这一条全部节点不支持时跳过它，其他条照常连接；
                // 摘要里已明示跳过计数。
                if (firstError == null) firstError = t;
                continue;
            }
            if (base == null) base = cfg;
            JSONArray outbounds = cfg.optJSONArray("outbounds");
            if (outbounds == null) continue;
            for (int j = 0; j < outbounds.length(); j++) {
                JSONObject ob = outbounds.optJSONObject(j);
                if (ob == null) continue;
                String type = ob.optString("type");
                if ("selector".equals(type) || "urltest".equals(type)
                        || "direct".equals(type) || "block".equals(type)) {
                    continue;
                }
                String tag = uniqueTag(ob.optString("tag"), used);
                ob.put("tag", tag);
                nodeTags.put(tag);
                nodeOutbounds.put(ob);
            }
        }
        if (base == null || nodeTags.length() == 0) {
            throw new IllegalStateException(firstError == null
                    ? "没有可用节点" : String.valueOf(firstError.getMessage()));
        }
        String selectedTag = prefs.getString("selectedTag", "");
        boolean selectedExists = false;
        for (int i = 0; i < nodeTags.length(); i++) {
            if (nodeTags.optString(i).equals(selectedTag)) selectedExists = true;
        }
        JSONArray outbounds = new JSONArray();
        JSONArray baseOutbounds = base.optJSONArray("outbounds");
        if (baseOutbounds != null) {
            for (int j = 0; j < baseOutbounds.length(); j++) {
                JSONObject ob = baseOutbounds.optJSONObject(j);
                if (ob == null) continue;
                String type = ob.optString("type");
                if ("selector".equals(type)) {
                    JSONArray members = new JSONArray();
                    members.put("auto");
                    for (int k = 0; k < nodeTags.length(); k++) members.put(nodeTags.optString(k));
                    ob.put("outbounds", members);
                    ob.put("default", selectedExists ? selectedTag : "auto");
                    outbounds.put(ob);
                } else if ("urltest".equals(type)) {
                    ob.put("outbounds", nodeTags);
                    outbounds.put(ob);
                } else if ("direct".equals(type) || "block".equals(type)) {
                    outbounds.put(ob);
                }
            }
        }
        for (int j = 0; j < nodeOutbounds.length(); j++) {
            outbounds.put(nodeOutbounds.optJSONObject(j));
        }
        base.put("outbounds", outbounds);
        return base.toString();
    }

    // 展开状态：默认收起，记住上次展开的订阅 id（逗号分隔存 prefs）。
    private java.util.Set<String> expandedSources() {
        java.util.Set<String> set = new java.util.HashSet<>();
        String raw = prefs.getString("expandedSources", "");
        if (!raw.isEmpty()) {
            for (String id : raw.split(",")) if (!id.isEmpty()) set.add(id);
        }
        return set;
    }

    private void saveExpanded(java.util.Set<String> set) {
        prefs.edit().putString("expandedSources",
                android.text.TextUtils.join(",", set)).apply();
    }

    /**
     * 一条来源的节点个数。nodeCount 只在 mergedSummary 时写进当时那份
     * sources，展开/收起、选节点、测延迟后用 loadSources() 重画列表时
     * 新读出的 sources 没有这个字段，直接读会一直显示 0 个节点；
     * 所以优先按 summary 里属于这条来源的节点现数。
     */
    private int sourceNodeCount(JSONObject src) {
        if (summary != null) {
            JSONArray nodes = summary.optJSONArray("nodes");
            if (nodes != null) {
                String id = src.optString("id");
                int n = 0;
                for (int j = 0; j < nodes.length(); j++) {
                    JSONObject node = nodes.optJSONObject(j);
                    if (node != null && id.equals(node.optString("sourceId"))) n++;
                }
                return n;
            }
        }
        return src.optInt("nodeCount");
    }

    /**
     * 配置页订阅分组：订阅行默认收起，点行展开/收起它的节点，
     * 长按行弹出菜单（测试延迟/更新订阅/删除，删除红色在最下面）。
     */
    private void rebuildSourceList(JSONArray sources) {
        if (sourceList == null) return;
        sourceList.removeAllViews();
        if (sources.length() == 0) {
            sourceList.addView(label("还没有订阅，在上面粘贴你的订阅链接导入。", 14));
            return;
        }
        String selectedTag = prefs.getString("selectedTag", "");
        java.util.Set<String> expanded = expandedSources();
        int subNo = 0, manualNo = 0;
        for (int i = 0; i < sources.length(); i++) {
            JSONObject src = sources.optJSONObject(i);
            if (src == null) continue;
            boolean isSub = "subscription".equals(src.optString("kind"));
            final String title = isSub
                    ? "订阅 " + (++subNo) + " · " + sourceHost(src)
                    : "手动导入 " + (++manualNo);
            final String id = src.optString("id");
            final int count = sourceNodeCount(src);
            final boolean open = expanded.contains(id);
            Button header = button((open ? "▾ " : "▸ ") + title
                    + "（" + count + " 个节点）");
            header.setGravity(Gravity.START | Gravity.CENTER_VERTICAL);
            header.setOnClickListener(v -> {
                java.util.Set<String> set = expandedSources();
                if (set.contains(id)) set.remove(id); else set.add(id);
                saveExpanded(set);
                rebuildSourceList(loadSources());
            });
            header.setOnLongClickListener(v -> {
                showSourceMenu(src, title, count);
                return true;
            });
            LinearLayout headerRow = new LinearLayout(this);
            headerRow.setOrientation(LinearLayout.HORIZONTAL);
            headerRow.setGravity(Gravity.CENTER_VERTICAL);
            headerRow.addView(header, new LinearLayout.LayoutParams(
                    0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
            if (isSub) {
                Button refresh = button("↻");
                refresh.setTextColor(Color.rgb(29, 78, 216));
                refresh.setContentDescription("更新订阅");
                refresh.setOnClickListener(v -> {
                    toast("正在更新订阅…");
                    importSubscriptionUrl(src.optString("url"));
                });
                headerRow.addView(refresh);
            }
            sourceList.addView(headerRow);
            if (!open || summary == null) continue;
            JSONArray nodes = summary.optJSONArray("nodes");
            if (nodes == null) continue;
            List<Integer> order = new ArrayList<>();
            for (int j = 0; j < nodes.length(); j++) {
                JSONObject n = nodes.optJSONObject(j);
                if (n != null && id.equals(n.optString("sourceId"))) order.add(j);
            }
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
            for (int idx : order) {
                JSONObject n = nodes.optJSONObject(idx);
                if (n != null) sourceList.addView(nodeButton(idx, n, selectedTag));
            }
        }
    }

    /** 长按订阅行菜单：测试/更新（订阅才有）/删除（红色最下面，删前确认）。 */
    private void showSourceMenu(JSONObject src, String title, int count) {
        final String id = src.optString("id");
        boolean isSub = "subscription".equals(src.optString("kind"));
        LinearLayout box = new LinearLayout(this);
        box.setOrientation(LinearLayout.VERTICAL);
        box.setPadding(dp(8), dp(8), dp(8), dp(8));
        AlertDialog dialog = new AlertDialog.Builder(this)
                .setTitle(title).setView(box).create();
        Button test = button("测试延迟");
        test.setOnClickListener(v -> {
            dialog.dismiss();
            java.util.Set<String> set = expandedSources();
            set.add(id);
            saveExpanded(set);
            rebuildSourceList(loadSources());
            testDelays(id);
        });
        box.addView(test);
        if (isSub) {
            Button update = button("更新订阅");
            update.setOnClickListener(v -> {
                dialog.dismiss();
                toast("正在更新订阅…");
                importSubscriptionUrl(src.optString("url"));
            });
            box.addView(update);
        }
        Button del = button("删除");
        del.setTextColor(Color.rgb(220, 38, 38));
        del.setOnClickListener(v -> {
            dialog.dismiss();
            new AlertDialog.Builder(this)
                    .setTitle("删除这一条？")
                    .setMessage("确定删除「" + title + "」吗？它的 " + count
                            + " 个节点会一起删掉，其他订阅不受影响。"
                            + ((LinkVpnService.isRunning() || LinkVpnService.isConnecting())
                                    ? "现在连接中，删除后会重新连接；删完没有节点就会断开。"
                                    : ""))
                    .setPositiveButton("删除", (d, w) -> deleteSource(id))
                    .setNegativeButton("取消", null).show();
        });
        box.addView(del);
        dialog.show();
    }


    /**
     * 节点一行（tai 2026-12-27 发参考照片定）：最左边选中才有小橙点，
     * 接着国家圆标（圆里是国家代码字母），名字一行、协议一行在下面，
     * 右边延迟毫秒变色。没选中的左边空着，点整行选中。
     */
    private View nodeButton(int i, JSONObject n, String selectedTag) {
        String name = n.optString("name");
        String tag = n.optString("tag");
        boolean usable = n.optBoolean("usable");
        boolean selected = usable && !tag.isEmpty() && tag.equals(selectedTag);

        LinearLayout row = new LinearLayout(this);
        row.setOrientation(LinearLayout.HORIZONTAL);
        row.setGravity(Gravity.CENTER_VERTICAL);
        row.setPadding(dp(6), dp(8), dp(10), dp(8));
        row.setBackgroundColor(selected ? Color.rgb(219, 234, 254) : Color.WHITE);

        TextView dot = label(selected ? "●" : "", 11);
        dot.setPadding(0, 0, 0, 0);
        dot.setTextColor(Color.rgb(249, 115, 22));
        dot.setGravity(Gravity.CENTER);
        row.addView(dot, new LinearLayout.LayoutParams(dp(18),
                ViewGroup.LayoutParams.WRAP_CONTENT));

        String code = countryCode(name);
        TextView badge = label("", 11);
        badge.setPadding(0, 0, 0, 0);
        badge.setTypeface(Typeface.DEFAULT_BOLD);
        badge.setTextColor(Color.WHITE);
        badge.setGravity(Gravity.CENTER);
        GradientDrawable circle = new GradientDrawable();
        circle.setShape(GradientDrawable.OVAL);
        circle.setColor(badgeColor(code));
        badge.setBackground(circle);
        LinearLayout.LayoutParams badgeLp = new LinearLayout.LayoutParams(dp(12), dp(12));
        badgeLp.leftMargin = dp(2);
        badgeLp.rightMargin = dp(10);
        row.addView(badge, badgeLp);

        LinearLayout texts = new LinearLayout(this);
        texts.setOrientation(LinearLayout.VERTICAL);
        TextView nameView = label(name, 15);
        nameView.setPadding(0, 0, 0, 0);
        nameView.setTextColor(usable ? Color.BLACK : Color.rgb(156, 163, 175));
        nameView.setSingleLine(true);
        nameView.setEllipsize(android.text.TextUtils.TruncateAt.END);
        texts.addView(nameView);
        String sub = usable ? n.optString("protocol").toUpperCase(java.util.Locale.ROOT)
                : "不支持：" + n.optString("skipReason");
        TextView subView = label(sub, 12);
        subView.setPadding(0, dp(2), 0, 0);
        subView.setTextColor(Color.rgb(107, 114, 128));
        subView.setSingleLine(true);
        subView.setEllipsize(android.text.TextUtils.TruncateAt.END);
        texts.addView(subView);
        row.addView(texts, new LinearLayout.LayoutParams(0,
                ViewGroup.LayoutParams.WRAP_CONTENT, 1f));

        if (usable) {
            DelayResult d = delays.get(i);
            String delayText;
            int color = Color.rgb(136, 136, 136);
            if (d == null) delayText = "未测";
            else if ("ok".equals(d.state)) {
                delayText = d.ms + "ms";
                color = d.ms < 300 ? Color.rgb(22, 163, 74)
                        : (d.ms < 800 ? Color.rgb(217, 119, 6) : Color.rgb(220, 38, 38));
            } else if ("timeout".equals(d.state)) delayText = "超时";
            else delayText = "失败";
            TextView delayView = label(delayText, 13);
            delayView.setPadding(dp(8), 0, 0, 0);
            delayView.setTypeface(Typeface.DEFAULT_BOLD);
            delayView.setTextColor(color);
            row.addView(delayView);
        }

        if (usable && !tag.isEmpty()) {
            row.setClickable(true);
            row.setOnClickListener(v -> selectNode(tag, name));
        }
        return row;
    }

    /** 从节点名认国家代码：开头两个大写字母，或名字里的中文国名。认不出返回空。 */
    private String countryCode(String name) {
        if (name == null) return "";
        String t = name.trim();
        // 去掉开头的国旗符号等非字母字符再看代码。
        int k = 0;
        while (k < t.length() && !Character.isLetter(t.charAt(k))) k++;
        t = t.substring(k);
        if (t.length() >= 2 && Character.isUpperCase(t.charAt(0))
                && Character.isUpperCase(t.charAt(1))
                && (t.length() == 2 || !Character.isLetter(t.charAt(2)))) {
            return t.substring(0, 2);
        }
        String[][] known = {
                {"日本", "JP"}, {"新加坡", "SG"}, {"台湾", "TW"}, {"香港", "HK"},
                {"韩国", "KR"}, {"美国", "US"}, {"英国", "GB"}, {"德国", "DE"},
                {"法国", "FR"}, {"荷兰", "NL"}, {"印度", "IN"}, {"加拿大", "CA"},
                {"澳大利亚", "AU"}, {"澳洲", "AU"}, {"俄罗斯", "RU"}, {"土耳其", "TR"},
                {"巴西", "BR"}, {"阿根廷", "AR"}, {"墨西哥", "MX"}, {"西班牙", "ES"},
                {"意大利", "IT"}, {"瑞士", "CH"}, {"瑞典", "SE"}, {"挪威", "NO"},
                {"芬兰", "FI"}, {"丹麦", "DK"}, {"波兰", "PL"}, {"乌克兰", "UA"},
                {"越南", "VN"}, {"泰国", "TH"}, {"马来西亚", "MY"}, {"印度尼西亚", "ID"},
                {"印尼", "ID"}, {"菲律宾", "PH"}, {"阿联酋", "AE"}, {"迪拜", "AE"},
                {"沙特", "SA"}, {"南非", "ZA"}, {"埃及", "EG"}, {"尼日利亚", "NG"},
                {"智利", "CL"}, {"哥伦比亚", "CO"}, {"秘鲁", "PE"}, {"新西兰", "NZ"},
                {"爱尔兰", "IE"}, {"奥地利", "AT"}, {"比利时", "BE"}, {"捷克", "CZ"},
                {"匈牙利", "HU"}, {"罗马尼亚", "RO"}, {"保加利亚", "BG"}, {"希腊", "GR"},
                {"葡萄牙", "PT"}, {"冰岛", "IS"}, {"以色列", "IL"}, {"巴基斯坦", "PK"},
                {"孟加拉", "BD"}, {"斯里兰卡", "LK"}, {"尼泊尔", "NP"}, {"哈萨克斯坦", "KZ"},
                {"蒙古", "MN"}, {"柬埔寨", "KH"}, {"老挝", "LA"}, {"缅甸", "MM"},
                {"中国", "CN"}};
        for (String[] pair : known) {
            if (name.contains(pair[0])) return pair[1];
        }
        return "";
    }

    private int badgeColor(String code) {
        int[] palette = {
                Color.rgb(220, 38, 38), Color.rgb(37, 99, 235), Color.rgb(22, 163, 74),
                Color.rgb(217, 119, 6), Color.rgb(124, 58, 237), Color.rgb(8, 145, 178),
                Color.rgb(219, 39, 119), Color.rgb(65, 84, 241)};
        if (code == null || code.isEmpty()) return Color.rgb(107, 114, 128);
        return palette[Math.abs(code.hashCode()) % palette.length];
    }


    private void deleteSource(String id) {
        JSONArray sources = loadSources();
        JSONArray kept = new JSONArray();
        for (int i = 0; i < sources.length(); i++) {
            JSONObject src = sources.optJSONObject(i);
            if (src != null && !id.equals(src.optString("id"))) kept.put(src);
        }
        if (kept.length() == sources.length()) {
            toast("这条订阅已经不在了");
            return;
        }
        saveSources(kept);
        delays.clear();
        refreshSummary();
        boolean running = LinkVpnService.isRunning() || LinkVpnService.isConnecting();
        if (running && kept.length() == 0) {
            stopVpn();
            toast("已删除，没有节点了，已断开连接");
        } else {
            toast("已删除");
            if (running) applyConfigAndStart();
        }
        refreshHome();
    }

    private void refreshSummary() {
        JSONArray sources = loadSources();
        if (sources.length() == 0) {
            summary = null;
            rebuildSourceList(sources);
            rebuildNodeList();
            refreshHome();
            return;
        }
        try {
            summary = mergedSummary(sources);
            // 选中节点已被删（或 tag 变化）时回自动选择。
            String selectedTag = prefs.getString("selectedTag", "");
            if (!selectedTag.isEmpty()) {
                boolean exists = false;
                JSONArray nodes = summary.optJSONArray("nodes");
                if (nodes != null) {
                    for (int i = 0; i < nodes.length(); i++) {
                        JSONObject n = nodes.optJSONObject(i);
                        if (n != null && selectedTag.equals(n.optString("tag"))) {
                            exists = true;
                        }
                    }
                }
                if (!exists) {
                    prefs.edit().putString("selectedTag", "")
                            .putString("selectedName", "").apply();
                }
            }
        } catch (Throwable t) {
            summary = null;
            configSummary.setText("已保存的配置解析失败：" + t.getMessage());
        }
        rebuildSourceList(sources);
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
        boolean autoSelected = selectedTag.isEmpty();
        LinearLayout auto = new LinearLayout(this);
        auto.setOrientation(LinearLayout.HORIZONTAL);
        auto.setGravity(Gravity.CENTER_VERTICAL);
        auto.setPadding(dp(6), dp(10), dp(10), dp(10));
        auto.setBackgroundColor(autoSelected ? Color.rgb(219, 234, 254) : Color.WHITE);
        TextView autoDot = label(autoSelected ? "●" : "", 11);
        autoDot.setPadding(0, 0, 0, 0);
        autoDot.setTextColor(Color.rgb(249, 115, 22));
        autoDot.setGravity(Gravity.CENTER);
        auto.addView(autoDot, new LinearLayout.LayoutParams(dp(18),
                ViewGroup.LayoutParams.WRAP_CONTENT));
        TextView autoName = label("自动选最快", 15);
        autoName.setPadding(dp(24), 0, 0, 0);
        autoName.setTypeface(Typeface.DEFAULT_BOLD);
        auto.addView(autoName);
        auto.setClickable(true);
        auto.setOnClickListener(v -> selectNode("", ""));
        nodeList.addView(auto);
    }


    private int delayRank(JSONObject n, int index) {
        if (n == null || !n.optBoolean("usable")) return 3;
        DelayResult d = delays.get(index);
        if (d == null) return 1;
        return "ok".equals(d.state) ? 0 : 2;
    }

    /** 与电脑版一致：并发 TCP 连接 server:port 计时，超时 3 秒。 */
    private void testDelays(String onlySourceId) {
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
                        && (onlySourceId == null
                                || onlySourceId.equals(n.optString("sourceId")))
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
                if (onlySourceId == null) delays.clear();
                delays.putAll(results);
                delayTesting = false;
                delayButton.setEnabled(true);
                delayButton.setText("测延迟");
                rebuildNodeList();
                rebuildSourceList(loadSources());
                int ok = 0;
                for (DelayResult d : results.values()) if ("ok".equals(d.state)) ok++;
                toast("延迟测完，已按快慢排（" + ok + "/" + targets.size() + " 个连得上）");
            });
        }, "linkgo-delay").start();
    }

    private void selectNode(String tag, String name) {
        prefs.edit().putString("selectedTag", tag).putString("selectedName", name).apply();
        rebuildNodeList();
        rebuildSourceList(loadSources());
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
                .setMessage("会断开连接并删掉全部已导入的订阅和节点。")
                .setPositiveButton("清除", (d, w) -> {
                    stopVpn();
                    prefs.edit().remove("content").remove("url").remove("sources")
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
        p.addView(label("链行 LinkGo（工作名）试用版 0.1.37，未真机验证，"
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
        if (loadSources().length() == 0) {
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
        } else if (requestCode == 3 && resultCode == RESULT_OK && data != null) {
            importScanned(data.getStringExtra(ScanActivity.EXTRA_TEXT));
        } else if (requestCode == 3) {
            toast("已取消扫码");
        }
    }

    /** 生成配置写入内部文件并启动/重载服务。失败如实提示，不假装已连接。 */
    private void applyConfigAndStart() {
        JSONArray sources = loadSources();
        if (sources.length() == 0) return;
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
            String config = mergedConfig(sources,
                    prefs.getString("mode", "rule"),
                    prefs.getBoolean("share", false));
            config = applyAndroidConfigFixes(config, !selectedTag.isEmpty(),
                    prefs.getString("mode", "rule"));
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
     * 安卓配置修复注入（0.1.28；自有核心 core.go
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
    private String applyAndroidConfigFixes(String config, boolean manual, String mode) {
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
            // 7) 规则模式真分流（0.1.28）：APK assets 里的
            // geosite-cn/geoip-cn .srs 释放到 filesDir，注入本地
            // 规则集；国内域名 DNS 走 dns-direct、国内域名/IP
            // 路由直连，其余 DNS 经代理、流量走代理。释放失败
            // 抛错让连接如实失败，不静默降级冒充真分流。
            if ("rule".equals(mode)) {
                String geositePath = extractRuleSet("geosite-cn.srs");
                String geoipPath = extractRuleSet("geoip-cn.srs");
                JSONObject routeObj = root.getJSONObject("route");
                JSONArray ruleSets = new JSONArray();
                ruleSets.put(localRuleSet("geosite-cn", geositePath));
                ruleSets.put(localRuleSet("geoip-cn", geoipPath));
                routeObj.put("rule_set", ruleSets);
                JSONArray routeRules = routeObj.optJSONArray("rules");
                if (routeRules == null) routeRules = new JSONArray();
                JSONObject cnRule = new JSONObject();
                JSONArray cnSets = new JSONArray();
                cnSets.put("geosite-cn");
                cnSets.put("geoip-cn");
                cnRule.put("rule_set", cnSets);
                cnRule.put("action", "route");
                cnRule.put("outbound", "direct");
                routeRules.put(cnRule);
                routeObj.put("rules", routeRules);
                JSONObject dnsObj = root.getJSONObject("dns");
                JSONArray dnsRules = new JSONArray();
                JSONObject cnDns = new JSONObject();
                JSONArray cnDnsSets = new JSONArray();
                cnDnsSets.put("geosite-cn");
                cnDns.put("rule_set", cnDnsSets);
                cnDns.put("action", "route");
                cnDns.put("server", "dns-direct");
                dnsRules.put(cnDns);
                dnsObj.put("rules", dnsRules);
                dnsObj.put("final", "dns-remote");
                StepLog.step(this, "规则真分流已注入（本地 geosite-cn/geoip-cn）");
            }
            return root.toString();
        } catch (Throwable t) {
            if ("rule".equals(mode)) {
                // 规则模式注入失败 = 真分流没生效，如实失败，
                // 不拿降级配置冒充已分流。
                throw new IllegalStateException(
                        "规则分流准备失败：" + t.getMessage());
            }
            StepLog.step(this, "安卓配置修复注入失败，用原配置：" + t.getMessage());
            return config;
        }
    }

    private JSONObject localRuleSet(String tag, String path) throws Exception {
        JSONObject rs = new JSONObject();
        rs.put("type", "local");
        rs.put("tag", tag);
        rs.put("format", "binary");
        rs.put("path", path);
        return rs;
    }

    /** 把 APK assets/rulesets 里的 .srs 释放到 filesDir/rulesets。 */
    private String extractRuleSet(String name) throws Exception {
        File dir = new File(getFilesDir(), "rulesets");
        if (!dir.exists() && !dir.mkdirs()) {
            throw new IllegalStateException("规则集目录建不出来");
        }
        File dst = new File(dir, name);
        try (InputStream in = getAssets().open("rulesets/" + name);
             OutputStream out = new FileOutputStream(dst)) {
            byte[] buf = new byte[8192];
            int n;
            while ((n = in.read(buf)) > 0) out.write(buf, 0, n);
        }
        if (dst.length() == 0) throw new IllegalStateException("规则集文件是空的");
        return dst.getAbsolutePath();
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
