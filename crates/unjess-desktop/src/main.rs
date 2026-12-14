#![windows_subsystem = "windows"]

mod bridge;
mod cdp;
mod daemon;
mod types;

use std::error::Error;
use std::path::PathBuf;
use std::process::Child;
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
    dpi::{LogicalPosition, LogicalSize as WryLogicalSize},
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
use daemon::{is_server_online, try_spawn_server};
use types::{SharedBrowserInfo, UiIpcMessage, UserEvent};

const ICON_RGBA_32: &[u8] = include_bytes!("../../../assets/unjess_icon_32.rgba");

fn main() {
    if let Err(err) = run() {
        eprintln!("Unjess Desktop Error: {err}");
        let _ = std::fs::write("unjess-error.log", format!("Error: {err}\n"));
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

    let addr = "127.0.0.1:9757";
    let mut server_child: Option<Child> = None;

    if !is_server_online(addr) {
        server_child = try_spawn_server();
        let start = Instant::now();
        while start.elapsed() < Duration::from_millis(8000) {
            if is_server_online(addr) {
                println!("Unjess backend API server ready on {addr}.");
                break;
            }
            std::thread::sleep(Duration::from_millis(50));
        }
    } else {
        println!("Unjess backend API server already active on {addr}.");
    }

    let is_online = is_server_online(addr);

    #[cfg(windows)]
    let ui_data_dir: PathBuf = std::env::var("LOCALAPPDATA")
        .map(|p| PathBuf::from(p).join("Unjess").join("webview"))
        .unwrap_or_else(|_| PathBuf::from("webview_data"));
    #[cfg(windows)]
    let _ = std::fs::create_dir_all(&ui_data_dir);
    #[cfg(windows)]
    let mut ui_context = WebContext::new(Some(ui_data_dir));
    #[cfg(not(windows))]
    let mut ui_context = WebContext::default();

    let ipc_proxy = proxy.clone();
    let ui_builder = WebViewBuilder::new_with_web_context(&mut ui_context)
        .with_clipboard(true)
        .with_ipc_handler(move |req| {
            let body = req.body();
            if let Ok(msg) = serde_json::from_str::<UiIpcMessage>(body) {
                match msg.msg_type.as_str() {
                    "browser_bounds" => {
                        let _ = ipc_proxy.send_event(UserEvent::UpdateBrowserBounds {
                            visible: msg.visible,
                            x: msg.x,
                            y: msg.y,
                            width: msg.width,
                            height: msg.height,
                        });
                    }
                    "browser_nav" => {
                        let _ = ipc_proxy.send_event(UserEvent::BrowserUiCommand {
                            action: msg.action,
                            url: msg.url,
                        });
                    }
                    "window_control" => {
                        let _ = ipc_proxy.send_event(UserEvent::WindowControl {
                            action: msg.action,
                        });
                    }
                    _ => {}
                }
            }
        });

    #[cfg(target_os = "linux")]
    let vbox = window
        .default_vbox()
        .expect("default_vbox should exist on tao unix window");
    #[cfg(target_os = "linux")]
    let ui_webview = if is_online {
        ui_builder
            .with_url(format!("http://{addr}/desktop"))
            .build_gtk(vbox)?
    } else {
        ui_builder.with_html(HTML).build_gtk(vbox)?
    };

    #[cfg(not(target_os = "linux"))]
    let ui_webview = if is_online {
        ui_builder
            .with_url(format!("http://{addr}/desktop"))
            .build(&window)?
    } else {
        ui_builder.with_html(HTML).build(&window)?
    };

    // Persistent child WebView2 for the Sidebar / Tab Browser (preserves logins, cookies, and sessions)
    #[cfg(windows)]
    let browser_data_dir: PathBuf = std::env::var("LOCALAPPDATA")
        .map(|p| PathBuf::from(p).join("Unjess").join("browser_webview"))
        .unwrap_or_else(|_| PathBuf::from("browser_webview_data"));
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
            if url.starts_with("http://") || url.starts_with("https://") {
                let _ = popup_proxy.send_event(UserEvent::BrowserUiCommand {
                    action: "navigate".to_string(),
                    url,
                });
            }
            NewWindowResponse::Deny
        });

    #[cfg(windows)]
    {
        browser_builder = browser_builder.with_additional_browser_args(
            "--disable-features=msWebOOUI,msPdfOOUI,msSmartScreenProtection --disable-blink-features=AutomationControlled",
        );
    }

    #[cfg(not(target_os = "linux"))]
    let browser_webview: Option<WebView> = browser_builder.build_as_child(&window).ok();
    #[cfg(target_os = "linux")]
    let browser_webview: Option<WebView> = browser_builder.build_as_child(&window).ok();

    let shared_info = Arc::new(Mutex::new(SharedBrowserInfo {
        url: "about:blank".to_string(),
        title: String::new(),
        loading: false,
    }));

    if browser_webview.is_some() {
        start_native_browser_bridge(addr.to_string(), proxy.clone(), Arc::clone(&shared_info));
    }

    let mut ui_requested_visible = false;
    let mut last_maximized = window.is_maximized();
    let mut last_bounds = Rect {
        position: LogicalPosition::new(0.0, 0.0).into(),
        size: WryLogicalSize::new(420.0, 720.0).into(),
    };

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
                                if !url.trim().is_empty() {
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
                UserEvent::EnsureCaptureReady { tx } => {
                    let mut temp_shown = false;
                    if let Some(bwv) = &browser_webview {
                        if !ui_requested_visible {
                            let offscreen = Rect {
                                position: LogicalPosition::new(-1800.0, 0.0).into(),
                                size: WryLogicalSize::new(1100.0, 780.0).into(),
                            };
                            let _ = bwv.set_bounds(offscreen);
                            let _ = bwv.set_visible(true);
                            temp_shown = true;
                        }
                    }
                    let _ = tx.send(temp_shown);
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
                        let res = bwv.load_url(&url).map_err(|e| e.to_string());
                        let _ = tx.send(res);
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
                UserEvent::WindowControl { action } => {
                    match action.as_str() {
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
                                let _ = child.kill();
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
                    }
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
                    let _ = child.kill();
                }
                *control_flow = ControlFlow::Exit;
            }
            _ => (),
        }
    });
}
