//! NetRelay 桌面应用入口：管理 `netrelay-core --ipc stdio` 子进程，
//! 向前端暴露通用 JSON-RPC 命令，并把核心事件转发成 Tauri 事件。

#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

use std::path::PathBuf;
use std::sync::{Arc, Mutex};
use std::time::Duration;

use netrelay_bridge::{Bridge, Event};
use serde::Serialize;
use serde_json::Value;
use tauri::menu::{Menu, MenuItem};
use tauri::tray::{MouseButton, MouseButtonState, TrayIconBuilder, TrayIconEvent};
use tauri::{AppHandle, Emitter, Manager, RunEvent, State};

/// 应用全局状态。
struct AppState {
    /// 当前核心进程；`None` 表示未运行或已退出。
    bridge: Arc<Mutex<Option<Bridge>>>,
    /// 核心配置路径（启动时解析一次）。
    config: Option<PathBuf>,
}

/// 推送给前端的核心事件，序列化后带 `type` 判别字段。
#[derive(Clone, Serialize)]
#[serde(tag = "type", rename_all = "lowercase")]
enum CoreEvent {
    Notification { method: String, params: Value },
    Stderr { line: String },
    Eof,
    Exited { code: Option<i32> },
    Invalid { line: String },
}

/// 解析核心可执行文件：环境变量优先，其次应用同目录，最后交给 PATH。
fn resolve_core_program() -> PathBuf {
    if let Ok(p) = std::env::var("NETRELAY_CORE_BIN") {
        if !p.is_empty() {
            return PathBuf::from(p);
        }
    }
    // 开发模式：优先使用 src-tauri/binaries 下按三元组命名的核心。
    #[cfg(debug_assertions)]
    if let (Some(dir), Some(target)) = (
        option_env!("CARGO_MANIFEST_DIR"),
        option_env!("NETRELAY_TARGET"),
    ) {
        let candidate = PathBuf::from(dir)
            .join("binaries")
            .join(format!("netrelay-core-{target}{}", std::env::consts::EXE_SUFFIX));
        if candidate.is_file() {
            return candidate;
        }
    }
    if let Ok(exe) = std::env::current_exe() {
        if let Some(dir) = exe.parent() {
            let candidate = dir.join(format!("netrelay-core{}", std::env::consts::EXE_SUFFIX));
            if candidate.is_file() {
                return candidate;
            }
        }
    }
    PathBuf::from(format!(
        "netrelay-core{}",
        std::env::consts::EXE_SUFFIX
    ))
}

/// 解析配置路径：`NETRELAY_CONFIG` > `--config` 参数 > 可执行文件/当前目录的 client.yaml。
fn resolve_config() -> Option<PathBuf> {
    if let Ok(p) = std::env::var("NETRELAY_CONFIG") {
        if !p.is_empty() {
            return Some(PathBuf::from(p));
        }
    }
    let args: Vec<String> = std::env::args().collect();
    let mut i = 1;
    while i < args.len() {
        if args[i] == "--config" && i + 1 < args.len() {
            return Some(PathBuf::from(&args[i + 1]));
        }
        if let Some(rest) = args[i].strip_prefix("--config=") {
            return Some(PathBuf::from(rest));
        }
        i += 1;
    }
    let mut candidates = Vec::new();
    if let Ok(exe) = std::env::current_exe() {
        if let Some(dir) = exe.parent() {
            candidates.push(dir.join("client.yaml"));
        }
    }
    if let Ok(cwd) = std::env::current_dir() {
        candidates.push(cwd.join("client.yaml"));
        candidates.push(cwd.join("configs/client.yaml"));
    }
    candidates.into_iter().find(|p| p.is_file())
}

/// 启动核心进程，并把事件接收端接到 Tauri 事件总线。
fn spawn_core(app: &AppHandle, config: &Option<PathBuf>) -> Result<Bridge, String> {
    let program = resolve_core_program();
    let mut args: Vec<String> = vec!["--ipc".into(), "stdio".into()];
    if let Some(cfg) = config {
        args.push("--config".into());
        args.push(cfg.to_string_lossy().into_owned());
    }
    let arg_refs: Vec<&str> = args.iter().map(String::as_str).collect();

    let (bridge, rx) = Bridge::spawn(&program, &arg_refs).map_err(|e| {
        format!("无法启动核心 {}: {e}", program.display())
    })?;

    let app = app.clone();
    std::thread::spawn(move || {
        while let Ok(event) = rx.recv() {
            let payload = match event {
                Event::Notification { method, params } => {
                    CoreEvent::Notification { method, params }
                }
                Event::Stderr(line) => CoreEvent::Stderr { line },
                Event::Eof => CoreEvent::Eof,
                Event::Exited { code } => CoreEvent::Exited { code },
                Event::Invalid(line) => CoreEvent::Invalid { line },
            };
            let _ = app.emit("core://event", payload);
        }
    });

    Ok(bridge)
}

/// 显示并聚焦主窗口。
fn show_main_window(app: &AppHandle) {
    if let Some(window) = app.get_webview_window("main") {
        let _ = window.show();
        let _ = window.unminimize();
        let _ = window.set_focus();
    }
}

/// 同步重启核心，供命令与托盘菜单复用。
fn restart_core_sync(app: &AppHandle) -> Result<(), String> {
    let state = app.state::<AppState>();
    let bridge = Arc::clone(&state.bridge);
    let config = state.config.clone();
    let old = bridge
        .lock()
        .map_err(|_| "核心状态锁损坏".to_string())?
        .take();
    if let Some(old) = old {
        let _ = old.shutdown(Duration::from_secs(3));
    }
    let fresh = spawn_core(app, &config)?;
    *bridge
        .lock()
        .map_err(|_| "核心状态锁损坏".to_string())? = Some(fresh);
    Ok(())
}

/// 创建托盘图标与菜单：左键显示窗口，菜单可重启核心或彻底退出。
fn setup_tray(app: &tauri::App) -> tauri::Result<()> {
    let show = MenuItem::with_id(app, "show", "显示主窗口", true, None::<&str>)?;
    let restart = MenuItem::with_id(app, "restart", "重启核心", true, None::<&str>)?;
    let quit = MenuItem::with_id(app, "quit", "退出", true, None::<&str>)?;
    let menu = Menu::with_items(app, &[&show, &restart, &quit])?;

    let mut builder = TrayIconBuilder::new()
        .tooltip("NetRelay")
        .menu(&menu)
        .show_menu_on_left_click(false)
        .on_menu_event(|app, event| match event.id.as_ref() {
            "show" => show_main_window(app),
            "restart" => {
                let app = app.clone();
                std::thread::spawn(move || {
                    if let Err(err) = restart_core_sync(&app) {
                        eprintln!("托盘重启核心失败: {err}");
                        let _ = app.emit("core://event", CoreEvent::Exited { code: None });
                    }
                });
            }
            "quit" => app.exit(0),
            _ => {}
        })
        .on_tray_icon_event(|tray, event| {
            if let TrayIconEvent::Click {
                button: MouseButton::Left,
                button_state: MouseButtonState::Up,
                ..
            } = event
            {
                show_main_window(tray.app_handle());
            }
        });
    if let Some(icon) = app.default_window_icon() {
        builder = builder.icon(icon.clone());
    }
    builder.build(app)?;
    Ok(())
}

/// 通用 JSON-RPC 请求。
#[tauri::command]
async fn core_request(
    state: State<'_, AppState>,
    method: String,
    params: Option<Value>,
) -> Result<Value, String> {
    let bridge = Arc::clone(&state.bridge);
    tauri::async_runtime::spawn_blocking(move || {
        let mut guard = bridge.lock().map_err(|_| "核心状态锁损坏".to_string())?;
        let bridge = guard.as_mut().ok_or_else(|| "核心未运行".to_string())?;
        // 映射建立可能需要等待重连窗口，给足时间。
        bridge
            .request(&method, params, Duration::from_secs(20))
            .map_err(|e| e.to_string())
    })
    .await
    .map_err(|e| e.to_string())?
}

/// 重启核心进程。
#[tauri::command]
async fn core_restart(app: AppHandle) -> Result<(), String> {
    tauri::async_runtime::spawn_blocking(move || restart_core_sync(&app))
        .await
        .map_err(|e| e.to_string())?
}

/// 核心是否仍在运行。
#[tauri::command]
fn core_running(state: State<'_, AppState>) -> bool {
    state
        .bridge
        .lock()
        .map(|guard| guard.as_ref().map(Bridge::is_running).unwrap_or(false))
        .unwrap_or(false)
}

/// 关闭核心（前端退出前调用）。
#[tauri::command]
async fn core_shutdown(state: State<'_, AppState>) -> Result<(), String> {
    let bridge = Arc::clone(&state.bridge);
    tauri::async_runtime::spawn_blocking(move || {
        let old = bridge.lock().map_err(|_| "核心状态锁损坏".to_string())?.take();
        if let Some(core) = old {
            let _ = core.shutdown(Duration::from_secs(3));
        }
        Ok::<(), String>(())
    })
    .await
    .map_err(|e| e.to_string())?
}

fn main() {
    let config = resolve_config();
    let state = AppState {
        bridge: Arc::new(Mutex::new(None)),
        config,
    };

    tauri::Builder::default()
        .manage(state)
        .invoke_handler(tauri::generate_handler![
            core_request,
            core_restart,
            core_running,
            core_shutdown
        ])
        .setup(|app| {
            let handle = app.handle().clone();
            let config = app.state::<AppState>().config.clone();
            match spawn_core(&handle, &config) {
                Ok(bridge) => {
                    *app.state::<AppState>()
                        .bridge
                        .lock()
                        .expect("核心状态锁") = Some(bridge);
                }
                Err(err) => {
                    // 启动失败不阻止界面打开，前端会显示“核心已退出”并允许重试。
                    eprintln!("{err}");
                    let _ = handle.emit("core://event", CoreEvent::Exited { code: None });
                }
            }
            setup_tray(app)?;
            Ok(())
        })
        .on_window_event(|window, event| {
            // 点击窗口关闭按钮时隐藏到托盘，避免误退出导致连接中断。
            if let tauri::WindowEvent::CloseRequested { api, .. } = event {
                api.prevent_close();
                let _ = window.hide();
            }
        })
        .build(tauri::generate_context!())
        .expect("构建 Tauri 应用失败")
        .run(|app, event| {
            if matches!(event, RunEvent::Exit) {
                shutdown_core(app);
            }
        });
}

/// 退出时优雅关闭核心；失败则等进程自然结束。
fn shutdown_core(app: &AppHandle) {
    let state = app.state::<AppState>();
    let mut guard = match state.bridge.lock() {
        Ok(guard) => guard,
        Err(_) => return,
    };
    if let Some(core) = guard.take() {
        drop(guard);
        let _ = core.shutdown(Duration::from_secs(3));
    }
}
