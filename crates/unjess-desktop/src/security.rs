use std::fs::{self, OpenOptions};
use std::io::Write;
use std::path::{Path, PathBuf};
use std::time::{SystemTime, UNIX_EPOCH};

const MAX_LOG_BYTES: u64 = 2 * 1024 * 1024;

/// Strictly blocked executable, script, installer, shortcut, and macro-enabled extensions
/// for `open_external`. Lowercase, no leading dot.
const BLOCKED_EXTENSIONS: &[&str] = &[
    // Windows executables, installers, libraries, control panels
    "exe",
    "com",
    "scr",
    "pif",
    "dll",
    "sys",
    "drv",
    "ocx",
    "cpl",
    "vxd",
    "msi",
    "msp",
    "mst",
    "msc",
    "gadget",
    "application",
    "xbap",
    "xll",
    // Windows scripts, shells, HTML apps, shortcuts, registry
    "bat",
    "cmd",
    "ps1",
    "psm1",
    "psd1",
    "ps1xml",
    "pssc",
    "cdxml",
    "msh",
    "msh1",
    "msh2",
    "vbs",
    "vbe",
    "js",
    "jse",
    "wsf",
    "wsh",
    "wsc",
    "sct",
    "hta",
    "lnk",
    "url",
    "reg",
    "scf",
    "inf",
    "ins",
    "isp",
    "diagcab",
    "settingcontent-ms",
    "library-ms",
    "searchconnector-ms",
    "theme",
    "themepack",
    "website",
    "chm",
    "hlp",
    // JVM & cross-platform scripts / runtimes
    "jar",
    "jnlp",
    "sh",
    "bash",
    "zsh",
    "csh",
    "ksh",
    "fish",
    "command",
    "workflow",
    "py",
    "pyw",
    "pyc",
    "rb",
    "pl",
    "php",
    // macOS / Linux executables & packages
    "app",
    "dmg",
    "pkg",
    "deb",
    "rpm",
    "appimage",
    "elf",
    "run",
    "bin",
    // Disk images / mounts that trivially deliver payloads
    "iso",
    "img",
    "vhd",
    "vhdx",
    // Macro-enabled Office / Access files
    "xlsm",
    "xltm",
    "xlam",
    "docm",
    "dotm",
    "pptm",
    "potm",
    "ppam",
    "sldm",
    "ade",
    "adp",
    "mdb",
    "mde",
    "accde",
    "accdb",
];

/// Generate a 256-bit CSPRNG token encoded as 64 lowercase hex characters.
/// Fails closed if the OS CSPRNG is unavailable.
pub fn generate_bridge_token() -> Result<String, String> {
    let mut bytes = [0u8; 32];
    fill_os_random(&mut bytes)?;
    let mut hex = String::with_capacity(bytes.len() * 2);
    for b in bytes {
        use std::fmt::Write as _;
        let _ = write!(&mut hex, "{b:02x}");
    }
    Ok(hex)
}

#[cfg(windows)]
fn fill_os_random(buf: &mut [u8]) -> Result<(), String> {
    const BCRYPT_USE_SYSTEM_PREFERRED_RNG: u32 = 0x0000_0002;
    #[link(name = "bcrypt")]
    unsafe extern "system" {
        fn BCryptGenRandom(
            h_algorithm: *mut core::ffi::c_void,
            pb_buffer: *mut u8,
            cb_buffer: u32,
            dw_flags: u32,
        ) -> i32;
    }
    let len = u32::try_from(buf.len()).map_err(|_| "random buffer too large".to_string())?;
    let status = unsafe {
        BCryptGenRandom(
            core::ptr::null_mut(),
            buf.as_mut_ptr(),
            len,
            BCRYPT_USE_SYSTEM_PREFERRED_RNG,
        )
    };
    if status != 0 {
        return Err(format!("BCryptGenRandom failed with NTSTATUS 0x{status:08x}"));
    }
    Ok(())
}

#[cfg(not(windows))]
fn fill_os_random(buf: &mut [u8]) -> Result<(), String> {
    use std::io::Read;
    let mut f = fs::File::open("/dev/urandom")
        .map_err(|e| format!("failed to open /dev/urandom: {e}"))?;
    f.read_exact(buf)
        .map_err(|e| format!("failed to read /dev/urandom: {e}"))
}

/// Constant-time string comparison (no early exit on mismatching bytes).
pub fn constant_time_eq(a: &str, b: &str) -> bool {
    let ab = a.as_bytes();
    let bb = b.as_bytes();
    let max_len = ab.len().max(bb.len());
    let mut diff = ab.len() ^ bb.len();
    for i in 0..max_len {
        let x = ab.get(i).copied().unwrap_or(0);
        let y = bb.get(i).copied().unwrap_or(0);
        diff |= usize::from(x ^ y);
    }
    std::hint::black_box(diff) == 0
}

/// Strictly validates that `url_or_origin` has scheme `http://`, host `127.0.0.1` or
/// `localhost`, no userinfo/backslashes/control chars, and port matching `daemon_port`.
pub fn is_allowed_daemon_origin(url_or_origin: &str, daemon_port: u16) -> bool {
    let s = url_or_origin;
    if s.is_empty() || has_control_or_whitespace(s) {
        return false;
    }
    let Some((scheme, rest)) = s.split_once("://") else {
        return false;
    };
    if !scheme.eq_ignore_ascii_case("http") {
        return false;
    }
    let auth_end = rest
        .find(|c| matches!(c, '/' | '?' | '#'))
        .unwrap_or(rest.len());
    let authority = &rest[..auth_end];
    if authority.is_empty() || authority.contains('@') || authority.contains('\\') {
        return false;
    }
    let (host, port) = match authority.rsplit_once(':') {
        Some((h, p)) => {
            if p.is_empty() || !p.bytes().all(|b| b.is_ascii_digit()) {
                return false;
            }
            let Ok(parsed_port) = p.parse::<u16>() else {
                return false;
            };
            (h, Some(parsed_port))
        }
        None => (authority, None),
    };
    let host_ok = host.eq_ignore_ascii_case("127.0.0.1") || host.eq_ignore_ascii_case("localhost");
    if !host_ok {
        return false;
    }
    match port {
        Some(p) => p == daemon_port,
        None => daemon_port == 80,
    }
}

/// Validates that a URL uses strictly `http://` or `https://` with a non-empty authority
/// and no control characters, whitespace, or backslashes before the path.
pub fn validate_external_url(raw: &str) -> Result<String, String> {
    if raw.chars().any(|c| c.is_control()) {
        return Err("URL contains invalid control characters".to_string());
    }
    let trimmed = raw.trim();
    if trimmed.is_empty() {
        return Err("URL must not be empty".to_string());
    }
    if has_control_or_whitespace(trimmed) {
        return Err("URL contains invalid whitespace or control characters".to_string());
    }
    let Some((scheme, rest)) = trimmed.split_once("://") else {
        return Err("URL must include an http:// or https:// scheme".to_string());
    };
    if !scheme.eq_ignore_ascii_case("http") && !scheme.eq_ignore_ascii_case("https") {
        return Err(format!("Blocked URL scheme: {scheme}:"));
    }
    let auth_end = rest
        .find(|c| matches!(c, '/' | '?' | '#'))
        .unwrap_or(rest.len());
    let authority = &rest[..auth_end];
    if authority.is_empty() || authority.contains('\\') {
        return Err("URL is missing a valid host".to_string());
    }
    // Check host portion (after optional userinfo? Reject userinfo tricks too? Wait: strip for host check only)
    let host_port = authority.rsplit_once('@').map(|(_, hp)| hp).unwrap_or(authority);
    let host = if host_port.starts_with('[') {
        let Some(end) = host_port.find(']') else {
            return Err("Malformed IPv6 host in URL".to_string());
        };
        let after = &host_port[end + 1..];
        if !after.is_empty() && !after.starts_with(':') {
            return Err("Malformed IPv6 host/port in URL".to_string());
        }
        if let Some(p) = after.strip_prefix(':') {
            if p.is_empty() || p.parse::<u16>().is_err() {
                return Err("Invalid port in URL".to_string());
            }
        }
        &host_port[..=end]
    } else if let Some((h, p)) = host_port.rsplit_once(':') {
        if p.is_empty() || p.parse::<u16>().is_err() {
            return Err("Invalid port in URL".to_string());
        }
        h
    } else {
        host_port
    };
    if host.is_empty() {
        return Err("URL host must not be empty".to_string());
    }
    Ok(trimmed.to_string())
}

fn has_control_or_whitespace(s: &str) -> bool {
    s.chars().any(|c| c.is_control() || c.is_whitespace())
}

fn is_unc_like(s: &str) -> bool {
    let lower = s.to_ascii_lowercase();
    if lower.starts_with(r"\\?\unc\") || lower.starts_with(r"\\.\") {
        return true;
    }
    if s.starts_with("//") {
        return true;
    }
    if s.starts_with(r"\\") && !is_windows_verbatim_drive(s) {
        return true;
    }
    false
}

fn is_windows_verbatim_drive(s: &str) -> bool {
    let bytes = s.as_bytes();
    bytes.len() >= 7
        && bytes[0] == b'\\'
        && bytes[1] == b'\\'
        && bytes[2] == b'?'
        && bytes[3] == b'\\'
        && bytes[4].is_ascii_alphabetic()
        && bytes[5] == b':'
        && bytes[6] == b'\\'
}

/// Strips the Windows verbatim `\\?\` prefix for standard drive paths (`\\?\C:\...` -> `C:\...`).
pub fn strip_windows_verbatim_prefix(path: &Path) -> PathBuf {
    let s = path.to_string_lossy();
    if is_windows_verbatim_drive(&s) {
        PathBuf::from(&s[4..])
    } else {
        path.to_path_buf()
    }
}

fn has_windows_ads(s: &str) -> bool {
    // Allow drive letter colon at index 1 (e.g., C:\...) or verbatim \\?\C:\... at index 5.
    let start = if is_windows_verbatim_drive(s) {
        6
    } else if s.as_bytes().len() >= 2 && s.as_bytes()[0].is_ascii_alphabetic() && s.as_bytes()[1] == b':' {
        2
    } else {
        0
    };
    s[start..].contains(':')
}

fn is_windows_reserved_device_name(name: &str) -> bool {
    let base = name.split('.').next().unwrap_or(name).trim_end_matches(' ');
    let upper = base.to_ascii_uppercase();
    matches!(
        upper.as_str(),
        "CON" | "PRN" | "AUX" | "NUL"
            | "COM1" | "COM2" | "COM3" | "COM4" | "COM5" | "COM6" | "COM7" | "COM8" | "COM9"
            | "LPT1" | "LPT2" | "LPT3" | "LPT4" | "LPT5" | "LPT6" | "LPT7" | "LPT8" | "LPT9"
    )
}

/// Validates and canonicalizes an existing local filesystem path.
/// Rejects empty paths, control chars, UNC paths, Windows ADS streams, reserved device names,
/// and non-absolute paths.
pub fn validate_existing_path(raw: &str) -> Result<PathBuf, String> {
    let trimmed = raw.trim();
    if trimmed.is_empty() {
        return Err("Path must not be empty".to_string());
    }
    if trimmed.chars().any(|c| c.is_control()) {
        return Err("Path contains invalid control characters".to_string());
    }
    if is_unc_like(trimmed) {
        return Err("Network/UNC paths are not permitted".to_string());
    }
    #[cfg(windows)]
    {
        if has_windows_ads(trimmed) {
            return Err("Alternate data stream paths are not permitted".to_string());
        }
        if trimmed.contains('"') {
            return Err("Path contains invalid quote character".to_string());
        }
    }
    let path = Path::new(trimmed);
    if !path.is_absolute() {
        return Err("Path must be absolute".to_string());
    }
    for comp in path.components() {
        if let std::path::Component::Normal(os) = comp {
            if let Some(name) = os.to_str() {
                if is_windows_reserved_device_name(name) {
                    return Err(format!("Reserved device path rejected: {name}"));
                }
            }
        }
    }
    let canonical = fs::canonicalize(path)
        .map_err(|e| format!("Path does not exist or cannot be accessed: {e}"))?;
    let canon_str = canonical.to_string_lossy();
    if is_unc_like(&canon_str) {
        return Err("Resolved network/UNC path is not permitted".to_string());
    }
    let cleaned = strip_windows_verbatim_prefix(&canonical);
    #[cfg(windows)]
    {
        let cleaned_str = cleaned.to_string_lossy();
        if has_windows_ads(&cleaned_str) || cleaned_str.contains('"') {
            return Err("Resolved path contains disallowed characters".to_string());
        }
    }
    if !cleaned.exists() {
        return Err("Path does not exist".to_string());
    }
    Ok(cleaned)
}

/// Returns true if the path's extension (after stripping trailing dots/spaces) is on the
/// strict executable/script/shortcut/macro denylist.
pub fn is_blocked_executable_path(path: &Path) -> bool {
    let raw_str = path.to_string_lossy();
    if cfg!(windows) && has_windows_ads(&raw_str) {
        return true;
    }
    let Some(file_name) = path.file_name().and_then(|n| n.to_str()) else {
        return false;
    };
    let trimmed = file_name.trim_end_matches(|c| c == '.' || c == ' ');
    let Some((_, ext)) = trimmed.rsplit_once('.') else {
        return false;
    };
    let ext_low = ext.to_ascii_lowercase();
    if BLOCKED_EXTENSIONS.contains(&ext_low.as_str()) {
        return true;
    }
    // Also block compound suffixes like ".settingcontent-ms" or normal extensions with spaces.
    if BLOCKED_EXTENSIONS.iter().any(|b| b.eq_ignore_ascii_case(ext.trim())) {
        return true;
    }
    false
}

/// Checks whether a canonicalized path may be opened via the OS default handler.
pub fn check_open_external_allowed(path: &Path) -> Result<(), String> {
    if is_blocked_executable_path(path) {
        let ext = path
            .file_name()
            .and_then(|n| n.to_str())
            .map(|n| n.trim_end_matches(|c| c == '.' || c == ' '))
            .and_then(|n| n.rsplit_once('.').map(|(_, e)| format!(".{}", e.to_ascii_lowercase())))
            .unwrap_or_else(|| "executable".to_string());
        return Err(format!(
            "Opening {ext} files externally is blocked for security. Use Reveal in Explorer instead."
        ));
    }
    Ok(())
}

/// Opens the system file manager highlighting `raw_path`, using argument arrays without a shell.
pub fn reveal_in_explorer(raw_path: &str) -> Result<String, String> {
    let canonical = validate_existing_path(raw_path)?;
    let canon_str = canonical.to_string_lossy().to_string();

    #[cfg(windows)]
    {
        use std::os::windows::process::CommandExt;
        use std::process::Command;
        if canon_str.contains('"') || canon_str.chars().any(|c| c.is_control()) {
            return Err("Path contains invalid characters".to_string());
        }
        let explorer = std::env::var_os("SystemRoot")
            .map(|root| PathBuf::from(root).join("explorer.exe"))
            .filter(|p| p.is_file())
            .unwrap_or_else(|| PathBuf::from("explorer.exe"));
        Command::new(explorer)
            .raw_arg(format!("/select,\"{canon_str}\""))
            .spawn()
            .map_err(|e| format!("Failed to launch Explorer: {e}"))?;
    }

    #[cfg(target_os = "macos")]
    {
        use std::process::Command;
        Command::new("open")
            .arg("-R")
            .arg(&canonical)
            .spawn()
            .map_err(|e| format!("Failed to reveal in Finder: {e}"))?;
    }

    #[cfg(all(unix, not(target_os = "macos")))]
    {
        use std::process::Command;
        let target = if canonical.is_dir() {
            canonical.as_path()
        } else {
            canonical.parent().unwrap_or_else(|| canonical.as_path())
        };
        Command::new("xdg-open")
            .arg(target)
            .spawn()
            .map_err(|e| format!("Failed to open file manager: {e}"))?;
    }

    Ok(canon_str)
}

/// Opens a safe local document or media file with the OS default handler (no shell).
/// Strictly rejects executables, scripts, installers, shortcuts, and macro-enabled files.
pub fn open_external(raw_path: &str) -> Result<String, String> {
    let canonical = validate_existing_path(raw_path)?;
    check_open_external_allowed(&canonical)?;
    let canon_str = canonical.to_string_lossy().to_string();

    #[cfg(windows)]
    {
        shell_execute_open(&canon_str)?;
    }

    #[cfg(target_os = "macos")]
    {
        use std::process::Command;
        Command::new("open")
            .arg(&canonical)
            .spawn()
            .map_err(|e| format!("Failed to open file externally: {e}"))?;
    }

    #[cfg(all(unix, not(target_os = "macos")))]
    {
        use std::process::Command;
        Command::new("xdg-open")
            .arg(&canonical)
            .spawn()
            .map_err(|e| format!("Failed to open file externally: {e}"))?;
    }

    Ok(canon_str)
}

/// Opens an `http://` or `https://` URL in the OS default browser (no shell).
pub fn open_external_url(raw_url: &str) -> Result<String, String> {
    let validated = validate_external_url(raw_url)?;

    #[cfg(windows)]
    {
        shell_execute_open(&validated)?;
    }

    #[cfg(target_os = "macos")]
    {
        use std::process::Command;
        Command::new("open")
            .arg(&validated)
            .spawn()
            .map_err(|e| format!("Failed to open URL externally: {e}"))?;
    }

    #[cfg(all(unix, not(target_os = "macos")))]
    {
        use std::process::Command;
        Command::new("xdg-open")
            .arg(&validated)
            .spawn()
            .map_err(|e| format!("Failed to open URL externally: {e}"))?;
    }

    Ok(validated)
}

#[cfg(windows)]
fn shell_execute_open(target: &str) -> Result<(), String> {
    use std::ffi::OsStr;
    use std::os::windows::ffi::OsStrExt;

    #[link(name = "shell32")]
    unsafe extern "system" {
        fn ShellExecuteW(
            hwnd: *mut core::ffi::c_void,
            lp_operation: *const u16,
            lp_file: *const u16,
            lp_parameters: *const u16,
            lp_directory: *const u16,
            n_show_cmd: i32,
        ) -> isize;
    }

    const SW_SHOWNORMAL: i32 = 1;
    let to_wide = |s: &str| -> Vec<u16> {
        OsStr::new(s).encode_wide().chain(std::iter::once(0)).collect()
    };
    let op_w = to_wide("open");
    let target_w = to_wide(target);
    let rc = unsafe {
        ShellExecuteW(
            core::ptr::null_mut(),
            op_w.as_ptr(),
            target_w.as_ptr(),
            core::ptr::null(),
            core::ptr::null(),
            SW_SHOWNORMAL,
        )
    };
    if rc <= 32 {
        return Err(format!("ShellExecuteW failed with code {rc}"));
    }
    Ok(())
}

/// Returns the platform-appropriate desktop log file path:
/// - Windows: `%LOCALAPPDATA%\Unjess\unjess-desktop.log`
/// - Unix: `$XDG_STATE_HOME/unjess/unjess-desktop.log`, `$XDG_DATA_HOME/unjess/unjess-desktop.log`,
///   or `$HOME/.local/state/unjess/unjess-desktop.log`
pub fn desktop_log_path() -> PathBuf {
    #[cfg(windows)]
    {
        if let Some(local_appdata) = std::env::var_os("LOCALAPPDATA") {
            if !local_appdata.is_empty() {
                return PathBuf::from(local_appdata)
                    .join("Unjess")
                    .join("unjess-desktop.log");
            }
        }
        std::env::temp_dir().join("Unjess").join("unjess-desktop.log")
    }
    #[cfg(not(windows))]
    {
        if let Some(xdg_state) = std::env::var_os("XDG_STATE_HOME") {
            if !xdg_state.is_empty() {
                return PathBuf::from(xdg_state)
                    .join("unjess")
                    .join("unjess-desktop.log");
            }
        }
        if let Some(xdg_data) = std::env::var_os("XDG_DATA_HOME") {
            if !xdg_data.is_empty() {
                return PathBuf::from(xdg_data)
                    .join("unjess")
                    .join("unjess-desktop.log");
            }
        }
        if let Some(home) = std::env::var_os("HOME") {
            if !home.is_empty() {
                return PathBuf::from(home)
                    .join(".local")
                    .join("state")
                    .join("unjess")
                    .join("unjess-desktop.log");
            }
        }
        std::env::temp_dir().join("unjess").join("unjess-desktop.log")
    }
}

/// Appends a line to the desktop shell log with simple size-based rotation.
pub fn append_desktop_log(line: &str) {
    let path = desktop_log_path();
    if let Some(parent) = path.parent() {
        let _ = fs::create_dir_all(parent);
    }
    if let Ok(meta) = fs::metadata(&path) {
        if meta.len() >= MAX_LOG_BYTES {
            let rotated = path.with_extension("log.old");
            let _ = fs::remove_file(&rotated);
            let _ = fs::rename(&path, &rotated);
        }
    }
    let ts = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_secs())
        .unwrap_or(0);
    if let Ok(mut f) = OpenOptions::new().create(true).append(true).open(&path) {
        let _ = writeln!(f, "[{ts}] {line}");
    }
}

/// Computes a child-window-relative physical coordinate strictly outside the entire
/// virtual desktop bounding box so hidden captures never flash on any monitor.
pub fn compute_offscreen_position(
    virtual_x: i32,
    virtual_y: i32,
    virtual_w: i32,
    virtual_h: i32,
    win_x: i32,
    win_y: i32,
) -> (i32, i32) {
    let margin = 250;
    let abs_x = virtual_x.saturating_add(virtual_w.max(0)).saturating_add(margin);
    let abs_y = virtual_y.saturating_add(virtual_h.max(0)).saturating_add(margin);
    let rel_x = abs_x.saturating_sub(win_x).clamp(-30_000, 30_000);
    let rel_y = abs_y.saturating_sub(win_y).clamp(-30_000, 30_000);
    (rel_x, rel_y)
}

#[cfg(windows)]
pub fn virtual_screen_bounds() -> (i32, i32, i32, i32) {
    #[link(name = "user32")]
    unsafe extern "system" {
        fn GetSystemMetrics(n_index: i32) -> i32;
    }
    const SM_XVIRTUALSCREEN: i32 = 76;
    const SM_YVIRTUALSCREEN: i32 = 77;
    const SM_CXVIRTUALSCREEN: i32 = 78;
    const SM_CYVIRTUALSCREEN: i32 = 79;
    unsafe {
        let vx = GetSystemMetrics(SM_XVIRTUALSCREEN);
        let vy = GetSystemMetrics(SM_YVIRTUALSCREEN);
        let vw = GetSystemMetrics(SM_CXVIRTUALSCREEN);
        let vh = GetSystemMetrics(SM_CYVIRTUALSCREEN);
        (vx, vy, vw, vh)
    }
}

#[cfg(not(windows))]
pub fn virtual_screen_bounds() -> (i32, i32, i32, i32) {
    (0, 0, 16_000, 16_000)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn csprng_token_length_and_uniqueness() {
        let t1 = generate_bridge_token().expect("token 1");
        let t2 = generate_bridge_token().expect("token 2");
        assert_eq!(t1.len(), 64);
        assert_eq!(t2.len(), 64);
        assert!(t1.bytes().all(|b| b.is_ascii_hexdigit() && !b.is_ascii_uppercase()));
        assert!(t2.bytes().all(|b| b.is_ascii_hexdigit() && !b.is_ascii_uppercase()));
        assert_ne!(t1, t2);
        assert!(constant_time_eq(&t1, &t1));
        assert!(!constant_time_eq(&t1, &t2));
        assert!(!constant_time_eq(&t1, &t1[..32]));
        assert!(!constant_time_eq("", "a"));
    }

    #[test]
    fn daemon_origin_validation_is_strict() {
        assert!(is_allowed_daemon_origin("http://127.0.0.1:9757", 9757));
        assert!(is_allowed_daemon_origin("http://127.0.0.1:9757/desktop", 9757));
        assert!(is_allowed_daemon_origin("http://localhost:9757/desktop?tab=chat", 9757));
        assert!(is_allowed_daemon_origin("HTTP://LOCALHOST:9757/", 9757));

        assert!(!is_allowed_daemon_origin("", 9757));
        assert!(!is_allowed_daemon_origin("about:blank", 9757));
        assert!(!is_allowed_daemon_origin("https://127.0.0.1:9757/desktop", 9757));
        assert!(!is_allowed_daemon_origin("http://127.0.0.1:8080/desktop", 9757));
        assert!(!is_allowed_daemon_origin("http://127.0.0.1/desktop", 9757));
        assert!(!is_allowed_daemon_origin("http://127.0.0.1:9757.evil.com/", 9757));
        assert!(!is_allowed_daemon_origin("http://localhost.evil.com:9757/", 9757));
        assert!(!is_allowed_daemon_origin("http://user@127.0.0.1:9757/", 9757));
        assert!(!is_allowed_daemon_origin("http://127.0.0.1:9757\\@evil.com", 9757));
        assert!(!is_allowed_daemon_origin("http://evil.com:9757/", 9757));
        assert!(!is_allowed_daemon_origin("file:///C:/Windows/System32/cmd.exe", 9757));
        assert!(!is_allowed_daemon_origin("javascript:alert(1)", 9757));
        assert!(!is_allowed_daemon_origin("http://[::1]:9757/", 9757));
        assert!(!is_allowed_daemon_origin("http://127.0.0.1:9757\r\n", 9757));
    }

    #[test]
    fn external_url_scheme_validation() {
        assert_eq!(
            validate_external_url("https://example.com/path?a=1#h").unwrap(),
            "https://example.com/path?a=1#h"
        );
        assert_eq!(
            validate_external_url("http://127.0.0.1:3000/app").unwrap(),
            "http://127.0.0.1:3000/app"
        );
        assert!(validate_external_url("https://[::1]:8443/").is_ok());

        for bad in [
            "",
            "   ",
            "file:///C:/Windows/cmd.exe",
            "javascript:alert(1)",
            "vbscript:msgbox(1)",
            "data:text/html,<script>alert(1)</script>",
            "ms-msdt:/id PCWDiagnostic",
            "ftp://example.com/file",
            "mailto:user@example.com",
            "https://",
            "https:///nohost",
            "https://example.com/a b",
            "https://example.com\r\nX: y",
            "https://evil.com\\@ok.com",
            "https://:80/path",
            "https://example.com:99999/",
        ] {
            assert!(
                validate_external_url(bad).is_err(),
                "expected URL to be rejected: {bad:?}"
            );
        }
    }

    #[test]
    fn executable_denylist_blocks_dangerous_extensions() {
        let blocked = [
            "C:\\tmp\\evil.exe",
            "C:\\tmp\\EVIL.EXE",
            "C:\\tmp\\run.bat",
            "C:\\tmp\\run.cmd",
            "C:\\tmp\\script.ps1",
            "C:\\tmp\\mod.psm1",
            "C:\\tmp\\a.vbs",
            "C:\\tmp\\a.vbe",
            "C:\\tmp\\a.js",
            "C:\\tmp\\a.jse",
            "C:\\tmp\\a.wsf",
            "C:\\tmp\\a.wsh",
            "C:\\tmp\\setup.msi",
            "C:\\tmp\\patch.msp",
            "C:\\tmp\\x.scr",
            "C:\\tmp\\x.com",
            "C:\\tmp\\x.pif",
            "C:\\tmp\\x.hta",
            "C:\\tmp\\x.lnk",
            "C:\\tmp\\x.url",
            "C:\\tmp\\x.reg",
            "C:\\tmp\\x.dll",
            "C:\\tmp\\x.sys",
            "C:\\tmp\\x.cpl",
            "C:\\tmp\\x.jar",
            "C:\\tmp\\x.sh",
            "C:\\tmp\\x.py",
            "C:\\tmp\\x.docm",
            "C:\\tmp\\x.xlsm",
            "C:\\tmp\\x.iso",
            "C:\\tmp\\trick.exe.",
            "C:\\tmp\\trick.exe ",
            "C:\\tmp\\safe.mp4:evil.exe",
            "/Applications/Evil.app",
            "/tmp/install.dmg",
        ];
        for p in blocked {
            assert!(
                is_blocked_executable_path(Path::new(p)),
                "expected path to be blocked: {p}"
            );
            assert!(
                check_open_external_allowed(Path::new(p)).is_err(),
                "expected check_open_external_allowed error for: {p}"
            );
        }

        let allowed = [
            "F:\\renders\\intro.mov",
            "F:\\renders\\preview.mp4",
            "C:\\docs\\report.pdf",
            "C:\\docs\\notes.md",
            "C:\\docs\\readme.txt",
            "C:\\img\\shot.png",
            "C:\\img\\photo.jpg",
            "C:\\audio\\mix.wav",
            "C:\\audio\\track.mp3",
            "C:\\project\\scene.flotion",
            "C:\\project\\model.blend",
            "C:\\project\\archive.zip",
            "C:\\project\\data.json",
            "C:\\project\\index.html",
        ];
        for p in allowed {
            assert!(
                !is_blocked_executable_path(Path::new(p)),
                "expected path to be allowed: {p}"
            );
            assert!(
                check_open_external_allowed(Path::new(p)).is_ok(),
                "expected check_open_external_allowed ok for: {p}"
            );
        }
    }

    #[test]
    fn path_validation_rejects_unc_ads_reserved_and_relative() {
        assert!(validate_existing_path("").is_err());
        assert!(validate_existing_path("relative\\file.txt").is_err());
        assert!(validate_existing_path(r"\\server\share\file.txt").is_err());
        assert!(validate_existing_path(r"\\?\UNC\server\share\file.txt").is_err());
        assert!(validate_existing_path("//server/share/file.txt").is_err());
        assert!(validate_existing_path("C:\\dir\\nul.txt").is_err());
        assert!(validate_existing_path("C:\\dir\\CON").is_err());
        assert!(validate_existing_path("C:\\dir\\file.txt\0.png").is_err());
        #[cfg(windows)]
        {
            assert!(validate_existing_path("C:\\dir\\file.mp4:stream").is_err());
            assert!(validate_existing_path("C:\\dir\\\"bad\".txt").is_err());
        }
    }

    #[test]
    fn offscreen_position_avoids_left_monitor() {
        // Dual monitors: left monitor [-1920, 0) + primary [0, 1920)
        let (rx, ry) = compute_offscreen_position(-1920, 0, 3840, 1080, 100, 50);
        assert!(rx + 100 > 1920, "must lie strictly right of all monitors: {rx}");
        assert!(ry + 50 > 1080, "must lie strictly below all monitors: {ry}");
    }

    #[test]
    fn desktop_log_path_is_under_unjess_dir() {
        let p = desktop_log_path();
        assert_eq!(p.file_name().and_then(|n| n.to_str()), Some("unjess-desktop.log"));
        let parent_name = p
            .parent()
            .and_then(|d| d.file_name())
            .and_then(|n| n.to_str())
            .unwrap_or("");
        assert!(
            parent_name.eq_ignore_ascii_case("unjess"),
            "unexpected log parent dir: {parent_name:?} ({p:?})"
        );
    }

    #[test]
    fn verbatim_prefix_strip_handles_drive_and_unc() {
        assert_eq!(
            strip_windows_verbatim_prefix(Path::new(r"\\?\C:\Users\me\video.mov")),
            PathBuf::from(r"C:\Users\me\video.mov")
        );
        assert_eq!(
            strip_windows_verbatim_prefix(Path::new(r"\\?\UNC\server\share\a")),
            PathBuf::from(r"\\?\UNC\server\share\a")
        );
    }
}
