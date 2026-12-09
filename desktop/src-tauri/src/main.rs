// Omni Console 桌面壳入口：启动引擎 sidecar 子进程并承载前端 UI。
// 引擎 sidecar 监听 127.0.0.1:18000，前端经 HTTP/WebSocket 直连。
use tauri::Manager;
use tauri_plugin_shell::process::{CommandChild, CommandEvent};
use tauri_plugin_shell::ShellExt;

struct SidecarState(CommandChild);

fn main() {
    tauri::Builder::default()
        .plugin(tauri_plugin_shell::init())
        .setup(|app| {
            let data_dir = app.path().app_data_dir().expect("无法获取应用数据目录");
            let db_path = data_dir.join("omni-console.db");
            let db_arg = db_path.to_string_lossy().to_string();

            let sidecar = app.shell().sidecar("omni-engine").expect("引擎 sidecar 未找到");
            let (mut rx, child) = sidecar
                .args(["--addr", "127.0.0.1:18000", "--db", &db_arg])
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
