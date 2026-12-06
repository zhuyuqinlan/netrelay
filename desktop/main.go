package main

import (
	"embed"
	"log"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// Wails 将前端构建产物嵌入二进制；构建前需先执行 frontend 构建。
//
//go:embed all:frontend/dist
var assets embed.FS

//go:embed build/appicon.png
var appIcon []byte

func main() {
	svc := NewService()

	app := application.New(application.Options{
		Name:        "NetRelay",
		Description: "NetRelay 内网穿透客户端",
		Icon:        appIcon,
		Services: []application.Service{
			application.NewService(svc),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: "top.zhuyuqinlan.netrelay",
			OnSecondInstanceLaunch: func(application.SecondInstanceData) {
				svc.ShowWindow()
			},
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: false,
		},
	})
	svc.SetApp(app)

	window := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:             "main",
		Title:            "NetRelay",
		Width:            460,
		Height:           720,
		MinWidth:         380,
		MinHeight:        520,
		URL:              "/",
		BackgroundColour: application.NewRGB(244, 246, 247),
		Linux: application.LinuxWindow{
			Icon: appIcon,
		},
	})
	svc.SetWindow(window)

	// 关闭窗口时隐藏到托盘，保持连接不中断。
	window.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		e.Cancel()
		window.Hide()
	})

	setupTray(app, svc)
	app.OnShutdown(func() {
		svc.Stop()
	})

	// 同步读取配置并启动核心，避免前端首次查询 config.state 时读到尚未初始化的状态。
	svc.Start()

	// 运行时启动后再允许事件循环推送，防止事件早于前端订阅。
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		svc.MarkAppReady()
	})

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}

// setupTray 创建托盘：左键显示窗口，菜单支持显示、重启与退出。
func setupTray(app *application.App, svc *Service) {
	tray := app.SystemTray.New()
	tray.SetTooltip("NetRelay")
	tray.SetIcon(appIcon)

	menu := app.NewMenu()
	menu.Add("显示主窗口").OnClick(func(*application.Context) {
		svc.ShowWindow()
	})
	menu.Add("重启连接").OnClick(func(*application.Context) {
		go func() {
			if err := svc.Restart(); err != nil {
				app.Event.Emit("event.error", err.Error())
			}
		}()
	})
	menu.AddSeparator()
	menu.Add("退出").OnClick(func(*application.Context) {
		app.Quit()
	})
	tray.SetMenu(menu)
	tray.OnClick(func() {
		svc.ShowWindow()
	})
}
