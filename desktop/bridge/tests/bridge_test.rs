//! 使用 POSIX shell 模拟核心进程，验证请求关联、事件、错误与退出。

#![cfg(unix)]

use std::fs;
use std::os::unix::fs::PermissionsExt;
use std::path::PathBuf;
use std::sync::mpsc::Receiver;
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

use netrelay_bridge::{Bridge, Error, Event};
use serde_json::json;

fn mock_core(body: &str) -> PathBuf {
    let unique = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap()
        .as_nanos();
    let path =
        std::env::temp_dir().join(format!("netrelay-mock-{}-{unique}.sh", std::process::id()));
    fs::write(&path, body).unwrap();
    let mut perms = fs::metadata(&path).unwrap().permissions();
    perms.set_mode(0o755);
    fs::set_permissions(&path, perms).unwrap();
    path
}

fn blocking_mock() -> PathBuf {
    mock_core(
        r#"#!/bin/sh
printf '%s\n' '{"jsonrpc":"2.0","method":"event.state","params":{"online":true}}'
printf '%s\n' 'stderr-line' >&2
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9][0-9]*\).*/\1/p')
  case "$line" in
    *core.shutdown*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"ok":true}}\n' "$id"
      exit 0
      ;;
    *fail*)
      printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32000,"message":"boom"}}\n' "$id"
      ;;
    *hang*)
      ;;
    *)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"id":%s}}\n' "$id" "$id"
      ;;
  esac
done
"#,
    )
}

fn recv_matching<F>(rx: &Receiver<Event>, timeout: Duration, pred: F) -> Event
where
    F: Fn(&Event) -> bool,
{
    let deadline = Instant::now() + timeout;
    loop {
        let left = deadline.saturating_duration_since(Instant::now());
        if left.is_zero() {
            panic!("等待事件超时");
        }
        match rx.recv_timeout(left) {
            Ok(ev) if pred(&ev) => return ev,
            Ok(_) => {}
            Err(e) => panic!("等待事件失败: {e}"),
        }
    }
}

#[test]
fn requests_events_and_shutdown() {
    let script = blocking_mock();
    let (mut bridge, rx) = Bridge::spawn(&script, &[]).unwrap();

    // stdout 与 stderr 由不同线程写入，事件顺序不保证；一次循环里同时收集。
    let mut saw_state = false;
    let mut saw_stderr = false;
    let deadline = Instant::now() + Duration::from_secs(5);
    while !(saw_state && saw_stderr) {
        let left = deadline.saturating_duration_since(Instant::now());
        assert!(!left.is_zero(), "等待启动事件超时");
        match rx.recv_timeout(left).expect("等待启动事件失败") {
            Event::Notification { method, params } if method == "event.state" => {
                assert_eq!(params["online"], json!(true));
                saw_state = true;
            }
            Event::Stderr(line) if line == "stderr-line" => saw_stderr = true,
            _ => {}
        }
    }

    let result = bridge
        .request("status", None, Duration::from_secs(2))
        .unwrap();
    assert_eq!(result["id"], json!(1));

    let result = bridge
        .request(
            "mappings.add",
            Some(json!({"id": "m1"})),
            Duration::from_secs(2),
        )
        .unwrap();
    assert_eq!(result["id"], json!(2));

    let err = bridge
        .request("fail", None, Duration::from_secs(2))
        .unwrap_err();
    match err {
        Error::Rpc { code, message } => {
            assert_eq!(code, -32000);
            assert_eq!(message, "boom");
        }
        other => panic!("期望 Rpc 错误，得到 {other:?}"),
    }

    let err = bridge
        .request("hang", None, Duration::from_millis(300))
        .unwrap_err();
    assert!(matches!(err, Error::Timeout));

    let code = bridge.shutdown(Duration::from_secs(3)).unwrap();
    assert_eq!(code, Some(0));
    let _ = fs::remove_file(script);
}

#[test]
fn observes_unexpected_exit() {
    let (bridge, rx) = Bridge::spawn("/bin/sh", &["-c", "exit 7"]).unwrap();
    let ev = recv_matching(&rx, Duration::from_secs(5), |e| {
        matches!(e, Event::Exited { .. })
    });
    match ev {
        Event::Exited { code } => assert_eq!(code, Some(7)),
        _ => unreachable!(),
    }
    drop(bridge);
}

#[test]
fn reports_closed_after_kill() {
    let script = blocking_mock();
    let (mut bridge, _rx) = Bridge::spawn(&script, &[]).unwrap();
    bridge.kill().unwrap();
    let start = Instant::now();
    while bridge.is_running() {
        assert!(start.elapsed() < Duration::from_secs(2), "进程未被回收");
        std::thread::sleep(Duration::from_millis(20));
    }
    let err = bridge
        .request("status", None, Duration::from_millis(200))
        .unwrap_err();
    assert!(matches!(err, Error::Closed | Error::Io(_) | Error::Timeout));
    let _ = fs::remove_file(script);
}

#[test]
fn shutdown_kills_unresponsive_core() {
    let script = mock_core(
        r#"#!/bin/sh
while IFS= read -r line; do
  :
done
"#,
    );
    let (bridge, _rx) = Bridge::spawn(&script, &[]).unwrap();
    let code = bridge.shutdown(Duration::from_millis(300)).unwrap();
    assert_eq!(code, None);
    let _ = fs::remove_file(script);
}
