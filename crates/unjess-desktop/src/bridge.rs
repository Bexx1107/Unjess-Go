use std::io::{BufRead, BufReader, Read, Write};
use std::net::{SocketAddr, TcpListener, TcpStream};
use std::sync::{Arc, Mutex, mpsc};
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};
use tao::event_loop::EventLoopProxy;

use crate::cdp::{dispatch_key_sequence, proxy_cdp_call, proxy_eval_js};
use crate::types::{
    BridgeActionRequest, BridgeActionResponse, InteractiveElement, SharedBrowserInfo, UserEvent,
    SOM_INDEXER_SCRIPT,
};

pub fn post_bridge_heartbeat(
    daemon_addr: &str,
    bridge_url: &str,
    token: &str,
    info: &Arc<Mutex<SharedBrowserInfo>>,
) {
    let Ok(socket) = daemon_addr.parse::<SocketAddr>() else {
        return;
    };
    let Ok(mut stream) = TcpStream::connect_timeout(&socket, Duration::from_millis(400)) else {
        return;
    };
    let _ = stream.set_write_timeout(Some(Duration::from_millis(500)));
    let _ = stream.set_read_timeout(Some(Duration::from_millis(500)));

    let snap = info.lock().map(|g| g.clone()).unwrap_or_default();
    let payload = serde_json::json!({
        "bridge_url": bridge_url,
        "token": token,
        "pid": std::process::id(),
        "url": snap.url,
        "title": snap.title,
    })
    .to_string();

    let req = format!(
        "POST /api/harness/browser/native-bridge HTTP/1.1\r\nHost: {daemon_addr}\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{}",
        payload.len(),
        payload
    );
    let _ = stream.write_all(req.as_bytes());
    let mut sink = [0u8; 256];
    let _ = stream.read(&mut sink);
}

pub fn execute_bridge_action(
    proxy: &EventLoopProxy<UserEvent>,
    req: BridgeActionRequest,
) -> BridgeActionResponse {
    let action = if req.action.trim().is_empty() {
        "screenshot".to_string()
    } else {
        req.action.trim().to_lowercase()
    };

    let _ = proxy.send_event(UserEvent::AgentNotifyPane {
        url: req.url.clone(),
        action: action.clone(),
    });
    std::thread::sleep(Duration::from_millis(140));

    let mut eval_output = String::new();
    let action_summary: String;

    match action.as_str() {
        "navigate" | "goto" | "open" => {
            let target = req.url.trim().to_string();
            if target.is_empty() {
                return BridgeActionResponse {
                    ok: false,
                    error: "url is required for navigate action".to_string(),
                    ..Default::default()
                };
            }
            let (tx, rx) = mpsc::channel();
            if proxy
                .send_event(UserEvent::NavigateUrl {
                    url: target.clone(),
                    tx,
                })
                .is_err()
            {
                return BridgeActionResponse {
                    ok: false,
                    error: "Desktop window closed".to_string(),
                    ..Default::default()
                };
            }
            if let Ok(Err(e)) = rx.recv_timeout(Duration::from_secs(5)) {
                return BridgeActionResponse {
                    ok: false,
                    error: format!("navigation failed: {e}"),
                    ..Default::default()
                };
            }
            std::thread::sleep(Duration::from_millis(550));
            let deadline = Instant::now() + Duration::from_secs(6);
            while Instant::now() < deadline {
                if let Ok(state_raw) = proxy_eval_js(proxy, "document.readyState".to_string(), 1500) {
                    if state_raw.contains("complete") {
                        break;
                    }
                }
                std::thread::sleep(Duration::from_millis(150));
            }
            std::thread::sleep(Duration::from_millis(320));
            action_summary = format!("Navigated Sidebar Browser to {target}");
        }
        "back" | "forward" | "reload" | "clear_data" | "clear_cookies" => {
            let (tx, rx) = mpsc::channel();
            let _ = proxy.send_event(UserEvent::NavHistory {
                op: action.clone(),
                tx,
            });
            let _ = rx.recv_timeout(Duration::from_secs(4));
            std::thread::sleep(Duration::from_millis(500));
            action_summary = format!("Executed browser {action}");
        }
        "click" => {
            if req.index <= 0 && req.selector.trim().is_empty() {
                return BridgeActionResponse {
                    ok: false,
                    error: "index or selector is required for click action".to_string(),
                    ..Default::default()
                };
            }
            let query_js = if req.index > 0 {
                format!(
                    r#"(() => {{
                        const el = document.querySelector('[data-bu-idx="{}"]');
                        if (!el) return {{ found: false }};
                        el.scrollIntoView({{ block: 'center', inline: 'center' }});
                        const rect = el.getBoundingClientRect();
                        const tag = el.tagName.toLowerCase();
                        let text = el.innerText || el.value || el.placeholder || el.getAttribute('aria-label') || '';
                        text = text.trim().replace(/[\r\n\t]+/g, ' ').replace(/\s{{2,}}/g, ' ').slice(0, 50);
                        return {{
                            found: true,
                            tag,
                            text,
                            x: Math.round(rect.left + rect.width / 2),
                            y: Math.round(rect.top + rect.height / 2)
                        }};
                    }})()"#,
                    req.index
                )
            } else {
                let sel_json = serde_json::to_string(&req.selector).unwrap_or_else(|_| "\"\"".to_string());
                format!(
                    r#"(() => {{
                        const el = document.querySelector({sel_json});
                        if (!el) return {{ found: false }};
                        el.scrollIntoView({{ block: 'center', inline: 'center' }});
                        const rect = el.getBoundingClientRect();
                        const tag = el.tagName.toLowerCase();
                        let text = el.innerText || el.value || el.placeholder || el.getAttribute('aria-label') || '';
                        text = text.trim().replace(/[\r\n\t]+/g, ' ').replace(/\s{{2,}}/g, ' ').slice(0, 50);
                        return {{
                            found: true,
                            tag,
                            text,
                            x: Math.round(rect.left + rect.width / 2),
                            y: Math.round(rect.top + rect.height / 2)
                        }};
                    }})()"#
                )
            };

            let raw_pos = match proxy_eval_js(proxy, query_js, 5000) {
                Ok(v) => v,
                Err(e) => {
                    return BridgeActionResponse {
                        ok: false,
                        error: e,
                        ..Default::default()
                    };
                }
            };
            let parsed: serde_json::Value = serde_json::from_str(&raw_pos).unwrap_or_default();
            if !parsed.get("found").and_then(|v| v.as_bool()).unwrap_or(false) {
                let msg = if req.index > 0 {
                    format!("element [{}] not found on page", req.index)
                } else {
                    format!("selector {:?} not found on page", req.selector)
                };
                return BridgeActionResponse {
                    ok: false,
                    error: msg,
                    ..Default::default()
                };
            }
            let x = parsed.get("x").and_then(|v| v.as_i64()).unwrap_or(0);
            let y = parsed.get("y").and_then(|v| v.as_i64()).unwrap_or(0);
            let tag = parsed.get("tag").and_then(|v| v.as_str()).unwrap_or("element");
            let text = parsed.get("text").and_then(|v| v.as_str()).unwrap_or("");

            let cdp_clicked = proxy_cdp_call(
                proxy,
                "Input.dispatchMouseEvent",
                serde_json::json!({ "type": "mousePressed", "x": x, "y": y, "button": "left", "clickCount": 1 }),
                2500,
            )
            .is_ok();
            if cdp_clicked {
                let _ = proxy_cdp_call(
                    proxy,
                    "Input.dispatchMouseEvent",
                    serde_json::json!({ "type": "mouseReleased", "x": x, "y": y, "button": "left", "clickCount": 1 }),
                    2500,
                );
            } else {
                let fallback_click = if req.index > 0 {
                    format!(r#"document.querySelector('[data-bu-idx="{}"]')?.click()"#, req.index)
                } else {
                    let sel_json = serde_json::to_string(&req.selector).unwrap_or_else(|_| "\"\"".to_string());
                    format!(r#"document.querySelector({sel_json})?.click()"#)
                };
                let _ = proxy_eval_js(proxy, fallback_click, 2500);
            }

            std::thread::sleep(Duration::from_millis(650));
            action_summary = if req.index > 0 {
                format!("Clicked element [{}] <{}>{}</{}>", req.index, tag, text, tag)
            } else {
                format!("Clicked element matching selector {:?}", req.selector)
            };
        }
        "type" | "input" | "fill" => {
            if req.index <= 0 && req.selector.trim().is_empty() {
                return BridgeActionResponse {
                    ok: false,
                    error: "index or selector is required for type action".to_string(),
                    ..Default::default()
                };
            }
            let target_expr = if req.index > 0 {
                format!(r#"document.querySelector('[data-bu-idx="{}"]')"#, req.index)
            } else {
                let sel_json = serde_json::to_string(&req.selector).unwrap_or_else(|_| "\"\"".to_string());
                format!(r#"document.querySelector({sel_json})"#)
            };
            let text_json = serde_json::to_string(&req.text).unwrap_or_else(|_| "\"\"".to_string());
            let type_js = format!(
                r#"(() => {{
                    const el = {target_expr};
                    if (!el) return {{ found: false }};
                    el.scrollIntoView({{ block: 'center', inline: 'center' }});
                    el.focus();
                    const tag = el.tagName.toLowerCase();
                    if (tag === 'input') {{
                        const setter = Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype, 'value')?.set;
                        if (setter) setter.call(el, {text_json}); else el.value = {text_json};
                    }} else if (tag === 'textarea') {{
                        const setter = Object.getOwnPropertyDescriptor(window.HTMLTextAreaElement.prototype, 'value')?.set;
                        if (setter) setter.call(el, {text_json}); else el.value = {text_json};
                    }} else if (el.isContentEditable) {{
                        el.innerText = {text_json};
                    }} else {{
                        el.value = {text_json};
                    }}
                    el.dispatchEvent(new Event('input', {{ bubbles: true }}));
                    el.dispatchEvent(new Event('change', {{ bubbles: true }}));
                    return {{ found: true, tag }};
                }})()"#
            );
            let raw_res = match proxy_eval_js(proxy, type_js, 5000) {
                Ok(v) => v,
                Err(e) => {
                    return BridgeActionResponse {
                        ok: false,
                        error: e,
                        ..Default::default()
                    };
                }
            };
            let parsed: serde_json::Value = serde_json::from_str(&raw_res).unwrap_or_default();
            if !parsed.get("found").and_then(|v| v.as_bool()).unwrap_or(false) {
                let msg = if req.index > 0 {
                    format!("element [{}] not found on page", req.index)
                } else {
                    format!("selector {:?} not found on page", req.selector)
                };
                return BridgeActionResponse {
                    ok: false,
                    error: msg,
                    ..Default::default()
                };
            }
            let tag = parsed.get("tag").and_then(|v| v.as_str()).unwrap_or("input");
            if req.press_enter {
                dispatch_key_sequence(proxy, "Enter");
                let submit_js = format!(
                    r#"(() => {{
                        const el = {target_expr};
                        if (el && el.form) {{
                            if (typeof el.form.requestSubmit === 'function') el.form.requestSubmit();
                            else el.form.submit();
                        }}
                    }})()"#
                );
                let _ = proxy_eval_js(proxy, submit_js, 2500);
            }
            std::thread::sleep(Duration::from_millis(650));
            let enter_note = if req.press_enter { " (pressed Enter)" } else { "" };
            action_summary = if req.index > 0 {
                format!("Typed {:?} into element [{}] <{}>{}", req.text, req.index, tag, enter_note)
            } else {
                format!("Typed {:?} into {:?}{}", req.text, req.selector, enter_note)
            };
        }
        "scroll" => {
            let amt = if req.amount > 0 { req.amount } else { 550 };
            let dy = if req.direction.trim().eq_ignore_ascii_case("up") {
                -amt
            } else {
                amt
            };
            let _ = proxy_eval_js(
                proxy,
                format!("window.scrollBy({{ top: {dy}, behavior: 'instant' }});"),
                3000,
            );
            std::thread::sleep(Duration::from_millis(350));
            let dir_label = if dy < 0 { "up" } else { "down" };
            action_summary = format!("Scrolled {dir_label} by {amt}px");
        }
        "press_key" => {
            let key = if req.key.trim().is_empty() {
                "Enter"
            } else {
                req.key.trim()
            };
            dispatch_key_sequence(proxy, key);
            std::thread::sleep(Duration::from_millis(350));
            action_summary = format!("Pressed key {key:?}");
        }
        "evaluate" => {
            if req.script.trim().is_empty() {
                return BridgeActionResponse {
                    ok: false,
                    error: "script is required for evaluate action".to_string(),
                    ..Default::default()
                };
            }
            let code_json = serde_json::to_string(&req.script).unwrap_or_else(|_| "\"\"".to_string());
            let wrapped = format!(
                r#"(() => {{
                    try {{
                        const out = (0, eval)({code_json});
                        if (out === undefined) return "undefined";
                        if (typeof out === "string") return out;
                        return JSON.stringify(out, null, 2);
                    }} catch (e) {{
                        return "JS Error: " + String(e);
                    }}
                }})()"#
            );
            if let Ok(raw) = proxy_eval_js(proxy, wrapped, 8000) {
                eval_output = serde_json::from_str::<String>(&raw).unwrap_or(raw);
            }
            action_summary = "Evaluated JavaScript in Sidebar Browser".to_string();
        }
        _ => {
            action_summary = "Captured live Sidebar Browser state and Set-of-Mark elements".to_string();
        }
    }

    // Ensure WebView2 surface is active for DOM bounding rects & PNG screenshot capture
    let (cap_tx, cap_rx) = mpsc::channel();
    let was_temporarily_shown = if proxy.send_event(UserEvent::EnsureCaptureReady { tx: cap_tx }).is_ok() {
        cap_rx.recv_timeout(Duration::from_secs(2)).unwrap_or(false)
    } else {
        false
    };
    if was_temporarily_shown {
        std::thread::sleep(Duration::from_millis(80));
    }

    let som_raw = proxy_eval_js(proxy, SOM_INDEXER_SCRIPT.to_string(), 6000).unwrap_or_default();
    let som_val: serde_json::Value = serde_json::from_str(&som_raw).unwrap_or_default();

    let title = som_val
        .get("title")
        .and_then(|v| v.as_str())
        .unwrap_or("")
        .to_string();
    let url = som_val
        .get("url")
        .and_then(|v| v.as_str())
        .unwrap_or("")
        .to_string();
    let page_text = som_val
        .get("page_text")
        .and_then(|v| v.as_str())
        .unwrap_or("")
        .to_string();
    let elements: Vec<InteractiveElement> = som_val
        .get("elements")
        .and_then(|v| serde_json::from_value(v.clone()).ok())
        .unwrap_or_default();

    let mut screenshot_png_base64 = String::new();
    if let Ok(ss_json) = proxy_cdp_call(
        proxy,
        "Page.captureScreenshot",
        serde_json::json!({ "format": "png" }),
        8000,
    ) {
        if let Ok(ss_val) = serde_json::from_str::<serde_json::Value>(&ss_json) {
            if let Some(b64) = ss_val.get("data").and_then(|v| v.as_str()) {
                screenshot_png_base64 = b64.to_string();
            }
        }
    }

    let _ = proxy_eval_js(
        proxy,
        "document.getElementById('__bu_som_container')?.remove();".to_string(),
        2000,
    );

    if was_temporarily_shown {
        let _ = proxy.send_event(UserEvent::RestoreHiddenAfterCapture);
    }

    BridgeActionResponse {
        ok: true,
        title,
        url,
        action_summary,
        elements,
        page_text,
        eval_output,
        screenshot_png_base64,
        error: String::new(),
    }
}

pub fn handle_bridge_client(
    mut stream: TcpStream,
    expected_token: &str,
    proxy: &EventLoopProxy<UserEvent>,
    info: &Arc<Mutex<SharedBrowserInfo>>,
    action_lock: &Arc<Mutex<()>>,
) {
    let _ = stream.set_read_timeout(Some(Duration::from_secs(10)));
    let _ = stream.set_write_timeout(Some(Duration::from_secs(15)));

    let Ok(cloned) = stream.try_clone() else {
        return;
    };
    let mut reader = BufReader::new(cloned);

    let mut req_line = String::new();
    if reader.read_line(&mut req_line).is_err() || req_line.is_empty() {
        return;
    }
    let parts: Vec<&str> = req_line.split_whitespace().collect();
    if parts.len() < 2 {
        return;
    }
    let method = parts[0];
    let path = parts[1];

    let mut content_length: usize = 0;
    let mut provided_token = String::new();

    loop {
        let mut line = String::new();
        if reader.read_line(&mut line).is_err() {
            return;
        }
        let trimmed = line.trim_end_matches(&['\r', '\n'][..]);
        if trimmed.is_empty() {
            break;
        }
        if let Some((k, v)) = trimmed.split_once(':') {
            let key_low = k.trim().to_ascii_lowercase();
            let val = v.trim();
            if key_low == "content-length" {
                content_length = val.parse::<usize>().unwrap_or(0);
            } else if key_low == "x-bridge-token" {
                provided_token = val.to_string();
            }
        }
    }

    if !expected_token.is_empty() && provided_token != expected_token {
        let body = r#"{"ok":false,"error":"unauthorized bridge token"}"#;
        let resp = format!(
            "HTTP/1.1 403 Forbidden\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{}",
            body.len(),
            body
        );
        let _ = stream.write_all(resp.as_bytes());
        return;
    }

    let mut body_buf = vec![0u8; content_length.min(4 * 1024 * 1024)];
    if content_length > 0 && reader.read_exact(&mut body_buf).is_err() {
        return;
    }

    if method == "GET" && path.starts_with("/health") {
        let snap = info.lock().map(|g| g.clone()).unwrap_or_default();
        let out = serde_json::json!({
            "ok": true,
            "url": snap.url,
            "title": snap.title,
            "loading": snap.loading,
        })
        .to_string();
        let resp = format!(
            "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{}",
            out.len(),
            out
        );
        let _ = stream.write_all(resp.as_bytes());
        return;
    }

    if method == "POST" && path.starts_with("/action") {
        let _guard = action_lock.lock();
        let req_obj: BridgeActionRequest = serde_json::from_slice(&body_buf).unwrap_or_default();
        let result = execute_bridge_action(proxy, req_obj);
        let out = serde_json::to_string(&result)
            .unwrap_or_else(|_| r#"{"ok":false,"error":"serialization failed"}"#.to_string());
        let resp = format!(
            "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{}",
            out.len(),
            out
        );
        let _ = stream.write_all(resp.as_bytes());
        return;
    }

    let not_found = r#"{"ok":false,"error":"not found"}"#;
    let resp = format!(
        "HTTP/1.1 404 Not Found\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{}",
        not_found.len(),
        not_found
    );
    let _ = stream.write_all(resp.as_bytes());
}

pub fn start_native_browser_bridge(
    daemon_addr: String,
    proxy: EventLoopProxy<UserEvent>,
    info: Arc<Mutex<SharedBrowserInfo>>,
) {
    let Ok(listener) = TcpListener::bind("127.0.0.1:0") else {
        return;
    };
    let Ok(local_addr) = listener.local_addr() else {
        return;
    };
    let bridge_url = format!("http://127.0.0.1:{}", local_addr.port());
    let nanos = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_nanos())
        .unwrap_or(0);
    let token = format!("unjess_wv2_{}_{:x}", std::process::id(), nanos);

    // Background heartbeat registration to unjessd
    let hb_daemon = daemon_addr.clone();
    let hb_url = bridge_url.clone();
    let hb_tok = token.clone();
    let hb_info = Arc::clone(&info);
    std::thread::spawn(move || {
        loop {
            post_bridge_heartbeat(&hb_daemon, &hb_url, &hb_tok, &hb_info);
            std::thread::sleep(Duration::from_secs(3));
        }
    });

    let action_lock = Arc::new(Mutex::new(()));
    std::thread::spawn(move || {
        for incoming in listener.incoming().flatten() {
            let tok = token.clone();
            let prx = proxy.clone();
            let inf = Arc::clone(&info);
            let lck = Arc::clone(&action_lock);
            std::thread::spawn(move || {
                handle_bridge_client(incoming, &tok, &prx, &inf, &lck);
            });
        }
    });
}
