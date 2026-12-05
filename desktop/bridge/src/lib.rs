//! NetRelay 客户端核心的 stdio JSON-RPC 桥。
//!
//! 负责启动 `netrelay-core --ipc stdio`、写入请求、按 id 关联响应，
//! 并把事件、stderr 与进程退出推送给界面层。本 crate 不依赖 Tauri。

#![forbid(unsafe_code)]

use std::collections::HashMap;
use std::fmt;
use std::io::{BufRead, BufReader, Write};
use std::path::PathBuf;
use std::process::{Child, ChildStdin, Command, ExitStatus, Stdio};
use std::sync::mpsc::{self, Receiver, RecvTimeoutError, Sender};
use std::sync::{Arc, Condvar, Mutex};
use std::thread;
use std::time::Duration;

use serde_json::{json, Value};

/// 进程退出状态；`Running` 表示尚未退出。
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
enum WaitState {
    Running,
    Exited { code: Option<i32> },
}

/// 桥接错误。
#[derive(Debug)]
pub enum Error {
    Io(std::io::Error),
    Json(serde_json::Error),
    /// 核心已退出或管道关闭。
    Closed,
    /// 服务端返回 JSON-RPC 错误。
    Rpc {
        code: i64,
        message: String,
    },
    /// 等待响应超时。
    Timeout,
    /// 收到无法识别的协议消息。
    Protocol(String),
}

impl fmt::Display for Error {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Error::Io(e) => write!(f, "io: {e}"),
            Error::Json(e) => write!(f, "json: {e}"),
            Error::Closed => write!(f, "core 已关闭"),
            Error::Rpc { code, message } => write!(f, "rpc {code}: {message}"),
            Error::Timeout => write!(f, "等待核心响应超时"),
            Error::Protocol(s) => write!(f, "协议错误: {s}"),
        }
    }
}

impl std::error::Error for Error {}

impl From<std::io::Error> for Error {
    fn from(value: std::io::Error) -> Self {
        Error::Io(value)
    }
}

impl From<serde_json::Error> for Error {
    fn from(value: serde_json::Error) -> Self {
        Error::Json(value)
    }
}

/// 核心推送的事件。
#[derive(Debug, Clone, PartialEq)]
pub enum Event {
    /// JSON-RPC 通知（`event.state`、`event.stats` 等）。
    Notification { method: String, params: Value },
    /// 核心 stderr 的一行日志。
    Stderr(String),
    /// stdout 已结束。
    Eof,
    /// 子进程退出。
    Exited { code: Option<i32> },
    /// 无法解析的 stdout 行。
    Invalid(String),
}

type Pending = Arc<Mutex<HashMap<u64, Sender<Result<Value, Error>>>>>;
type SharedChild = Arc<Mutex<Child>>;
type ExitSignal = Arc<(Mutex<WaitState>, Condvar)>;

/// 与一个核心进程的会话。
pub struct Bridge {
    child: SharedChild,
    stdin: Option<ChildStdin>,
    pending: Pending,
    next_id: u64,
    exit: ExitSignal,
}

impl Bridge {
    /// 启动核心进程；`program` 通常是 sidecar 二进制路径。
    ///
    /// 返回桥对象与事件接收端。事件接收端只应有一个消费者。
    pub fn spawn(
        program: impl Into<PathBuf>,
        args: &[&str],
    ) -> Result<(Self, Receiver<Event>), Error> {
        let program = program.into();
        let mut cmd = Command::new(&program);
        cmd.args(args)
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::piped());
        Self::spawn_command(cmd)
    }

    /// 使用自定义 `Command` 启动核心，便于测试或附加环境变量。
    pub fn spawn_command(mut cmd: Command) -> Result<(Self, Receiver<Event>), Error> {
        // 刚写入/复制的可执行文件可能短暂处于 ETXTBSY，重试几次再报错。
        let mut child = {
            let mut attempt = 0;
            loop {
                match cmd.spawn() {
                    Ok(child) => break child,
                    Err(e)
                        if e.kind() == std::io::ErrorKind::ExecutableFileBusy && attempt < 10 =>
                    {
                        attempt += 1;
                        thread::sleep(Duration::from_millis(20));
                    }
                    Err(e) => return Err(Error::Io(e)),
                }
            }
        };
        let stdin = child.stdin.take();
        let stdout = child
            .stdout
            .take()
            .ok_or_else(|| Error::Protocol("缺少 stdout".into()))?;
        let stderr = child
            .stderr
            .take()
            .ok_or_else(|| Error::Protocol("缺少 stderr".into()))?;

        let pending: Pending = Arc::new(Mutex::new(HashMap::new()));
        let exit: ExitSignal = Arc::new((Mutex::new(WaitState::Running), Condvar::new()));
        let child = Arc::new(Mutex::new(child));
        let (tx, rx) = mpsc::channel();

        spawn_stdout_reader(stdout, Arc::clone(&pending), tx.clone());
        spawn_stderr_reader(stderr, tx.clone());
        spawn_waiter(Arc::clone(&child), Arc::clone(&exit), tx);

        Ok((
            Self {
                child,
                stdin,
                pending,
                next_id: 1,
                exit,
            },
            rx,
        ))
    }

    /// 发送请求并等待同 id 响应。
    pub fn request(
        &mut self,
        method: &str,
        params: Option<Value>,
        timeout: Duration,
    ) -> Result<Value, Error> {
        let id = self.next_id;
        self.next_id += 1;

        let (tx, rx) = mpsc::channel();
        self.pending.lock().expect("pending 锁").insert(id, tx);

        let mut msg = json!({"jsonrpc": "2.0", "id": id, "method": method});
        if let Some(p) = params {
            msg["params"] = p;
        }
        if let Err(err) = self.write_line(&msg) {
            self.pending.lock().expect("pending 锁").remove(&id);
            return Err(err);
        }

        match rx.recv_timeout(timeout) {
            Ok(result) => result,
            Err(RecvTimeoutError::Timeout) => {
                self.pending.lock().expect("pending 锁").remove(&id);
                Err(Error::Timeout)
            }
            Err(RecvTimeoutError::Disconnected) => Err(Error::Closed),
        }
    }

    /// 发送通知（不需要响应）。
    pub fn notify(&mut self, method: &str, params: Option<Value>) -> Result<(), Error> {
        let mut msg = json!({"jsonrpc": "2.0", "method": method});
        if let Some(p) = params {
            msg["params"] = p;
        }
        self.write_line(&msg)
    }

    fn write_line(&mut self, msg: &Value) -> Result<(), Error> {
        let stdin = self.stdin.as_mut().ok_or(Error::Closed)?;
        let mut line = serde_json::to_vec(msg)?;
        line.push(b'\n');
        stdin.write_all(&line).map_err(|e| {
            if e.kind() == std::io::ErrorKind::BrokenPipe {
                Error::Closed
            } else {
                Error::Io(e)
            }
        })?;
        stdin.flush()?;
        Ok(())
    }

    /// 请求优雅退出；超时后强杀。返回退出码。
    pub fn shutdown(mut self, timeout: Duration) -> Result<Option<i32>, Error> {
        let _ = self.request("core.shutdown", None, Duration::from_secs(2));
        if let Some(code) = self.wait_exit(timeout)? {
            return Ok(code);
        }
        self.kill()?;
        // 强杀后短暂等待进程真正回收。
        let _ = self.wait_exit(Duration::from_secs(5))?;
        Ok(None)
    }

    /// 等待进程退出；超时返回 `None`。
    pub fn wait_exit(&mut self, timeout: Duration) -> Result<Option<Option<i32>>, Error> {
        let (lock, cvar) = &*self.exit;
        let guard = lock.lock().expect("exit 锁");
        let (guard, _) = cvar
            .wait_timeout_while(guard, timeout, |s| *s == WaitState::Running)
            .expect("exit 锁被污染");
        Ok(match *guard {
            WaitState::Running => None,
            WaitState::Exited { code } => Some(code),
        })
    }

    /// 立即终止子进程。
    pub fn kill(&mut self) -> Result<(), Error> {
        let mut child = self.child.lock().expect("child 锁");
        match child.kill() {
            Ok(()) => Ok(()),
            Err(e) if e.kind() == std::io::ErrorKind::InvalidInput => Ok(()),
            Err(e) => Err(Error::Io(e)),
        }
    }

    /// 子进程 PID。
    pub fn pid(&self) -> u32 {
        self.child.lock().expect("child 锁").id()
    }

    /// 进程是否仍在运行；会顺带更新退出状态。
    pub fn is_running(&self) -> bool {
        let mut child = self.child.lock().expect("child 锁");
        match child.try_wait() {
            Ok(None) => true,
            Ok(Some(status)) => {
                record_exit(&self.exit, status);
                false
            }
            Err(_) => false,
        }
    }
}

impl Drop for Bridge {
    fn drop(&mut self) {
        let mut child = self.child.lock().expect("child 锁");
        match child.try_wait() {
            Ok(None) => {
                let _ = child.kill();
                let _ = child.wait();
            }
            Ok(Some(status)) => record_exit(&self.exit, status),
            Err(_) => {}
        }
    }
}

fn record_exit(exit: &ExitSignal, status: ExitStatus) {
    let (lock, cvar) = &**exit;
    let mut guard = lock.lock().expect("exit 锁");
    if *guard == WaitState::Running {
        *guard = WaitState::Exited {
            code: status.code(),
        };
        cvar.notify_all();
    }
}

fn spawn_stdout_reader(
    stdout: impl std::io::Read + Send + 'static,
    pending: Pending,
    tx: Sender<Event>,
) {
    thread::spawn(move || {
        let reader = BufReader::new(stdout);
        for line in reader.lines() {
            let Ok(line) = line else { break };
            let text = line.trim();
            if text.is_empty() {
                continue;
            }
            let value: Value = match serde_json::from_str(text) {
                Ok(v) => v,
                Err(_) => {
                    let _ = tx.send(Event::Invalid(text.to_string()));
                    continue;
                }
            };
            if let Some(id) = value.get("id").and_then(Value::as_u64) {
                let sender = pending.lock().expect("pending 锁").remove(&id);
                if let Some(sender) = sender {
                    let result = match value.get("error") {
                        Some(err) if !err.is_null() => Err(Error::Rpc {
                            code: err.get("code").and_then(Value::as_i64).unwrap_or(-32000),
                            message: err
                                .get("message")
                                .and_then(Value::as_str)
                                .unwrap_or("未知错误")
                                .to_string(),
                        }),
                        _ => Ok(value.get("result").cloned().unwrap_or(Value::Null)),
                    };
                    let _ = sender.send(result);
                }
                continue;
            }
            if let Some(method) = value.get("method").and_then(Value::as_str) {
                let _ = tx.send(Event::Notification {
                    method: method.to_string(),
                    params: value.get("params").cloned().unwrap_or(Value::Null),
                });
                continue;
            }
            let _ = tx.send(Event::Invalid(text.to_string()));
        }
        let _ = tx.send(Event::Eof);
        let mut map = pending.lock().expect("pending 锁");
        for (_, sender) in map.drain() {
            let _ = sender.send(Err(Error::Closed));
        }
    });
}

fn spawn_stderr_reader(stderr: impl std::io::Read + Send + 'static, tx: Sender<Event>) {
    thread::spawn(move || {
        for line in BufReader::new(stderr).lines() {
            let Ok(line) = line else { break };
            if tx.send(Event::Stderr(line)).is_err() {
                break;
            }
        }
    });
}

fn spawn_waiter(child: SharedChild, exit: ExitSignal, tx: Sender<Event>) {
    thread::spawn(move || loop {
        let status = {
            let mut guard = child.lock().expect("child 锁");
            match guard.try_wait() {
                Ok(Some(status)) => Some(status),
                Ok(None) => None,
                Err(_) => {
                    let (lock, cvar) = &*exit;
                    let mut state = lock.lock().expect("exit 锁");
                    if *state == WaitState::Running {
                        *state = WaitState::Exited { code: None };
                        cvar.notify_all();
                    }
                    let _ = tx.send(Event::Exited { code: None });
                    return;
                }
            }
        };
        if let Some(status) = status {
            record_exit(&exit, status);
            let _ = tx.send(Event::Exited {
                code: status.code(),
            });
            return;
        }
        thread::sleep(Duration::from_millis(200));
    });
}
