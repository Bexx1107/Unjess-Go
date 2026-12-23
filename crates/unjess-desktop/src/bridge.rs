use std::io::{BufRead, BufReader, Read, Write};
use std::net::{SocketAddr, TcpListener, TcpStream};
use std::sync::{Arc, Mutex, mpsc};
use std::time::{Duration, Instant};
use tao::event_loop::EventLoopProxy;

use crate::cdp::{dispatch_key_sequence, proxy_cdp_call, proxy_eval_js};
use crate::security::{append_desktop_log, constant_time_eq, generate_bridge_token};
use crate::types::{
    BridgeActionRequest, BridgeActionResponse, InteractiveElement, SharedBrowserInfo, UserEvent,
    SOM_INDEXER_SCRIPT,
};

const MAX_BRIDGE_BODY_BYTES: usize = 4 * 1024 * 1024;
const MAX_HEADER_LINE_BYTES: usize = 8 * 1024;
const MAX_HEADER_COUNT: usize = 64;
const BRIDGE_WORKERS: usize = 4;
const BRIDGE_QUEUE_CAP: usize = 16;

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
                if let Ok(state_raw) = proxy_eval_js(proxy, "document.readyState".to_string(), 1500)
                {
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
                let sel_json =
                    serde_json::to_string(&req.selector).unwrap_or_else(|_| "\"\"".to_string());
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
            if !parsed
                .get("found")
                .and_then(|v| v.as_bool())
                .unwrap_or(false)
            {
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
            let tag = parsed
                .get("tag")
                .and_then(|v| v.as_str())
                .unwrap_or("element");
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
                    format!(
                        r#"document.querySelector('[data-bu-idx="{}"]')?.click()"#,
                        req.index
                    )
                } else {
                    let sel_json =
                        serde_json::to_string(&req.selector).unwrap_or_else(|_| "\"\"".to_string());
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
                let sel_json =
                    serde_json::to_string(&req.selector).unwrap_or_else(|_| "\"\"".to_string());
                format!(r#"document.querySelector({sel_json})"#)
            };
            let text_json =
                serde_json::to_string(&req.text).unwrap_or_else(|_| "\"\"".to_string());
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
            if !parsed
                .get("found")
                .and_then(|v| v.as_bool())
                .unwrap_or(false)
            {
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
                // Track whether Enter triggers a form submit or navigation so we never double-submit.
                let arm_js = format!(
                    r#"(() => {{
                        const el = {target_expr};
                        const form = el && el.form ? el.form : null;
                        const state = {{ submitted: false, unloaded: false, href: location.href, form }};
                        if (form) {{
                            const onSubmit = () => {{ state.submitted = true; }};
                            form.addEventListener('submit', onSubmit, {{ capture: true, once: true }});
                            state.onSubmit = onSubmit;
                        }}
                        const onUnload = () => {{ state.unloaded = true; }};
                        window.addEventListener('beforeunload', onUnload, {{ once: true }});
                        state.onUnload = onUnload;
                        window.__bu_enter_state = state;
                    }})()"#
                );
                let _ = proxy_eval_js(proxy, arm_js, 2000);
                dispatch_key_sequence(proxy, "Enter");
                std::thread::sleep(Duration::from_millis(150));
                let fallback_submit_js = format!(
                    r#"(() => {{
                        const state = window.__bu_enter_state;
                        delete window.__bu_enter_state;
                        if (state) {{
                            if (state.form && state.onSubmit) {{
                                state.form.removeEventListener('submit', state.onSubmit, {{ capture: true }});
                            }}
                            if (state.onUnload) {{
                                window.removeEventListener('beforeunload', state.onUnload);
                            }}
                            if (state.submitted || state.unloaded || location.href !== state.href) {{
                                return 'already_submitted';
                            }}
                        }}
                        const el = {target_expr};
                        if (!el || !el.isConnected || !el.form) return 'no_form';
                        if (state && state.form && el.form !== state.form) return 'form_changed';
                        if (typeof el.form.requestSubmit === 'function') el.form.requestSubmit();
                        else el.form.submit();
                        return 'fallback_submitted';
                    }})()"#
                );
                let _ = proxy_eval_js(proxy, fallback_submit_js, 2500);
            }
            std::thread::sleep(Duration::from_millis(500));
            let enter_note = if req.press_enter {
                " (pressed Enter)"
            } else {
                ""
            };
            action_summary = if req.index > 0 {
                format!(
                    "Typed {:?} into element [{}] <{}>{}",
                    req.text, req.index, tag, enter_note
                )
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
            let code_json =
                serde_json::to_string(&req.script).unwrap_or_else(|_| "\"\"".to_string());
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
            action_summary =
                "Captured live Sidebar Browser state and Set-of-Mark elements".to_string();
        }
    }

    // First prepare layout bounds strictly off-screen while keeping the WebView hidden.
    let (cap_tx, cap_rx) = mpsc::channel();
    let resized_hidden = if proxy
        .send_event(UserEvent::EnsureCaptureReady {
            show: false,
            tx: cap_tx,
        })
        .is_ok()
    {
        cap_rx.recv_timeout(Duration::from_secs(2)).unwrap_or(false)
    } else {
        false
    };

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

    let mut screenshot_png_base64 = capture_cdp_screenshot(proxy);
    let mut was_temporarily_shown = false;
    if screenshot_png_base64.is_empty() {
        // Fallback: if WebView2 refused to composite while hidden, show at safe off-screen
        // coordinates strictly outside the virtual desktop bounds.
        let (show_tx, show_rx) = mpsc::channel();
        if proxy
            .send_event(UserEvent::EnsureCaptureReady {
                show: true,
                tx: show_tx,
            })
            .is_ok()
        {
            was_temporarily_shown = show_rx
                .recv_timeout(Duration::from_secs(2))
                .unwrap_or(false);
        }
        if was_temporarily_shown {
            std::thread::sleep(Duration::from_millis(80));
            screenshot_png_base64 = capture_cdp_screenshot(proxy);
        }
    }

    let _ = proxy_eval_js(
        proxy,
        "document.getElementById('__bu_som_container')?.remove();".to_string(),
        2000,
    );

    if resized_hidden || was_temporarily_shown {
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

fn capture_cdp_screenshot(proxy: &EventLoopProxy<UserEvent>) -> String {
    if let Ok(ss_json) = proxy_cdp_call(
        proxy,
        "Page.captureScreenshot",
        serde_json::json!({ "format": "png" }),
        8000,
    ) {
        if let Ok(ss_val) = serde_json::from_str::<serde_json::Value>(&ss_json) {
            if let Some(b64) = ss_val.get("data").and_then(|v| v.as_str()) {
                return b64.to_string();
            }
        }
    }
    String::new()
}

fn read_bounded_line(reader: &mut impl BufRead, max_bytes: usize) -> std::io::Result<Option<String>> {
    let mut buf = Vec::new();
    let read = reader
        .by_ref()
        .take((max_bytes as u64).saturating_add(1))
        .read_until(b'\n', &mut buf)?;
    if read == 0 {
        return Ok(None);
    }
    if buf.len() > max_bytes && buf.last() != Some(&b'\n') {
        return Err(std::io::Error::new(
            std::io::ErrorKind::InvalidData,
            "HTTP header line exceeds limit",
        ));
    }
    let line = String::from_utf8(buf).map_err(|_| {
        std::io::Error::new(std::io::ErrorKind::InvalidData, "non-UTF8 HTTP header")
    })?;
    Ok(Some(line))
}

fn is_loopback_host_header(host_header: &str) -> bool {
    let trimmed = host_header.trim();
    if trimmed.is_empty() || trimmed.contains('/') || trimmed.contains('@') || trimmed.contains('\\') {
        return false;
    }
    let host = if trimmed.starts_with('[') {
        let Some(end) = trimmed.find(']') else {
            return false;
        };
        let rest = &trimmed[end + 1..];
        if let Some(port) = rest.strip_prefix(':') {
            if port.is_empty() || port.parse::<u16>().is_err() {
                return false;
            }
        } else if !rest.is_empty() {
            return false;
        }
        &trimmed[..=end]
    } else if let Some((h, p)) = trimmed.rsplit_once(':') {
        if p.is_empty() || p.parse::<u16>().is_err() {
            return false;
        }
        h
    } else {
        trimmed
    };
    host.eq_ignore_ascii_case("127.0.0.1")
        || host.eq_ignore_ascii_case("localhost")
        || host == "[::1]"
}

struct ParsedBridgeRequest {
    method: String,
    path: String,
    body: Vec<u8>,
}

fn parse_and_validate_bridge_request(
    reader: &mut impl BufRead,
    expected_token: &str,
) -> Result<ParsedBridgeRequest, (&'static str, &'static str)> {
    let req_line = match read_bounded_line(reader, MAX_HEADER_LINE_BYTES) {
        Ok(Some(l)) => l,
        _ => return Err(("400 Bad Request", r#"{"ok":false,"error":"invalid request line"}"#)),
    };
    let parts: Vec<&str> = req_line.split_whitespace().collect();
    if parts.len() < 2 {
        return Err(("400 Bad Request", r#"{"ok":false,"error":"malformed request line"}"#));
    }
    let method = parts[0].to_string();
    let path = parts[1].to_string();

    let mut content_length: Option<usize> = None;
    let mut provided_token = String::new();
    let mut host_header: Option<String> = None;

    for _ in 0..MAX_HEADER_COUNT {
        let line = match read_bounded_line(reader, MAX_HEADER_LINE_BYTES) {
            Ok(Some(l)) => l,
            _ => return Err(("400 Bad Request", r#"{"ok":false,"error":"invalid headers"}"#)),
        };
        let trimmed = line.trim_end_matches(&['\r', '\n'][..]);
        if trimmed.is_empty() {
            break;
        }
        let Some((k, v)) = trimmed.split_once(':') else {
            return Err(("400 Bad Request", r#"{"ok":false,"error":"malformed header"}"#));
        };
        let key_low = k.trim().to_ascii_lowercase();
        let val = v.trim();
        if key_low == "content-length" {
            let parsed = val
                .parse::<usize>()
                .map_err(|_| ("400 Bad Request", r#"{"ok":false,"error":"invalid Content-Length"}"#))?;
            if let Some(existing) = content_length {
                if existing != parsed {
                    return Err(("400 Bad Request", r#"{"ok":false,"error":"conflicting Content-Length"}"#));
                }
            }
            content_length = Some(parsed);
        } else if key_low == "transfer-encoding" {
            return Err(("400 Bad Request", r#"{"ok":false,"error":"Transfer-Encoding not supported"}"#));
        } else if key_low == "x-bridge-token" {
            provided_token = val.to_string();
        } else if key_low == "host" {
            host_header = Some(val.to_string());
        }
        if key_low == "content-length" && content_length.unwrap_or(0) > MAX_BRIDGE_BODY_BYTES {
            return Err(("413 Payload Too Large", r#"{"ok":false,"error":"request body too large"}"#));
        }
    }

    if let Some(ref host) = host_header {
        if !is_loopback_host_header(host) {
            return Err(("403 Forbidden", r#"{"ok":false,"error":"forbidden Host header"}"#));
        }
    }

    // Fail closed if expected token is empty or does not match in constant time.
    if expected_token.is_empty() || !constant_time_eq(&provided_token, expected_token) {
        return Err(("403 Forbidden", r#"{"ok":false,"error":"unauthorized bridge token"}"#));
    }

    let len = content_length.unwrap_or(0);
    if len > MAX_BRIDGE_BODY_BYTES {
        return Err(("413 Payload Too Large", r#"{"ok":false,"error":"request body too large"}"#));
    }
    let mut body = vec![0u8; len];
    if len > 0 && reader.read_exact(&mut body).is_err() {
        return Err(("400 Bad Request", r#"{"ok":false,"error":"incomplete request body"}"#));
    }

    Ok(ParsedBridgeRequest { method, path, body })
}

fn write_json_response(stream: &mut TcpStream, status: &str, body: &str) {
    let resp = format!(
        "HTTP/1.1 {status}\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{}",
        body.len(),
        body
    );
    let _ = stream.write_all(resp.as_bytes());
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

    let req = match parse_and_validate_bridge_request(&mut reader, expected_token) {
        Ok(r) => r,
        Err((status, err_body)) => {
            write_json_response(&mut stream, status, err_body);
            return;
        }
    };

    if req.method == "GET" && req.path.starts_with("/health") {
        let snap = info.lock().map(|g| g.clone()).unwrap_or_default();
        let out = serde_json::json!({
            "ok": true,
            "url": snap.url,
            "title": snap.title,
            "loading": snap.loading,
        })
        .to_string();
        write_json_response(&mut stream, "200 OK", &out);
        return;
    }

    if req.method == "POST" && req.path.starts_with("/action") {
        let req_obj: BridgeActionRequest = match serde_json::from_slice(&req.body) {
            Ok(v) => v,
            Err(_) => {
                write_json_response(
                    &mut stream,
                    "400 Bad Request",
                    r#"{"ok":false,"error":"invalid JSON body"}"#,
                );
                return;
            }
        };
        let _guard = action_lock.lock();
        let result = execute_bridge_action(proxy, req_obj);
        let out = serde_json::to_string(&result)
            .unwrap_or_else(|_| r#"{"ok":false,"error":"serialization failed"}"#.to_string());
        write_json_response(&mut stream, "200 OK", &out);
        return;
    }

    write_json_response(
        &mut stream,
        "404 Not Found",
        r#"{"ok":false,"error":"not found"}"#,
    );
}

pub fn start_native_browser_bridge(
    daemon_addr: String,
    proxy: EventLoopProxy<UserEvent>,
    info: Arc<Mutex<SharedBrowserInfo>>,
) {
    let token = match generate_bridge_token() {
        Ok(t) => t,
        Err(e) => {
            append_desktop_log(&format!(
                "Refusing to start native browser bridge without CSPRNG token: {e}"
            ));
            return;
        }
    };

    let Ok(listener) = TcpListener::bind("127.0.0.1:0") else {
        return;
    };
    let Ok(local_addr) = listener.local_addr() else {
        return;
    };
    let bridge_url = format!("http://127.0.0.1:{}", local_addr.port());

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

    // Bounded worker pool prevents unbounded OS thread spawning under connection floods.
    let action_lock = Arc::new(Mutex::new(()));
    let (tx, rx) = mpsc::sync_channel::<TcpStream>(BRIDGE_QUEUE_CAP);
    let rx = Arc::new(Mutex::new(rx));
    for _ in 0..BRIDGE_WORKERS {
        let rx_w = Arc::clone(&rx);
        let tok_w = token.clone();
        let prx_w = proxy.clone();
        let inf_w = Arc::clone(&info);
        let lck_w = Arc::clone(&action_lock);
        std::thread::spawn(move || {
            loop {
                let next = {
                    let Ok(guard) = rx_w.lock() else {
                        break;
                    };
                    guard.recv()
                };
                match next {
                    Ok(stream) => handle_bridge_client(stream, &tok_w, &prx_w, &inf_w, &lck_w),
                    Err(_) => break,
                }
            }
        });
    }

    std::thread::spawn(move || {
        for incoming in listener.incoming().flatten() {
            if let Err(mpsc::TrySendError::Full(mut stream)) = tx.try_send(incoming) {
                let _ = stream.set_write_timeout(Some(Duration::from_millis(100)));
                write_json_response(
                    &mut stream,
                    "503 Service Unavailable",
                    r#"{"ok":false,"error":"bridge busy"}"#,
                );
            }
        }
    });
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::io::Cursor;

    #[test]
    fn bridge_request_rejects_bad_and_empty_tokens() {
        let raw = "GET /health HTTP/1.1\r\nHost: 127.0.0.1:54321\r\nX-Bridge-Token: wrong\r\n\r\n";
        let mut r = Cursor::new(raw.as_bytes());
        assert_eq!(
            parse_and_validate_bridge_request(&mut r, "expected").err(),
            Some(("403 Forbidden", r#"{"ok":false,"error":"unauthorized bridge token"}"#))
        );

        let raw_ok = "GET /health HTTP/1.1\r\nHost: 127.0.0.1:54321\r\n\r\n";
        let mut r2 = Cursor::new(raw_ok.as_bytes());
        assert_eq!(
            parse_and_validate_bridge_request(&mut r2, "").err(),
            Some(("403 Forbidden", r#"{"ok":false,"error":"unauthorized bridge token"}"#))
        );
    }

    #[test]
    fn bridge_request_rejects_oversized_body_with_413() {
        let oversized = MAX_BRIDGE_BODY_BYTES + 1;
        let raw = format!(
            "POST /action HTTP/1.1\r\nHost: 127.0.0.1:54321\r\nX-Bridge-Token: secret\r\nContent-Length: {oversized}\r\n\r\n"
        );
        let mut r = Cursor::new(raw.as_bytes());
        assert_eq!(
            parse_and_validate_bridge_request(&mut r, "secret").err(),
            Some(("413 Payload Too Large", r#"{"ok":false,"error":"request body too large"}"#))
        );
    }

    #[test]
    fn bridge_request_rejects_non_loopback_host() {
        let raw = "GET /health HTTP/1.1\r\nHost: evil.com:54321\r\nX-Bridge-Token: secret\r\n\r\n";
        let mut r = Cursor::new(raw.as_bytes());
        assert_eq!(
            parse_and_validate_bridge_request(&mut r, "secret").err(),
            Some(("403 Forbidden", r#"{"ok":false,"error":"forbidden Host header"}"#))
        );
        assert!(is_loopback_host_header("127.0.0.1:9757"));
        assert!(is_loopback_host_header("localhost"));
        assert!(is_loopback_host_header("[::1]:9757"));
        assert!(!is_loopback_host_header("127.0.0.1.evil.com:9757"));
    }

    #[test]
    fn bridge_request_accepts_valid_token_and_body() {
        let body = r#"{"action":"screenshot"}"#;
        let raw = format!(
            "POST /action HTTP/1.1\r\nHost: 127.0.0.1:54321\r\nX-Bridge-Token: secret\r\nContent-Length: {}\r\n\r\n{body}",
            body.len()
        );
        let mut r = Cursor::new(raw.as_bytes());
        let parsed = parse_and_validate_bridge_request(&mut r, "secret").expect("valid request");
        assert_eq!(parsed.method, "POST");
        assert_eq!(parsed.path, "/action");
        assert_eq!(parsed.body, body.as_bytes());
    }

    #[test]
    fn read_bounded_line_rejects_huge_header_line() {
        let data = vec![b'A'; 128];
        let mut r = Cursor::new(data);
        assert!(read_bounded_line(&mut r, 64).is_err());
    }
}
