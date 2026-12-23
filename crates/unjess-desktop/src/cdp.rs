use std::sync::mpsc;
use std::time::Duration;
use tao::event_loop::EventLoopProxy;
use wry::WebView;

#[cfg(windows)]
use wry::WebViewExtWindows;

use crate::types::UserEvent;

#[cfg(windows)]
pub fn call_webview2_cdp(
    webview: &WebView,
    method: &str,
    params_json: &str,
    tx: mpsc::Sender<Result<String, String>>,
) {
    use webview2_com::CallDevToolsProtocolMethodCompletedHandler;
    use windows_core::HSTRING;

    let core_wv = webview.webview();
    let method_h = HSTRING::from(method);
    let params_h = HSTRING::from(params_json);
    let tx_cb = tx.clone();
    let handler = CallDevToolsProtocolMethodCompletedHandler::create(Box::new(
        move |res, json_out| {
            match res {
                Ok(()) => {
                    let _ = tx_cb.send(Ok(json_out));
                }
                Err(e) => {
                    let _ = tx_cb.send(Err(e.to_string()));
                }
            }
            Ok(())
        },
    ));
    let call_res = unsafe { core_wv.CallDevToolsProtocolMethod(&method_h, &params_h, &handler) };
    if let Err(e) = call_res {
        let _ = tx.send(Err(e.to_string()));
    }
}

#[cfg(not(windows))]
pub fn call_webview2_cdp(
    _webview: &WebView,
    _method: &str,
    _params_json: &str,
    tx: mpsc::Sender<Result<String, String>>,
) {
    let _ = tx.send(Err("in-process CDP capture is Windows WebView2 specific".to_string()));
}

pub fn proxy_eval_js(
    proxy: &EventLoopProxy<UserEvent>,
    script: String,
    timeout_ms: u64,
) -> Result<String, String> {
    let (tx, rx) = mpsc::channel();
    proxy
        .send_event(UserEvent::EvalJs { script, tx })
        .map_err(|_| "Desktop window closed".to_string())?;
    rx.recv_timeout(Duration::from_millis(timeout_ms))
        .map_err(|_| "Timed out evaluating JavaScript in Sidebar Browser".to_string())?
}

pub fn proxy_cdp_call(
    proxy: &EventLoopProxy<UserEvent>,
    method: &str,
    params: serde_json::Value,
    timeout_ms: u64,
) -> Result<String, String> {
    let (tx, rx) = mpsc::channel();
    proxy
        .send_event(UserEvent::CdpCall {
            method: method.to_string(),
            params_json: params.to_string(),
            tx,
        })
        .map_err(|_| "Desktop window closed".to_string())?;
    rx.recv_timeout(Duration::from_millis(timeout_ms))
        .map_err(|_| format!("Timed out executing {method} in Sidebar Browser"))?
}

pub fn dispatch_key_sequence(proxy: &EventLoopProxy<UserEvent>, raw_key: &str) {
    let k = raw_key.trim();
    let (key, code, vkey, text) = match k.to_lowercase().as_str() {
        "" | "enter" | "return" => ("Enter", "Enter", 13, "\r"),
        "escape" | "esc" => ("Escape", "Escape", 27, ""),
        "tab" => ("Tab", "Tab", 9, ""),
        "backspace" => ("Backspace", "Backspace", 8, ""),
        "arrowdown" | "down" => ("ArrowDown", "ArrowDown", 40, ""),
        "arrowup" | "up" => ("ArrowUp", "ArrowUp", 38, ""),
        "arrowleft" | "left" => ("ArrowLeft", "ArrowLeft", 37, ""),
        "arrowright" | "right" => ("ArrowRight", "ArrowRight", 39, ""),
        "space" => (" ", "Space", 32, " "),
        _ => (k, k, 0, if k.len() == 1 { k } else { "" }),
    };

    let mut down = serde_json::json!({
        "type": "rawKeyDown",
        "key": key,
        "code": code,
        "windowsVirtualKeyCode": vkey,
    });
    if !text.is_empty() {
        down["text"] = serde_json::Value::String(text.to_string());
        down["unmodifiedText"] = serde_json::Value::String(text.to_string());
    }
    let down_ok = proxy_cdp_call(proxy, "Input.dispatchKeyEvent", down, 2500).is_ok();

    let mut up = serde_json::json!({
        "type": "keyUp",
        "key": key,
        "code": code,
        "windowsVirtualKeyCode": vkey,
    });
    if !text.is_empty() {
        up["text"] = serde_json::Value::String(text.to_string());
        up["unmodifiedText"] = serde_json::Value::String(text.to_string());
    }
    let up_ok = proxy_cdp_call(proxy, "Input.dispatchKeyEvent", up, 2500).is_ok();

    // Only synthesize JS keyboard events if CDP dispatch failed; otherwise firing both
    // triggers duplicate keydown handlers (e.g., double Enter form submissions).
    if !(down_ok && up_ok) {
        let key_json = serde_json::to_string(key).unwrap_or_else(|_| "\"Enter\"".to_string());
        let code_json = serde_json::to_string(code).unwrap_or_else(|_| "\"Enter\"".to_string());
        let js = format!(
            r#"(() => {{
                const target = document.activeElement || document.body;
                if (!target) return;
                target.dispatchEvent(new KeyboardEvent('keydown', {{ key: {key_json}, code: {code_json}, keyCode: {vkey}, which: {vkey}, bubbles: true }}));
                target.dispatchEvent(new KeyboardEvent('keyup', {{ key: {key_json}, code: {code_json}, keyCode: {vkey}, which: {vkey}, bubbles: true }}));
            }})()"#
        );
        let _ = proxy_eval_js(proxy, js, 2500);
    }
}
