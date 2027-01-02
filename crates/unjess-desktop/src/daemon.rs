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

pub struct DaemonHandle {
    child: Child,
    #[cfg(windows)]
    _job: Option<windows_job::JobObject>,
}

impl DaemonHandle {
    pub fn kill_and_wait(&mut self) {
        let _ = self.child.kill();
        let _ = self.child.wait();
    }
}

#[cfg(windows)]
mod windows_job {
    use std::ffi::c_void;
    use std::os::windows::io::AsRawHandle;
    use std::process::Child;

    #[repr(C)]
    #[derive(Default)]
    struct JobObjectBasicLimitInformation {
        per_process_user_time_limit: i64,
        per_job_user_time_limit: i64,
        limit_flags: u32,
        minimum_working_set_size: usize,
        maximum_working_set_size: usize,
        active_process_limit: u32,
        affinity: usize,
        priority_class: u32,
        scheduling_class: u32,
    }

    #[repr(C)]
    #[derive(Default)]
    struct IoCounters {
        read_operation_count: u64,
        write_operation_count: u64,
        other_operation_count: u64,
        read_transfer_count: u64,
        write_transfer_count: u64,
        other_transfer_count: u64,
    }

    #[repr(C)]
    #[derive(Default)]
    struct JobObjectExtendedLimitInformation {
        basic_limit_information: JobObjectBasicLimitInformation,
        io_info: IoCounters,
        process_memory_limit: usize,
        job_memory_limit: usize,
        peak_process_memory_used: usize,
        peak_job_memory_used: usize,
    }

    const JOB_OBJECT_EXTENDED_LIMIT_INFO_CLASS: i32 = 9;
    const JOB_OBJECT_LIMIT_BREAKAWAY_OK: u32 = 0x0000_0800;
    const JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE: u32 = 0x0000_2000;

    #[link(name = "kernel32")]
    unsafe extern "system" {
        fn CreateJobObjectW(lp_job_attributes: *mut c_void, lp_name: *const u16) -> *mut c_void;
        fn SetInformationJobObject(
            h_job: *mut c_void,
            job_object_info_class: i32,
            lp_job_object_info: *const c_void,
            cb_job_object_info_length: u32,
        ) -> i32;
        fn AssignProcessToJobObject(h_job: *mut c_void, h_process: *mut c_void) -> i32;
        fn CloseHandle(h_object: *mut c_void) -> i32;
    }

    pub struct JobObject(*mut c_void);

    // Win32 job handles can safely be dropped/moved across threads.
    unsafe impl Send for JobObject {}

    impl Drop for JobObject {
        fn drop(&mut self) {
            if !self.0.is_null() {
                unsafe {
                    let _ = CloseHandle(self.0);
                }
                self.0 = core::ptr::null_mut();
            }
        }
    }

    impl JobObject {
        pub fn new_kill_on_close() -> Result<Self, String> {
            let handle = unsafe { CreateJobObjectW(core::ptr::null_mut(), core::ptr::null()) };
            if handle.is_null() {
                return Err(format!(
                    "CreateJobObjectW failed: {}",
                    std::io::Error::last_os_error()
                ));
            }
            let job = Self(handle);
            let mut info = JobObjectExtendedLimitInformation::default();
            info.basic_limit_information.limit_flags =
                JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | JOB_OBJECT_LIMIT_BREAKAWAY_OK;
            let size = u32::try_from(core::mem::size_of::<JobObjectExtendedLimitInformation>())
                .map_err(|_| "job info struct too large".to_string())?;
            let ok = unsafe {
                SetInformationJobObject(
                    job.0,
                    JOB_OBJECT_EXTENDED_LIMIT_INFO_CLASS,
                    (&info as *const JobObjectExtendedLimitInformation).cast::<c_void>(),
                    size,
                )
            };
            if ok == 0 {
                return Err(format!(
                    "SetInformationJobObject failed: {}",
                    std::io::Error::last_os_error()
                ));
            }
            Ok(job)
        }

        pub fn assign_child(&self, child: &Child) -> Result<(), String> {
            let proc_handle = child.as_raw_handle() as *mut c_void;
            let ok = unsafe { AssignProcessToJobObject(self.0, proc_handle) };
            if ok == 0 {
                return Err(format!(
                    "AssignProcessToJobObject failed: {}",
                    std::io::Error::last_os_error()
                ));
            }
            Ok(())
        }
    }

    #[cfg(test)]
    mod tests {
        use super::*;

        #[test]
        fn job_object_struct_size_matches_win32() {
            #[cfg(target_pointer_width = "64")]
            {
                assert_eq!(core::mem::size_of::<JobObjectBasicLimitInformation>(), 64);
                assert_eq!(core::mem::size_of::<IoCounters>(), 48);
                assert_eq!(core::mem::size_of::<JobObjectExtendedLimitInformation>(), 144);
            }
            let job = JobObject::new_kill_on_close();
            assert!(job.is_ok(), "expected JobObject creation to succeed: {:?}", job.err());
        }
    }
}

pub fn try_spawn_server() -> Option<DaemonHandle> {
    let (binary, args) = resolve_daemon_command();
    let bin_path = PathBuf::from(&binary);
    let work_dir = find_workspace_root(&bin_path);

    let mut cmd = Command::new(&binary);
    cmd.args(&args);
    cmd.current_dir(work_dir);
    cmd.stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null());
    #[cfg(windows)]
    {
        use std::os::windows::process::CommandExt;
        const CREATE_NO_WINDOW: u32 = 0x0800_0000;
        cmd.creation_flags(CREATE_NO_WINDOW);
    }

    let child = match cmd.spawn() {
        Ok(c) => c,
        Err(e) => {
            crate::security::append_desktop_log(&format!("Failed to spawn daemon {binary:?}: {e}"));
            return None;
        }
    };

    #[cfg(windows)]
    let job = match windows_job::JobObject::new_kill_on_close() {
        Ok(j) => match j.assign_child(&child) {
            Ok(()) => Some(j),
            Err(e) => {
                crate::security::append_desktop_log(&format!(
                    "Warning: failed to assign daemon to kill-on-close Job Object: {e}"
                ));
                None
            }
        },
        Err(e) => {
            crate::security::append_desktop_log(&format!(
                "Warning: failed to create kill-on-close Job Object: {e}"
            ));
            None
        }
    };

    Some(DaemonHandle {
        child,
        #[cfg(windows)]
        _job: job,
    })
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
