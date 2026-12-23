use serde::{Deserialize, Serialize};
use std::sync::mpsc;

pub const SOM_INDEXER_SCRIPT: &str = r#"(() => {
    try {
        const old = document.getElementById('__bu_som_container');
        if (old) old.remove();

        const selectors = [
            'a[href]',
            'button',
            'input',
            'textarea',
            'select',
            'summary',
            '[role="button"]',
            '[role="link"]',
            '[role="checkbox"]',
            '[role="radio"]',
            '[role="tab"]',
            '[role="menuitem"]',
            '[onclick]',
            '[tabindex]:not([tabindex="-1"])'
        ].join(',');

        const candidates = Array.from(document.querySelectorAll(selectors));
        const vw = window.innerWidth || document.documentElement.clientWidth || 1024;
        const vh = window.innerHeight || document.documentElement.clientHeight || 768;

        const visibleItems = [];
        for (let i = 0; i < candidates.length; i++) {
            const el = candidates[i];
            if (el.id === '__bu_som_container' || (el.closest && el.closest('#__bu_som_container'))) continue;
            if (el.disabled || el.getAttribute('aria-hidden') === 'true') continue;

            const rect = el.getBoundingClientRect();
            if (rect.width < 5 || rect.height < 5) continue;
            if (rect.bottom <= 0 || rect.top >= vh * 1.5 || rect.right <= 0 || rect.left >= vw * 1.5) continue;

            const style = window.getComputedStyle(el);
            if (!style || style.visibility === 'hidden' || style.display === 'none' || style.opacity === '0') continue;

            visibleItems.push({ el: el, rect: rect });
        }

        visibleItems.sort((a, b) => {
            if (Math.abs(a.rect.top - b.rect.top) > 12) {
                return a.rect.top - b.rect.top;
            }
            return a.rect.left - b.rect.left;
        });

        const limited = visibleItems.slice(0, 75);

        const container = document.createElement('div');
        container.id = '__bu_som_container';
        container.setAttribute('style', 'position:fixed;inset:0;pointer-events:none;z-index:2147483647;overflow:hidden;');

        const elementsData = [];

        for (let j = 0; j < limited.length; j++) {
            const idx = j + 1;
            const item = limited[j];
            const el = item.el;
            const rect = item.rect;

            el.setAttribute('data-bu-idx', String(idx));

            const box = document.createElement('div');
            box.setAttribute('style', 'position:absolute;box-sizing:border-box;pointer-events:none;' +
                'left:' + Math.max(0, rect.left) + 'px;' +
                'top:' + Math.max(0, rect.top) + 'px;' +
                'width:' + Math.max(0, rect.width) + 'px;' +
                'height:' + Math.max(0, rect.height) + 'px;' +
                'border:2px dashed #e11d48;');

            const badge = document.createElement('span');
            badge.innerText = '[' + idx + ']';
            const bTop = Math.max(0, rect.top - 14);
            badge.setAttribute('style', 'position:absolute;pointer-events:none;z-index:2147483647;' +
                'left:' + Math.max(0, rect.left) + 'px;' +
                'top:' + bTop + 'px;' +
                'background:#e11d48;color:#ffffff;font-size:10px;font-family:monospace;font-weight:bold;' +
                'padding:0px 3px;border-radius:2px;line-height:14px;box-shadow:0 1px 2px rgba(0,0,0,0.6);');

            container.appendChild(box);
            container.appendChild(badge);

            const tag = el.tagName.toLowerCase();
            let text = '';
            if (tag === 'input' || tag === 'textarea') {
                text = el.value || el.placeholder || el.getAttribute('aria-label') || '';
            } else if (tag === 'select') {
                const opt = el.options && el.selectedIndex >= 0 ? el.options[el.selectedIndex] : null;
                text = opt ? opt.text : (el.getAttribute('aria-label') || '');
            } else {
                text = el.innerText || el.getAttribute('aria-label') || el.getAttribute('title') || el.value || '';
            }
            text = text.trim().replace(/[\r\n\t]+/g, ' ').replace(/\s{2,}/g, ' ');
            if (text.length > 80) {
                text = text.substring(0, 77) + '...';
            }

            elementsData.push({
                index: idx,
                tag: tag,
                type: el.getAttribute('type') || '',
                role: el.getAttribute('role') || '',
                text: text,
                href: el.getAttribute('href') || '',
                x: Math.round(rect.left + rect.width / 2),
                y: Math.round(rect.top + rect.height / 2),
                w: Math.round(rect.width),
                h: Math.round(rect.height)
            });
        }

        (document.body || document.documentElement).appendChild(container);

        let pageText = '';
        if (document.body) {
            pageText = document.body.innerText || '';
            pageText = pageText.trim().replace(/\r\n/g, '\n').replace(/\n{3,}/g, '\n\n');
            if (pageText.length > 4000) {
                pageText = pageText.substring(0, 4000) + '... [truncated]';
            }
        }

        return {
            title: document.title || '',
            url: window.location.href || '',
            page_text: pageText,
            elements: elementsData
        };
    } catch (e) {
        return {
            title: document.title || '',
            url: window.location.href || '',
            page_text: document.body ? document.body.innerText : '',
            elements: [],
            error: String(e)
        };
    }
})()"#;

#[derive(Default, Clone)]
pub struct SharedBrowserInfo {
    pub url: String,
    pub title: String,
    pub loading: bool,
}

#[derive(Deserialize)]
pub struct UiIpcMessage {
    #[serde(rename = "type")]
    pub msg_type: String,
    #[serde(default)]
    pub visible: bool,
    #[serde(default)]
    pub x: f64,
    #[serde(default)]
    pub y: f64,
    #[serde(default)]
    pub width: f64,
    #[serde(default)]
    pub height: f64,
    #[serde(default)]
    pub action: String,
    #[serde(default)]
    pub url: String,
    #[serde(default)]
    pub path: String,
    #[serde(default)]
    pub token: String,
    #[serde(default)]
    pub request_id: String,
}

#[derive(Deserialize, Default)]
pub struct BridgeActionRequest {
    #[serde(default)]
    pub action: String,
    #[serde(default)]
    pub url: String,
    #[serde(default)]
    pub index: i32,
    #[serde(default)]
    pub selector: String,
    #[serde(default)]
    pub text: String,
    #[serde(default)]
    pub press_enter: bool,
    #[serde(default)]
    pub direction: String,
    #[serde(default)]
    pub amount: i32,
    #[serde(default)]
    pub key: String,
    #[serde(default)]
    pub script: String,
}

#[derive(Serialize, Deserialize, Default, Clone)]
pub struct InteractiveElement {
    pub index: i32,
    pub tag: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub r#type: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub role: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub text: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub href: String,
    pub x: i32,
    pub y: i32,
    pub w: i32,
    pub h: i32,
}

#[derive(Serialize, Default)]
pub struct BridgeActionResponse {
    pub ok: bool,
    pub title: String,
    pub url: String,
    pub action_summary: String,
    pub elements: Vec<InteractiveElement>,
    pub page_text: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub eval_output: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub screenshot_png_base64: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub error: String,
}

pub enum UserEvent {
    UpdateBrowserBounds {
        visible: bool,
        x: f64,
        y: f64,
        width: f64,
        height: f64,
    },
    BrowserUiCommand {
        action: String,
        url: String,
    },
    BrowserPageEvent {
        url: Option<String>,
        title: Option<String>,
        loading: Option<bool>,
    },
    AgentNotifyPane {
        url: String,
        action: String,
    },
    EnsureCaptureReady {
        show: bool,
        tx: mpsc::Sender<bool>,
    },
    RestoreHiddenAfterCapture,
    NavigateUrl {
        url: String,
        tx: mpsc::Sender<Result<(), String>>,
    },
    NavHistory {
        op: String,
        tx: mpsc::Sender<Result<(), String>>,
    },
    EvalJs {
        script: String,
        tx: mpsc::Sender<Result<String, String>>,
    },
    CdpCall {
        method: String,
        params_json: String,
        tx: mpsc::Sender<Result<String, String>>,
    },
    WindowControl {
        action: String,
    },
    FileActionResult {
        request_id: String,
        action: String,
        ok: bool,
        path: String,
        error: String,
    },
    OpenExternalUrlSilent {
        url: String,
    },
}
