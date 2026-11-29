package main

import (
	"strconv"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// The OS owns caption buttons, access keys and accelerators. The web view owns
// selection and all dialogs, so an accelerator and a page button do the same thing.
type menuState struct {
	Ready         bool
	CanNew        bool
	CanExport     bool
	CanApply      bool
	CanDeactivate bool
	CanFind       bool
}

func attachWindowMenu(window *application.WebviewWindow) func(menuState) {
	menu := application.NewMenu()
	file := menu.AddSubmenu("文件(&F)")
	environment := menu.AddSubmenu("环境(&E)")
	tools := menu.AddSubmenu("工具(&T)")
	items := map[string]*application.MenuItem{}
	add := func(group *application.Menu, label, key, action string) {
		item := group.Add(label)
		items[action] = item
		item.SetEnabled(false)
		item.OnClick(func(*application.Context) {
			window.ExecJS("window.dispatchEvent(new CustomEvent('envbox-command',{detail:" + strconv.Quote(action) + "}))")
		})
		if key != "" {
			item.SetAccelerator(key)
		}
	}
	add(file, "新建配置…(&N)", "Ctrl+N", "new-profile")
	file.AddSeparator()
	add(file, "导入加密配置…(&O)", "Ctrl+O", "import")
	add(file, "导出全部配置…(&E)", "Ctrl+Shift+E", "export")
	add(environment, "刷新系统环境(&R)", "Ctrl+R", "refresh")
	add(environment, "应用所选配置(&A)", "Ctrl+Return", "apply")
	add(environment, "停用当前配置(&D)", "", "deactivate")
	environment.AddSeparator()
	add(environment, "隐藏所有敏感值(&H)", "", "conceal")
	add(tools, "查找变量(&F)", "Ctrl+F", "find")
	// Wails maps VK_OEM_COMMA to an unparseable accelerator. Show the normal
	// label here; the focused WebView handles this one chord in its keydown path.
	add(tools, "设置…(&S)\tCtrl+,", "", "view:settings")
	window.SetMenu(menu)
	return func(s menuState) {
		application.InvokeSync(func() {
			for name, item := range items {
				enabled := s.Ready
				switch name {
				case "new-profile":
					enabled = enabled && s.CanNew
				case "export":
					enabled = enabled && s.CanExport
				case "apply":
					enabled = enabled && s.CanApply
				case "find":
					enabled = enabled && s.CanFind
				case "deactivate":
					enabled = enabled && s.CanDeactivate
				}
				item.SetEnabled(enabled)
			}
		})
	}
}
