use std::net::{SocketAddr, TcpStream};
use std::path::{Path, PathBuf};
use std::process::{Child, Command, Stdio};
use std::time::Duration;

const DAEMON_BIN_NAME: &str = if cfg!(windows) { "unjessd.exe" } else { "unjessd" };

pub fn is_server_online(addr: &str) -> bool {
    if let Ok(socket) = addr.parse::<SocketAddr>() {
        TcpStream::connect_timeout(&socket, Duration::from_millis(50)).is_ok()
    } else {
        false
    }
}

pub fn resolve_daemon_command() -> (String, Vec<String>) {
    let mut port_args = vec!["--port".to_string(), "9757".to_string()];
    if let Ok(exe) = std::env::current_exe() {
        port_args.push("--parent-exe".to_string());
        port_args.push(exe.to_string_lossy().to_string());
    }

    if let Ok(exe) = std::env::current_exe() {
        if let Some(parent) = exe.parent() {
            let direct = parent.join(DAEMON_BIN_NAME);
            if direct.is_file() {
                return (direct.to_string_lossy().to_string(), port_args);
            }
            let daemon_sub = parent.join("daemon").join(DAEMON_BIN_NAME);
            if daemon_sub.is_file() {
                return (daemon_sub.to_string_lossy().to_string(), port_args);
            }
        }
    }

    if let Ok(exe) = std::env::current_exe() {
        let mut curr = exe.parent();
        while let Some(dir) = curr {
            let direct = dir.join(DAEMON_BIN_NAME);
            if direct.is_file() {
                return (direct.to_string_lossy().to_string(), port_args);
            }
            let daemon_sub = dir.join("daemon").join(DAEMON_BIN_NAME);
            if daemon_sub.is_file() {
                return (daemon_sub.to_string_lossy().to_string(), port_args);
            }
            curr = dir.parent();
        }
    }

    #[cfg(windows)]
    {
        if let Ok(local_appdata) = std::env::var("LOCALAPPDATA") {
            let app_daemon = PathBuf::from(&local_appdata)
                .join("Programs")
                .join("Unjess")
                .join("unjessd.exe");
            if app_daemon.is_file() {
                return (app_daemon.to_string_lossy().to_string(), port_args);
            }
            let old_daemon = PathBuf::from(&local_appdata)
                .join("Unjess")
                .join("unjessd.exe");
            if old_daemon.is_file() {
                return (old_daemon.to_string_lossy().to_string(), port_args);
            }
        }
    }
    #[cfg(not(windows))]
    {
        if let Ok(home) = std::env::var("HOME") {
            let bin_daemon = PathBuf::from(&home)
                .join(".unjess")
                .join("bin")
                .join("unjessd");
            if bin_daemon.is_file() {
                return (bin_daemon.to_string_lossy().to_string(), port_args);
            }
        }
    }

    if let Ok(cwd) = std::env::current_dir() {
        let direct = cwd.join(DAEMON_BIN_NAME);
        if direct.is_file() {
            return (direct.to_string_lossy().to_string(), port_args);
        }
        let daemon_sub = cwd.join("daemon").join(DAEMON_BIN_NAME);
        if daemon_sub.is_file() {
            return (daemon_sub.to_string_lossy().to_string(), port_args);
        }
    }

    (DAEMON_BIN_NAME.to_string(), port_args)
}

pub fn find_workspace_root(binary_path: &Path) -> PathBuf {
    if let Ok(exe) = std::env::current_exe() {
        let mut curr = exe.parent();
        while let Some(dir) = curr {
            if dir.join("daemon").join("internal").join("api").join("web").join("index.html").is_file() {
                return dir.to_path_buf();
            }
            curr = dir.parent();
        }
    }

    let abs_bin = if binary_path.is_absolute() {
        binary_path.to_path_buf()
    } else if let Ok(cwd) = std::env::current_dir() {
        cwd.join(binary_path)
    } else {
        binary_path.to_path_buf()
    };

    let mut curr = abs_bin.parent();
    while let Some(dir) = curr {
        if dir.join("daemon").join("internal").join("api").join("web").join("index.html").is_file() {
            return dir.to_path_buf();
        }
        curr = dir.parent();
    }

    if let Ok(cwd) = std::env::current_dir() {
        let mut curr = Some(cwd.as_path());
        while let Some(dir) = curr {
            if dir.join("daemon").join("internal").join("api").join("web").join("index.html").is_file() {
                return dir.to_path_buf();
            }
            curr = dir.parent();
        }
    }

    if let Ok(exe) = std::env::current_exe() {
        let mut curr = exe.parent();
        while let Some(dir) = curr {
            if dir.join(DAEMON_BIN_NAME).is_file() {
                return dir.to_path_buf();
            }
            curr = dir.parent();
        }
    }

    if let Some(parent) = abs_bin.parent() {
        if parent.file_name().and_then(|n| n.to_str()) == Some("daemon") {
            if let Some(grandparent) = parent.parent() {
                return grandparent.to_path_buf();
            }
        }
        return parent.to_path_buf();
    }

    std::env::current_dir().unwrap_or_else(|_| {
        std::env::current_exe()
            .ok()
            .and_then(|e| e.parent().map(|p| p.to_path_buf()))
            .unwrap_or_else(|| PathBuf::from("."))
    })
}

pub fn try_spawn_server() -> Option<Child> {
    let (binary, args) = resolve_daemon_command();
    let bin_path = PathBuf::from(&binary);
    let work_dir = find_workspace_root(&bin_path);

    let mut cmd = Command::new(&binary);
    cmd.args(&args);
    cmd.current_dir(work_dir);
    cmd.stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null());

    cmd.spawn().ok()
}

#[cfg(windows)]
pub fn show_windows_error_box(title: &str, message: &str) {
    use std::ffi::OsStr;
    use std::os::windows::ffi::OsStrExt;
    unsafe extern "system" {
        fn MessageBoxW(
            hwnd: *mut core::ffi::c_void,
            text: *const u16,
            caption: *const u16,
            u_type: u32,
        ) -> i32;
    }
    let to_wide = |s: &str| -> Vec<u16> {
        OsStr::new(s).encode_wide().chain(std::iter::once(0)).collect()
    };
    let text_w = to_wide(message);
    let title_w = to_wide(title);
    const MB_OK_ICONERROR: u32 = 0x0000_0010;
    unsafe {
        let _ = MessageBoxW(
            core::ptr::null_mut(),
            text_w.as_ptr(),
            title_w.as_ptr(),
            MB_OK_ICONERROR,
        );
    }
}
