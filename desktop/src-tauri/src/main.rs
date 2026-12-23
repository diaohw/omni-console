// Omni Console 桌面壳入口：启动引擎 sidecar 子进程并承载前端 UI。
// 引擎 sidecar 监听 127.0.0.1:18000，前端经 HTTP/WebSocket 直连。
//
// release 版按 GUI 程序启动，不再附带控制台窗口；debug（tauri dev）保留控制台，
// 方便看 sidecar 的 stdout / stderr。
#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

use tauri::Manager;
use tauri_plugin_shell::process::{CommandChild, CommandEvent};
use tauri_plugin_shell::ShellExt;

mod native_io;

struct SidecarState(CommandChild);

fn main() {
    tauri::Builder::default()
        .plugin(tauri_plugin_shell::init())
        .plugin(tauri_plugin_dialog::init())
        // 原生落盘：保存对话框 + 流式写文件的句柄表
        .manage(native_io::SinkRegistry::default())
        .invoke_handler(tauri::generate_handler![
            native_io::native_save_dialog,
            native_io::native_sink_open,
            native_io::native_sink_write,
            native_io::native_sink_close,
            native_io::native_sink_abort,
            native_io::native_reveal,
            native_io::native_io_ready,
        ])
        .setup(|app| {
            // 存储与部署参数交给引擎自己的 config.ini（%APPDATA%\omni-console\config.ini），
            // 桌面端只覆盖监听地址；sidecar 入口本身就是单机模式（standalone，免登录），
            // 端口固定 18000 供前端直连。
            let sidecar = app.shell().sidecar("omni-engine").expect("引擎 sidecar 未找到");
            let (mut rx, child) = sidecar
                .args(["--addr", "127.0.0.1:18000"])
                .spawn()
                .expect("引擎 sidecar 启动失败");

            // 保持子进程引用，避免被回收导致进程退出。
            app.manage(SidecarState(child));

            tauri::async_runtime::spawn(async move {
                while let Some(event) = rx.recv().await {
                    match event {
                        CommandEvent::Stdout(line) => {
                            print!("[sidecar] {}", String::from_utf8_lossy(&line));
                        }
                        CommandEvent::Stderr(line) => {
                            eprint!("[sidecar] {}", String::from_utf8_lossy(&line));
                        }
                        CommandEvent::Terminated(status) => {
                            eprintln!("[sidecar] 退出: {:?}", status.code);
                        }
                        _ => {}
                    }
                }
            });
            Ok(())
        })
        .run(tauri::generate_context!())
        .expect("Omni Console 桌面壳启动失败");
}
