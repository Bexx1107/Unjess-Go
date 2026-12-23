#![windows_subsystem = "windows"]

mod bridge;
mod cdp;
mod daemon;
mod security;
mod types;

use std::error::Error;
use std::path::PathBuf;
use std::sync::atomic::{AtomicBool, AtomicUsize, Ordering};
use std::sync::{Arc, Mutex};
use std::time::{Duration, Instant};
use tao::{
    dpi::LogicalSize,
    event::{Event, StartCause, WindowEvent},
    event_loop::{ControlFlow, EventLoopBuilder},
    window::{Icon, WindowBuilder},
};
use wry::{
    NewWindowResponse, PageLoadEvent, Rect, WebContext, WebView, WebViewBuilder,
    dpi::{LogicalPosition, LogicalSize as WryLogicalSize, PhysicalPosition},
};

#[cfg(target_os = "linux")]
use tao::platform::unix::WindowExtUnix;
#[cfg(target_os = "linux")]
use wry::WebViewBuilderExtUnix;
#[cfg(windows)]
use tao::platform::windows::WindowBuilderExtWindows;
#[cfg(windows)]
use wry::WebViewBuilderExtWindows;

use bridge::start_native_browser_bridge;
use cdp::call_webview2_cdp;
#[cfg(windows)]
use daemon::show_windows_error_box;
use daemon::{DaemonHandle, is_server_online, try_spawn_server};
use types::{SharedBrowserInfo, UiIpcMessage, UserEvent};

const ICON_RGBA_32: &[u8] = include_bytes!("../../../assets/unjess_icon_32.rgba");
const DAEMON_PORT: u16 = 9757;
const DAEMON_ADDR: &str = "127.0.0.1:9757";
const MAX_CONCURRENT_FILE_ACTIONS: usize = 4;

fn main() {
    if let Err(err) = run() {
        eprintln!("Unjess Desktop Error: {err}");
        security::append_desktop_log(&format!("Unjess Desktop Error: {err}"));
        #[cfg(windows)]
        {
            let msg = format!(
                "Unjess Desktop failed to start:\n\n{err}\n\nIf WebView2 initialization failed, ensure Microsoft Edge WebView2 Runtime is installed and WebView2Loader.dll is next to Unjess.exe."
            );
            show_windows_error_box("Unjess Desktop Error", &msg);
        }
    }
}

fn run() -> Result<(), Box<dyn Error>> {
    let event_loop = EventLoopBuilder::<UserEvent>::with_user_event().build();
    let proxy = event_loop.create_proxy();

    let window_icon = Icon::from_rgba(ICON_RGBA_32.to_vec(), 32, 32).ok();
    let mut wb = WindowBuilder::new()
        .with_title("Unjess — Autonomous AI Coding Harness")
        .with_decorations(false)
        .with_inner_size(LogicalSize::new(1360.0, 860.0))
        .with_min_inner_size(LogicalSize::new(480.0, 400.0));
    #[cfg(windows)]
    {
        wb = wb.with_undecorated_shadow(true);
    }
    if let Some(icon) = window_icon {
        wb = wb.with_window_icon(Some(icon));
    }
    let window = wb.build(&event_loop)?;

    const HTML: &str = r#"<!DOCTYPE html>
<html lang="en" class="dark">
<head>
  <meta charset="UTF-8">
  <title>Unjess — Connecting to Daemon</title>
  <style>
    body { margin:0; height:100vh; display:flex; align-items:center; justify-content:center;
      background:#171719; color:#f1efe9; font-family:Inter,-apple-system,sans-serif; }
    .card { max-width:420px; padding:28px; border-radius:20px; background:#202023;
      box-shadow:inset 0 1px 0 rgba(255,255,255,0.08), 0 14px 28px -12px rgba(0,0,0,0.72);
      text-align:center; }
    h1 { margin:0 0 8px; font-size:16px; font-weight:600; }
    p { margin:0 0 16px; font-size:13px; color:#a4a19b; line-height:1.5; }
    button { border:0; border-radius:11px; padding:9px 18px; background:#f1efe9; color:#171719;
      font-size:12.5px; font-weight:600; cursor:pointer; }
  </style>
</head>
<body>
  <div class="card">
    <h1>Starting Unjess Daemon…</h1>
    <p id="status">Waiting for local backend on http://127.0.0.1:9757</p>
    <button onclick="check()">Retry Now</button>
  </div>
  <script>
    async function check() {
      try {
        const res = await fetch('http://127.0.0.1:9757/api/health', { cache: 'no-store' });
        if (res.ok) { window.location.replace('http://127.0.0.1:9757/desktop'); return; }
      } catch (_) {}
      document.getElementById('status').textContent = 'Daemon not reachable yet on 127.0.0.1:9757. Retrying…';
    }
    setInterval(check, 1000);
  </script>
</body>
</html>"#;

    let mut server_child: Option<DaemonHandle> = None;

    if !is_server_online(DAEMON_ADDR) {
        server_child = try_spawn_server();
        let start = Instant::now();
        while start.elapsed() < Duration::from_millis(8000) {
            if is_server_online(DAEMON_ADDR) {
                println!("Unjess backend API server ready on {DAEMON_ADDR}.");
                break;
            }
            std::thread::sleep(Duration::from_millis(50));
        }
    } else {
        println!("Unjess backend API server already active on {DAEMON_ADDR}.");
    }

    let is_online = is_server_online(DAEMON_ADDR);

    // Per-session CSPRNG token authenticating privileged native file/URL IPC calls.
    let ipc_token = Arc::new(security::generate_bridge_token()?);
    let token_js_literal = serde_json::to_string(ipc_token.as_str())?;
    let ipc_init_script = format!(
        r#"(() => {{
            try {{
                if (window === window.top && (window.location.origin === 'http://127.0.0.1:{DAEMON_PORT}' || window.location.origin === 'http://localhost:{DAEMON_PORT}')) {{
                    Object.defineProperty(window, '__UNJESS_IPC_TOKEN__', {{
                        value: {token_js_literal},
                        writable: false,
                        configurable: false,
                        enumerable: false
                    }});
                }}
            }} catch (_) {{}}
        }})();"#,
    );

    #[cfg(windows)]
    let ui_data_dir: PathBuf = std::env::var("LOCALAPPDATA")
        .map(|p| PathBuf::from(p).join("Unjess").join("webview"))
        .unwrap_or_else(|_| std::env::temp_dir().join("Unjess").join("webview"));
    #[cfg(windows)]
    let _ = std::fs::create_dir_all(&ui_data_dir);
    #[cfg(windows)]
    let mut ui_context = WebContext::new(Some(ui_data_dir));
    #[cfg(not(windows))]
    let mut ui_context = WebContext::default();

    let ipc_proxy = proxy.clone();
    let ipc_token_check = Arc::clone(&ipc_token);
    let active_file_actions = Arc::new(AtomicUsize::new(0));
    let ui_nav_proxy = proxy.clone();
    let ui_popup_proxy = proxy.clone();
    let allow_one_html_load = Arc::new(AtomicBool::new(!is_online));

    let ui_builder = WebViewBuilder::new_with_web_context(&mut ui_context)
        .with_clipboard(true)
        .with_initialization_script(&ipc_init_script)
        .with_navigation_handler(move |url| {
            if security::is_allowed_daemon_origin(&url, DAEMON_PORT) || url == "about:blank" {
                return true;
            }
            if url.starts_with("data:text/html") && allow_one_html_load.swap(false, Ordering::SeqCst)
            {
                return true;
            }
            if security::validate_external_url(&url).is_ok() {
                let _ = ui_nav_proxy.send_event(UserEvent::OpenExternalUrlSilent { url });
                return false;
            }
            security::append_desktop_log(&format!("Blocked UI navigation to disallowed URL: {url}"));
            false
        })
        .with_new_window_req_handler(move |url, _features| {
            if security::validate_external_url(&url).is_ok() {
                let _ = ui_popup_proxy.send_event(UserEvent::OpenExternalUrlSilent { url });
            } else {
                security::append_desktop_log(&format!(
                    "Blocked UI popup to disallowed URL: {url}"
                ));
            }
            NewWindowResponse::Deny
        })
        .with_ipc_handler(move |req| {
            let origin_uri = req.uri().to_string();
            if !security::is_allowed_daemon_origin(&origin_uri, DAEMON_PORT) {
                security::append_desktop_log(&format!(
                    "Rejected IPC message from untrusted origin: {origin_uri}"
                ));
                return;
            }
            let body = req.body();
            let Ok(msg) = serde_json::from_str::<UiIpcMessage>(body) else {
                return;
            };
            match msg.msg_type.as_str() {
                "browser_bounds" => {
                    if !msg.token.is_empty()
                        && !security::constant_time_eq(&msg.token, ipc_token_check.as_str())
                    {
                        return;
                    }
                    let _ = ipc_proxy.send_event(UserEvent::UpdateBrowserBounds {
                        visible: msg.visible,
                        x: msg.x,
                        y: msg.y,
                        width: msg.width,
                        height: msg.height,
                    });
                }
                "browser_nav" => {
                    if !msg.token.is_empty()
                        && !security::constant_time_eq(&msg.token, ipc_token_check.as_str())
                    {
                        return;
                    }
                    let _ = ipc_proxy.send_event(UserEvent::BrowserUiCommand {
                        action: msg.action,
                        url: msg.url,
                    });
                }
                "window_control" => {
                    if !msg.token.is_empty()
                        && !security::constant_time_eq(&msg.token, ipc_token_check.as_str())
                    {
                        return;
                    }
                    let _ = ipc_proxy.send_event(UserEvent::WindowControl {
                        action: msg.action,
                    });
                }
                "reveal_in_explorer" | "open_external" | "open_external_url" => {
                    let action = msg.msg_type;
                    let request_id = msg.request_id;
                    if ipc_token_check.is_empty()
                        || !security::constant_time_eq(&msg.token, ipc_token_check.as_str())
                    {
                        security::append_desktop_log(&format!(
                            "Rejected {action} IPC call with missing or invalid token"
                        ));
                        let _ = ipc_proxy.send_event(UserEvent::FileActionResult {
                            request_id,
                            action,
                            ok: false,
                            path: String::new(),
                            error: "unauthorized IPC token".to_string(),
                        });
                        return;
                    }
                    let in_flight = active_file_actions.fetch_add(1, Ordering::AcqRel);
                    if in_flight >= MAX_CONCURRENT_FILE_ACTIONS {
                        active_file_actions.fetch_sub(1, Ordering::AcqRel);
                        let _ = ipc_proxy.send_event(UserEvent::FileActionResult {
                            request_id,
                            action,
                            ok: false,
                            path: String::new(),
                            error: "too many concurrent file actions".to_string(),
                        });
                        return;
                    }
                    let proxy_bg = ipc_proxy.clone();
                    let counter_bg = Arc::clone(&active_file_actions);
                    let target = if action == "open_external_url" {
                        msg.url
                    } else {
                        msg.path
                    };
                    std::thread::spawn(move || {
                        let res = match action.as_str() {
                            "reveal_in_explorer" => security::reveal_in_explorer(&target),
                            "open_external" => security::open_external(&target),
                            "open_external_url" => security::open_external_url(&target),
                            _ => Err("unsupported action".to_string()),
                        };
                        counter_bg.fetch_sub(1, Ordering::AcqRel);
                        match res {
                            Ok(resolved) => {
                                let _ = proxy_bg.send_event(UserEvent::FileActionResult {
                                    request_id,
                                    action,
                                    ok: true,
                                    path: resolved,
                                    error: String::new(),
                                });
                            }
                            Err(e) => {
                                security::append_desktop_log(&format!(
                                    "IPC {action} rejected: {e}"
                                ));
                                let _ = proxy_bg.send_event(UserEvent::FileActionResult {
                                    request_id,
                                    action,
                                    ok: false,
                                    path: String::new(),
                                    error: e,
                                });
                            }
                        }
                    });
                }
                _ => {}
            }
        });

    #[cfg(target_os = "linux")]
    let vbox = window
        .default_vbox()
        .expect("default_vbox should exist on tao unix window");
    #[cfg(target_os = "linux")]
    let ui_webview = if is_online {
        ui_builder
            .with_url(format!("http://{DAEMON_ADDR}/desktop"))
            .build_gtk(vbox)?
    } else {
        ui_builder.with_html(HTML).build_gtk(vbox)?
    };

    #[cfg(not(target_os = "linux"))]
    let ui_webview = if is_online {
        ui_builder
            .with_url(format!("http://{DAEMON_ADDR}/desktop"))
            .build(&window)?
    } else {
        ui_builder.with_html(HTML).build(&window)?
    };

    // Persistent child WebView2 for the Sidebar / Tab Browser (preserves logins, cookies, and sessions)
    #[cfg(windows)]
    let browser_data_dir: PathBuf = std::env::var("LOCALAPPDATA")
        .map(|p| PathBuf::from(p).join("Unjess").join("browser_webview"))
        .unwrap_or_else(|_| std::env::temp_dir().join("Unjess").join("browser_webview"));
    #[cfg(windows)]
    let _ = std::fs::create_dir_all(&browser_data_dir);
    #[cfg(windows)]
    let mut browser_context = WebContext::new(Some(browser_data_dir));
    #[cfg(not(windows))]
    let mut browser_context = WebContext::default();

    let load_proxy = proxy.clone();
    let title_proxy = proxy.clone();
    let popup_proxy = proxy.clone();

    #[allow(unused_mut)]
    let mut browser_builder = WebViewBuilder::new_with_web_context(&mut browser_context)
        .with_visible(false)
        .with_clipboard(true)
        .with_autoplay(true)
        .with_back_forward_navigation_gestures(true)
        .with_bounds(Rect {
            position: LogicalPosition::new(0.0, 0.0).into(),
            size: WryLogicalSize::new(10.0, 10.0).into(),
        })
        .with_url("about:blank")
        .with_navigation_handler(|url| {
            url == "about:blank" || security::validate_external_url(&url).is_ok()
        })
        .with_on_page_load_handler(move |event, url| {
            let loading = matches!(event, PageLoadEvent::Started);
            let _ = load_proxy.send_event(UserEvent::BrowserPageEvent {
                url: Some(url),
                title: None,
                loading: Some(loading),
            });
        })
        .with_document_title_changed_handler(move |title| {
            let _ = title_proxy.send_event(UserEvent::BrowserPageEvent {
                url: None,
                title: Some(title),
                loading: None,
            });
        })
        .with_new_window_req_handler(move |url, _features| {
            if security::validate_external_url(&url).is_ok() {
                let _ = popup_proxy.send_event(UserEvent::BrowserUiCommand {
                    action: "navigate".to_string(),
                    url,
                });
            }
            NewWindowResponse::Deny
        });

    #[cfg(windows)]
    {
        // SmartScreen remains enabled for persistent logged-in browsing.
        browser_builder = browser_builder.with_additional_browser_args(
            "--disable-features=msWebOOUI,msPdfOOUI --disable-blink-features=AutomationControlled",
        );
    }

    let browser_webview: Option<WebView> = browser_builder.build_as_child(&window).ok();

    let shared_info = Arc::new(Mutex::new(SharedBrowserInfo {
        url: "about:blank".to_string(),
        title: String::new(),
        loading: false,
    }));

    if browser_webview.is_some() {
        start_native_browser_bridge(
            DAEMON_ADDR.to_string(),
            proxy.clone(),
            Arc::clone(&shared_info),
        );
    }

    let mut ui_requested_visible = false;
    let mut last_maximized = window.is_maximized();
    let mut last_bounds = Rect {
        position: LogicalPosition::new(0.0, 0.0).into(),
        size: WryLogicalSize::new(420.0, 720.0).into(),
    };
    let mut last_silent_open: Option<Instant> = None;

    event_loop.run(move |event, _, control_flow| {
        *control_flow = ControlFlow::Wait;

        let _ = (&ui_webview, &ui_context, &browser_webview, &browser_context);

        match event {
            Event::NewEvents(StartCause::Init) => {
                println!("Unjess Native Desktop window initialized successfully.");
            }
            Event::UserEvent(user_ev) => match user_ev {
                UserEvent::UpdateBrowserBounds {
                    visible,
                    x,
                    y,
                    width,
                    height,
                } => {
                    ui_requested_visible = visible && width >= 20.0 && height >= 20.0;
                    if let Some(bwv) = &browser_webview {
                        if ui_requested_visible {
                            let rect = Rect {
                                position: LogicalPosition::new(x, y).into(),
                                size: WryLogicalSize::new(width.max(20.0), height.max(20.0)).into(),
                            };
                            last_bounds = rect;
                            let _ = bwv.set_bounds(rect);
                            let _ = bwv.set_visible(true);
                        } else {
                            let _ = bwv.set_visible(false);
                        }
                    }
                }
                UserEvent::BrowserUiCommand { action, url } => {
                    if let Some(bwv) = &browser_webview {
                        match action.as_str() {
                            "navigate" => {
                                if !url.trim().is_empty()
                                    && (url == "about:blank"
                                        || security::validate_external_url(&url).is_ok())
                                {
                                    let _ = bwv.load_url(url.trim());
                                }
                            }
                            "back" => {
                                let _ = bwv.go_back();
                            }
                            "forward" => {
                                let _ = bwv.go_forward();
                            }
                            "reload" => {
                                let _ = bwv.reload();
                            }
                            "clear_data" | "clear_cookies" => {
                                let _ = bwv.clear_all_browsing_data();
                            }
                            _ => {}
                        }
                    }
                }
                UserEvent::BrowserPageEvent {
                    url,
                    title,
                    loading,
                } => {
                    let snap = if let Ok(mut guard) = shared_info.lock() {
                        if let Some(u) = url {
                            guard.url = u;
                        }
                        if let Some(t) = title {
                            guard.title = t;
                        }
                        if let Some(l) = loading {
                            guard.loading = l;
                        }
                        guard.clone()
                    } else {
                        SharedBrowserInfo::default()
                    };

                    let payload = serde_json::json!({
                        "url": snap.url,
                        "title": snap.title,
                        "loading": snap.loading,
                    });
                    let js = format!(
                        "window.__onNativeBrowserState && window.__onNativeBrowserState({payload});"
                    );
                    let _ = ui_webview.evaluate_script(&js);
                }
                UserEvent::AgentNotifyPane { url, action } => {
                    let payload = serde_json::json!({
                        "url": url,
                        "action": action,
                    });
                    let js = format!(
                        "window.__onAgentBrowserActivity && window.__onAgentBrowserActivity({payload});"
                    );
                    let _ = ui_webview.evaluate_script(&js);
                }
                UserEvent::EnsureCaptureReady { show, tx } => {
                    let mut touched = false;
                    if let Some(bwv) = &browser_webview {
                        if !ui_requested_visible {
                            // Position strictly outside the entire virtual desktop so
                            // hidden capture never flashes on secondary/left monitors.
                            let (vx, vy, vw, vh) = security::virtual_screen_bounds();
                            let win_pos = window.inner_position().unwrap_or_default();
                            let (off_x, off_y) = security::compute_offscreen_position(
                                vx, vy, vw, vh, win_pos.x, win_pos.y,
                            );
                            let offscreen = Rect {
                                position: PhysicalPosition::new(off_x, off_y).into(),
                                size: WryLogicalSize::new(1100.0, 780.0).into(),
                            };
                            let _ = bwv.set_bounds(offscreen);
                            if show {
                                let _ = bwv.set_visible(true);
                            }
                            touched = true;
                        }
                    }
                    let _ = tx.send(touched);
                }
                UserEvent::RestoreHiddenAfterCapture => {
                    if !ui_requested_visible {
                        if let Some(bwv) = &browser_webview {
                            let _ = bwv.set_visible(false);
                            let _ = bwv.set_bounds(last_bounds);
                        }
                    }
                }
                UserEvent::NavigateUrl { url, tx } => {
                    if let Some(bwv) = &browser_webview {
                        if url != "about:blank" && security::validate_external_url(&url).is_err() {
                            let _ = tx.send(Err("Blocked URL scheme".to_string()));
                        } else {
                            let res = bwv.load_url(&url).map_err(|e| e.to_string());
                            let _ = tx.send(res);
                        }
                    } else {
                        let _ = tx.send(Err("Browser WebView unavailable".to_string()));
                    }
                }
                UserEvent::NavHistory { op, tx } => {
                    if let Some(bwv) = &browser_webview {
                        let res = match op.as_str() {
                            "back" => bwv.go_back(),
                            "forward" => bwv.go_forward(),
                            "reload" => bwv.reload(),
                            "clear_data" | "clear_cookies" => bwv.clear_all_browsing_data(),
                            _ => Ok(()),
                        }
                        .map_err(|e| e.to_string());
                        let _ = tx.send(res);
                    } else {
                        let _ = tx.send(Err("Browser WebView unavailable".to_string()));
                    }
                }
                UserEvent::EvalJs { script, tx } => {
                    if let Some(bwv) = &browser_webview {
                        let tx_cb = tx.clone();
                        if let Err(e) = bwv.evaluate_script_with_callback(&script, move |out| {
                            let _ = tx_cb.send(Ok(out));
                        }) {
                            let _ = tx.send(Err(e.to_string()));
                        }
                    } else {
                        let _ = tx.send(Err("Browser WebView unavailable".to_string()));
                    }
                }
                UserEvent::CdpCall {
                    method,
                    params_json,
                    tx,
                } => {
                    if let Some(bwv) = &browser_webview {
                        call_webview2_cdp(bwv, &method, &params_json, tx);
                    } else {
                        let _ = tx.send(Err("Browser WebView unavailable".to_string()));
                    }
                }
                UserEvent::WindowControl { action } => match action.as_str() {
                    "drag" => {
                        let _ = window.drag_window();
                    }
                    "minimize" => {
                        window.set_minimized(true);
                    }
                    "toggle_maximize" => {
                        let next = !window.is_maximized();
                        window.set_maximized(next);
                        last_maximized = next;
                        let js = format!(
                            "window.__onNativeWindowState && window.__onNativeWindowState({{\"maximized\":{next}}});"
                        );
                        let _ = ui_webview.evaluate_script(&js);
                    }
                    "close" => {
                        if let Some(mut child) = server_child.take() {
                            child.kill_and_wait();
                        }
                        *control_flow = ControlFlow::Exit;
                    }
                    "sync_state" => {
                        let is_max = window.is_maximized();
                        last_maximized = is_max;
                        let js = format!(
                            "window.__onNativeWindowState && window.__onNativeWindowState({{\"maximized\":{is_max}}});"
                        );
                        let _ = ui_webview.evaluate_script(&js);
                    }
                    _ => {}
                },
                UserEvent::FileActionResult {
                    request_id,
                    action,
                    ok,
                    path,
                    error,
                } => {
                    let payload = serde_json::json!({
                        "request_id": request_id,
                        "action": action,
                        "ok": ok,
                        "path": path,
                        "error": error,
                    });
                    let js = format!(
                        "window.__onNativeFileActionResult && window.__onNativeFileActionResult({payload});"
                    );
                    let _ = ui_webview.evaluate_script(&js);
                }
                UserEvent::OpenExternalUrlSilent { url } => {
                    let now = Instant::now();
                    if let Some(prev) = last_silent_open {
                        if now.duration_since(prev) < Duration::from_millis(300) {
                            return;
                        }
                    }
                    last_silent_open = Some(now);
                    std::thread::spawn(move || {
                        if let Err(e) = security::open_external_url(&url) {
                            security::append_desktop_log(&format!(
                                "Failed to open external URL {url}: {e}"
                            ));
                        }
                    });
                }
            },
            Event::WindowEvent {
                event: WindowEvent::Resized(_),
                ..
            } => {
                let is_max = window.is_maximized();
                if is_max != last_maximized {
                    last_maximized = is_max;
                    let js = format!(
                        "window.__onNativeWindowState && window.__onNativeWindowState({{\"maximized\":{is_max}}});"
                    );
                    let _ = ui_webview.evaluate_script(&js);
                }
            }
            Event::WindowEvent {
                event: WindowEvent::CloseRequested,
                ..
            } => {
                if let Some(mut child) = server_child.take() {
                    child.kill_and_wait();
                }
                *control_flow = ControlFlow::Exit;
            }
            _ => (),
        }
    });
}
