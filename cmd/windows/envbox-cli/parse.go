//go:build windows

package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Ohhu/EnvBox/internal/core/model"
	"github.com/Ohhu/EnvBox/internal/windows/appenv"
	"github.com/Ohhu/EnvBox/internal/windows/settings"
	"github.com/Ohhu/EnvBox/internal/windows/update"
)

type command struct {
	name       string
	help, json bool
	args       []string
	exec       appenv.ExecuteOptions
	settings   settingsPatch
	archive    importOptions
}

func isHelp(s string) bool { return s == "--help" || s == "-h" }

func canonical(name string) string {
	if name == "--version" || name == "-v" {
		return "version"
	}
	return name
}

func parseHelp(args []string) (command, error) {
	if len(args) == 0 {
		return command{help: true}, nil
	}
	if len(args) == 1 && isHelp(args[0]) {
		return command{name: "help", help: true}, nil
	}
	if len(args) <= 2 && !strings.Contains(args[0], " ") {
		topic := canonical(args[0])
		if len(args) == 2 {
			topic += " " + args[1]
		}
		if _, ok := lookupTopic(topic); ok {
			return command{name: topic, help: true}, nil
		}
	}
	return command{}, errors.New("未知帮助主题；用法：envbox help [COMMAND [ACTION]]")
}

// parseCommand never opens a vault, reads stdin or constructs a service.
func parseCommand(argv []string) (command, error) {
	if len(argv) == 0 {
		return command{}, errors.New("缺少命令；运行 envbox help 查看用法")
	}
	name, args := canonical(argv[0]), argv[1:]
	if name == "help" || isHelp(name) {
		return parseHelp(args)
	}
	if _, ok := lookupTopic(name); !ok || strings.Contains(name, " ") {
		return command{}, errors.New("未知命令；运行 envbox help 查看用法")
	}
	if name == "shell" || name == "update" {
		action := "status"
		if name == "update" {
			action = "check"
		}
		if len(args) != 0 {
			if isHelp(args[0]) {
				return command{name: name, help: true}, nil
			}
			action, args = args[0], args[1:]
		}
		if _, ok := lookupTopic(name + " " + action); !ok {
			return command{}, fmt.Errorf("未知操作；运行 envbox %s --help 查看用法", name)
		}
		name += " " + action
	}
	c := command{name: name}
	if name != "exec" && slices.ContainsFunc(args, isHelp) {
		c.help = true
		return c, nil
	}
	var err error
	switch name {
	case "apply":
		if len(args) > 1 || (len(args) == 1 && (strings.TrimSpace(args[0]) == "" || strings.HasPrefix(args[0], "-"))) {
			err = errors.New("只接受一个配置名或 ID")
		} else {
			c.args = args
		}
	case "describe":
		if slices.ContainsFunc(args, func(k string) bool { return !model.IsValidKey(k) }) {
			err = errors.New("变量名不合法；请使用字母、数字或下划线，不能以数字开头")
		} else {
			c.args = args
		}
	case "exec":
		c.exec, c.args, err = parseExec(args)
		if errors.Is(err, errExecHelp) {
			c.help = true
			err = nil
		}
	case "update check":
		if len(args) == 1 && args[0] == "--json" {
			c.json = true
		} else if len(args) != 0 {
			err = errors.New("只接受一个可选的 --json")
		}
	case "update settings":
		c.settings, err = parseSettings(args)
	case "import":
		c.archive, err = parseImport(args)
	default:
		if len(args) != 0 {
			err = errors.New("不接受额外参数")
		}
	}
	if err != nil {
		return command{}, fmt.Errorf("%w；运行 envbox %s --help 查看用法", err, name)
	}
	return c, nil
}

type settingsPatch struct {
	check settings.UpdateCheck
	skip  *string // nil leaves the setting alone; an empty value clears it.
}

func parseSettings(args []string) (settingsPatch, error) {
	var p settingsPatch
	for len(args) > 0 {
		flag := args[0]
		args = args[1:]
		switch flag {
		case "--check":
			if p.check != "" {
				return p, errors.New("--check 只能指定一次")
			}
			if len(args) == 0 {
				return p, errors.New("--check 需要取值 off、daily 或 weekly")
			}
			value := settings.UpdateCheck(args[0])
			args = args[1:]
			switch value {
			case settings.CheckOff, settings.CheckDaily, settings.CheckWeekly:
				p.check = value
			default:
				return p, errors.New("--check 需要取值 off、daily 或 weekly")
			}
		case "--skip-version", "--clear-skip":
			if p.skip != nil {
				return p, errors.New("--skip-version 与 --clear-skip 最多选择一项，不能重复")
			}
			version := ""
			if flag == "--skip-version" {
				if len(args) == 0 {
					return p, errors.New("--skip-version 需要版本号，例如 1.2.3")
				}
				release := update.Release{TagName: args[0]}
				args = args[1:]
				var err error
				version, err = release.Version()
				if err != nil {
					return p, errors.New("--skip-version 需要版本号，例如 1.2.3")
				}
			}
			p.skip = &version
		default:
			return p, errors.New("未知的更新设置参数")
		}
	}
	return p, nil
}

type importOptions struct {
	path, password string
	stdin          bool
}

func parseImport(args []string) (importOptions, error) {
	var o importOptions
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch arg {
		case "--password-stdin", "--password":
			if o.stdin || o.password != "" {
				return o, errors.New("--password 与 --password-stdin 只能使用其中一个，不能重复")
			}
			if arg == "--password-stdin" {
				o.stdin = true
				continue
			}
			if len(args) == 0 || args[0] == "" || strings.HasPrefix(args[0], "--") {
				return o, errors.New("--password 缺少密码；以 -- 开头的密码请用 --password-stdin")
			}
			o.password, args = args[0], args[1:]
		default:
			// Never quote import tokens: a stray option or positional may be a password.
			if strings.HasPrefix(arg, "-") {
				return o, errors.New("未知的导入选项")
			}
			if o.path != "" || strings.TrimSpace(arg) == "" {
				return o, errors.New("必须指定一个 .envbox 文件")
			}
			o.path = arg
		}
	}
	if o.path == "" {
		return o, errors.New("缺少 .envbox 文件路径")
	}
	if !o.stdin && o.password == "" {
		return o, errors.New("请用 --password-stdin 或 --password 提供导入密码")
	}
	return o, nil
}
