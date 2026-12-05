fn main() {
    // 把编译目标三元组传给主程序，便于开发模式定位 `binaries/netrelay-core-<triple>`。
    if let Ok(target) = std::env::var("TARGET") {
        println!("cargo:rustc-env=NETRELAY_TARGET={target}");
    }
    tauri_build::build()
}
