// 原生落盘（Tauri 端）：给「导出」提供和浏览器 File System Access API 等价的能力。
//
// WebView2 没有 showSaveFilePicker，桌面端的导出只能退回「整份读进内存再下载」，
// GB 级转储会直接把窗口拖死。这里补齐两条路径：
//
//  1. native_save_dialog —— 调系统原生保存对话框，拿到用户选定的路径；
//  2. native_sink_*      —— 打开 / 追加 / 收尾 / 放弃 一个本地文件，
//     前端边收边写，WebView 内存不随文件体积增长。
//
// 大文件（库级转储）另有更省事的走法：引擎侧 savePath 直接写盘，本模块只负责选路径。

use std::collections::HashMap;
use std::fs::File;
use std::io::{BufWriter, Write};
use std::path::PathBuf;
use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::Mutex;

use base64::engine::general_purpose::STANDARD as B64;
use base64::Engine as _;
use tauri::{AppHandle, Manager, State};
use tauri_plugin_dialog::DialogExt;

/// 正在写入的目标文件。
struct Sink {
    writer: BufWriter<File>,
    path: PathBuf,
    bytes: u64,
}

/// 所有打开中的落盘目标；句柄由前端持有，写完必须 close 或 abort。
#[derive(Default)]
pub struct SinkRegistry {
    next: AtomicU64,
    sinks: Mutex<HashMap<u64, Sink>>,
}

impl SinkRegistry {
    fn insert(&self, sink: Sink) -> u64 {
        let id = self.next.fetch_add(1, Ordering::Relaxed) + 1;
        if let Ok(mut map) = self.sinks.lock() {
            map.insert(id, sink);
        }
        id
    }

    fn take(&self, handle: u64) -> Option<Sink> {
        self.sinks.lock().ok()?.remove(&handle)
    }
}

/// 打开目标文件（覆盖写），父目录不存在时自动创建。
fn create_sink(path: &str) -> Result<Sink, String> {
    let target = PathBuf::from(path);
    if let Some(dir) = target.parent() {
        if !dir.as_os_str().is_empty() {
            std::fs::create_dir_all(dir).map_err(|e| format!("创建目录失败：{e}"))?;
        }
    }
    let file = File::create(&target).map_err(|e| format!("无法写入 {path}：{e}"))?;
    Ok(Sink {
        writer: BufWriter::with_capacity(256 * 1024, file),
        path: target,
        bytes: 0,
    })
}

/// 追加一段 base64 编码的数据，返回累计字节数。
fn append_chunk(sink: &mut Sink, data: &str) -> Result<u64, String> {
    let chunk = B64.decode(data.as_bytes()).map_err(|e| format!("数据解码失败：{e}"))?;
    sink.writer.write_all(&chunk).map_err(|e| format!("写入失败：{e}"))?;
    sink.bytes += chunk.len() as u64;
    Ok(sink.bytes)
}

/// 刷盘并关闭；失败时删掉半截文件，避免用户看到一份看似完整的残档。
fn finish_sink(sink: Sink) -> Result<u64, String> {
    let Sink { mut writer, path, bytes } = sink;
    if let Err(e) = writer.flush() {
        drop(writer);
        let _ = std::fs::remove_file(&path);
        return Err(format!("刷盘失败：{e}"));
    }
    let file = match writer.into_inner() {
        Ok(f) => f,
        Err(e) => {
            let _ = std::fs::remove_file(&path);
            return Err(format!("收尾失败：{}", e.error()));
        }
    };
    if let Err(e) = file.sync_all() {
        let _ = std::fs::remove_file(&path);
        return Err(format!("刷盘失败：{e}"));
    }
    Ok(bytes)
}

/// 系统保存对话框。返回用户选定的绝对路径；取消返回 None。///
/// 走 spawn_blocking：对话框是阻塞调用，不能占着命令线程，也不能在主线程上等。
#[tauri::command]
pub async fn native_save_dialog(
    app: AppHandle,
    suggested_name: Option<String>,
    filter_name: Option<String>,
    extensions: Option<Vec<String>>,
) -> Result<Option<String>, String> {
    let picked = tauri::async_runtime::spawn_blocking(move || {
        let mut builder = app.dialog().file();
        if let Some(name) = suggested_name.filter(|s| !s.is_empty()) {
            builder = builder.set_file_name(name);
        }
        let exts = extensions.filter(|v| !v.is_empty()).unwrap_or_else(|| vec!["sql".into()]);
        let clean: Vec<String> = exts
            .iter()
            .map(|s| s.trim_start_matches('.').to_string())
            .collect();
        let refs: Vec<&str> = clean.iter().map(|s| s.as_str()).collect();
        let label = filter_name.unwrap_or_else(|| "导出文件".into());
        builder.add_filter(label, &refs).blocking_save_file()
    })
    .await
    .map_err(|e| format!("保存对话框异常：{e}"))?;

    Ok(picked
        .and_then(|p| p.into_path().ok())
        .map(|p| p.to_string_lossy().to_string()))
}

/// 打开一个落盘目标（同路径已存在则截断），返回句柄。
#[tauri::command]
pub fn native_sink_open(state: State<'_, SinkRegistry>, path: String) -> Result<u64, String> {
    if path.trim().is_empty() {
        return Err("保存路径为空".into());
    }
    Ok(state.insert(create_sink(&path)?))
}

/// 追加一段（base64 编码的）字节，返回累计写入字节数。
#[tauri::command]
pub fn native_sink_write(
    state: State<'_, SinkRegistry>,
    handle: u64,
    data: String,
) -> Result<u64, String> {
    let mut map = state.sinks.lock().map_err(|_| "落盘状态被占用".to_string())?;
    let sink = map.get_mut(&handle).ok_or_else(|| "保存句柄已失效".to_string())?;
    append_chunk(sink, &data)
}

/// 收尾：刷盘、关闭，返回最终字节数。
#[tauri::command]
pub fn native_sink_close(state: State<'_, SinkRegistry>, handle: u64) -> Result<u64, String> {
    let sink = state.take(handle).ok_or_else(|| "保存句柄已失效".to_string())?;
    finish_sink(sink)
}

/// 放弃写入：可以顺手删掉半截文件。
#[tauri::command]
pub fn native_sink_abort(state: State<'_, SinkRegistry>, handle: u64, remove: bool) -> Result<(), String> {
    if let Some(sink) = state.take(handle) {
        let Sink { writer, path, .. } = sink;
        drop(writer);
        if remove {
            let _ = std::fs::remove_file(path);
        }
    }
    Ok(())
}

/// 在文件管理器里定位刚导出的文件（REVEAL）。
#[tauri::command]
pub fn native_reveal(path: String) -> Result<(), String> {
    let target = PathBuf::from(&path);
    if !target.exists() {
        return Err("文件不存在".into());
    }
    #[cfg(target_os = "windows")]
    {
        std::process::Command::new("explorer")
            .arg("/select,")
            .arg(&target)
            .spawn()
            .map_err(|e| format!("打开资源管理器失败：{e}"))?;
    }
    #[cfg(target_os = "macos")]
    {
        std::process::Command::new("open")
            .arg("-R")
            .arg(&target)
            .spawn()
            .map_err(|e| format!("打开访达失败：{e}"))?;
    }
    #[cfg(all(unix, not(target_os = "macos")))]
    {
        let dir = target.parent().unwrap_or(&target).to_path_buf();
        std::process::Command::new("xdg-open")
            .arg(dir)
            .spawn()
            .map_err(|e| format!("打开文件管理器失败：{e}"))?;
    }
    Ok(())
}

/// 桌面端是否已启用原生落盘（命令注册成功时恒为 true，供前端自检用）。
#[tauri::command]
pub fn native_io_ready(app: AppHandle) -> bool {
    app.try_state::<SinkRegistry>().is_some()
}

#[cfg(test)]
mod tests {
    use super::*;

    /// 前端真实链路：分片 → base64 → native_sink_write × n → native_sink_close。
    #[test]
    fn sink_writes_exact_bytes_in_chunks() {
        let dir = std::env::temp_dir().join("omni_native_io_test");
        let _ = std::fs::remove_dir_all(&dir);
        let path = dir.join("nested").join("dump.sql");
        let mut sink = create_sink(path.to_str().unwrap()).unwrap();

        let payload: Vec<u8> = (0..200_000u32).map(|i| (i % 251) as u8).collect();
        let mut written = 0u64;
        for chunk in payload.chunks(0x4000) {
            written = append_chunk(&mut sink, &B64.encode(chunk)).unwrap();
        }
        assert_eq!(written, payload.len() as u64);
        assert_eq!(finish_sink(sink).unwrap(), payload.len() as u64);
        // 写完立即能读到全部内容（刷盘生效）
        assert_eq!(std::fs::read(&path).unwrap(), payload);
        let _ = std::fs::remove_dir_all(&dir);
    }

    /// 覆盖写：第二次导出同名文件不会残留上一份的尾巴。
    #[test]
    fn reopen_truncates() {
        let dir = std::env::temp_dir().join("omni_native_io_test_trunc");
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(&dir).unwrap();
        let path = dir.join("a.sql");
        let p = path.to_str().unwrap();

        let mut s1 = create_sink(p).unwrap();
        append_chunk(&mut s1, &B64.encode(b"first-version-long-content")).unwrap();
        finish_sink(s1).unwrap();

        let mut s2 = create_sink(p).unwrap();
        append_chunk(&mut s2, &B64.encode(b"short")).unwrap();
        finish_sink(s2).unwrap();

        assert_eq!(std::fs::read(&path).unwrap(), b"short");
        let _ = std::fs::remove_dir_all(&dir);
    }
}
