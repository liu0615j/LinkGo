package com.liu0615j.linkgo;

import android.app.Application;
import android.content.Context;

/** 最早安装崩溃日志，启动路径任何异常都先落盘。 */
public class LinkApplication extends Application {
    @Override
    protected void attachBaseContext(Context base) {
        super.attachBaseContext(base);
        try { CrashLog.install(base); } catch (Throwable ignored) {}
    }
    @Override
    public void onCreate() {
        super.onCreate();
        try { CrashLog.install(this); } catch (Throwable ignored) {}
    }
}
